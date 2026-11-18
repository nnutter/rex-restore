// Package state stores private, durable per-pane restore records.
//
// Read, Write, Remove and List do not acquire locks. Callers must use WithLock
// around read-modify-write sequences. RunLease is a separate lease for a child's
// lifetime, allowing its hooks to acquire the short-lived write lock.
package state

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

const maxRecordBytes = 1 << 20

var ErrBusy = errors.New("pane is busy")

type Pane struct {
	Block  string `json:"block"`
	Server string `json:"server"`
}

func (p Pane) validate() error {
	if strings.TrimSpace(p.Block) == "" {
		return errors.New("REX_BLOCK is required")
	}
	if strings.ContainsRune(p.Block, 0) || strings.ContainsRune(p.Server, 0) {
		return errors.New("pane contains NUL")
	}
	return nil
}

func CurrentPane() (Pane, error) {
	p := Pane{Block: os.Getenv("REX_BLOCK"), Server: os.Getenv("REX_SERVER")}
	if err := p.validate(); err != nil {
		return Pane{}, err
	}
	return p, nil
}

type Record struct {
	Version int      `json:"version"`
	Pane    Pane     `json:"pane"`
	Program string   `json:"program"`
	Cwd     string   `json:"cwd"`
	Args    []string `json:"args"`
	Session string   `json:"session"`
	Token   string   `json:"token"`
	Pending bool     `json:"pending"`
}

func (r Record) needsCommand() bool {
	if r.Pending {
		return false
	}
	return r.Session == ""
}

func (r Record) validate() error {
	if r.Version != 1 {
		return fmt.Errorf("unsupported record version %d", r.Version)
	}
	if err := r.Pane.validate(); err != nil {
		return err
	}
	if err := r.validateIdentity(); err != nil {
		return err
	}
	if r.needsCommand() {
		if err := validateCommand(r.Args); err != nil {
			return err
		}
	}
	for _, value := range append([]string{r.Program, r.Token, r.Cwd, r.Session}, r.Args...) {
		if strings.ContainsRune(value, 0) {
			return errors.New("record contains NUL")
		}
	}
	return nil
}

func (r Record) validateIdentity() error {
	if strings.TrimSpace(r.Program) == "" {
		return errors.New("record program is required")
	}
	if strings.TrimSpace(r.Token) == "" {
		return errors.New("record token is required")
	}
	if !filepath.IsAbs(r.Cwd) {
		return errors.New("record cwd must be absolute")
	}
	return nil
}

type Store struct{ dir string }

// AcquireRunLease takes the pane's run lease. ErrBusy means another process holds
// it. Release every lease that does not pass to an exec'd program.
func (s *Store) AcquireRunLease(p Pane) (*RunLease, error) {
	file, err := s.lockFile(p, ".run.lock")
	if err != nil {
		return nil, err
	}
	return &RunLease{file: file}, nil
}

func (s *Store) List() ([]Record, error) {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return nil, err
	}
	records := []Record{}
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		r, err := s.readFile(filepath.Join(s.dir, entry.Name()))
		if err != nil {
			return nil, err
		}
		if r != nil {
			records = append(records, *r)
		}
	}
	return records, nil
}

// Read returns nil, nil for an absent pane and rejects records for other panes.
func (s *Store) Read(p Pane) (*Record, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	r, err := s.readFile(filepath.Join(s.dir, key(p)+".json"))
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, nil
	}
	if r.Pane != p {
		return nil, errors.New("record pane does not match requested pane")
	}
	return r, nil
}

// Remove deletes only the record still owned by token. The caller must hold
// WithLock to make its token comparison and deletion one atomic operation.
func (s *Store) Remove(p Pane, token string) error {
	r, err := s.Read(p)
	if err != nil {
		return err
	}
	if r == nil {
		return nil
	}
	if token == "" {
		return nil
	}
	if r.Token != token {
		return nil
	}
	if err := os.Remove(filepath.Join(s.dir, key(p)+".json")); err != nil {
		return err
	}
	return s.syncDir()
}

// WithLock holds a nonblocking per-pane write lock for fn. ErrBusy means another
// caller holds that lock. fn must not recursively acquire the same lock.
func (s *Store) WithLock(p Pane, fn func() error) error { return s.withLock(p, ".lock", fn) }

// Write atomically replaces a record and syncs both file contents and directory
// metadata. It always writes schema version 1. No lock is acquired here.
func (s *Store) Write(r Record) error {
	r.Version = 1
	if err := r.validate(); err != nil {
		return err
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	if len(data)+1 > maxRecordBytes {
		return errors.New("state record exceeds size limit")
	}
	f, err := os.CreateTemp(s.dir, ".pending-*")
	if err != nil {
		return err
	}
	name := f.Name()
	defer func() { _ = os.Remove(name) }()
	if _, err = f.Write(append(data, '\n')); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		_ = f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = os.Rename(name, filepath.Join(s.dir, key(r.Pane)+".json")); err != nil {
		return err
	}
	return s.syncDir()
}

// lockFile opens and locks one of the pane's lock files without blocking.
func (s *Store) lockFile(p Pane, suffix string) (*os.File, error) {
	if err := p.validate(); err != nil {
		return nil, err
	}
	f, err := openPrivate(filepath.Join(s.dir, key(p)+suffix), unix.O_RDWR|unix.O_CREAT)
	if err != nil {
		return nil, err
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		_ = f.Close()
		if errors.Is(err, unix.EWOULDBLOCK) || errors.Is(err, unix.EAGAIN) {
			return nil, ErrBusy
		}
		return nil, err
	}
	return f, nil
}

func (s *Store) readFile(path string) (*Record, error) {
	f, err := openPrivate(path, unix.O_RDONLY)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("open state: %w", err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxRecordBytes+1))
	if err != nil {
		return nil, err
	}
	if len(data) > maxRecordBytes {
		return nil, errors.New("state record exceeds size limit")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	var r Record
	if err := dec.Decode(&r); err != nil {
		return nil, fmt.Errorf("decode state: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); !errors.Is(err, io.EOF) {
		return nil, errors.New("state record has trailing JSON data")
	}
	if err := r.validate(); err != nil {
		return nil, err
	}
	if filepath.Base(path) != key(r.Pane)+".json" {
		return nil, errors.New("record pane does not match state filename")
	}
	return &r, nil
}

func (s *Store) syncDir() error {
	f, err := os.Open(s.dir)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return f.Sync()
}

func (s *Store) withLock(p Pane, suffix string, fn func() error) error {
	f, err := s.lockFile(p, suffix)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	defer func() { _ = unix.Flock(int(f.Fd()), unix.LOCK_UN) }()
	return fn()
}

// RunLease is a separate nonblocking lease for a running or restoring child.
// Hooks may acquire WithLock while a lease is held.
type RunLease struct{ file *os.File }

// Release unlocks and closes the lease. It is safe to call more than once.
func (l *RunLease) Release() error {
	if l == nil || l.released() {
		return nil
	}
	file := l.file
	l.file = nil
	return errors.Join(unix.Flock(int(file.Fd()), unix.LOCK_UN), file.Close())
}

// SurviveExec clears close-on-exec on the lease descriptor. The launched program
// then holds the lease until it exits, so a nested shell cannot restore again.
func (l *RunLease) SurviveExec() error {
	if l == nil || l.released() {
		return errors.New("run lease is not held")
	}
	_, err := unix.FcntlInt(l.file.Fd(), unix.F_SETFD, 0)
	return err
}

func (l *RunLease) released() bool { return l.file == nil }

// New creates a private state root. Existing roots must be real directories
// owned by this user with no group/other permissions; they are never chmodded.
func New(dir string) (*Store, error) {
	if dir == "" {
		var err error
		dir, err = defaultDirectory()
		if err != nil {
			return nil, err
		}
	}
	var err error
	dir, err = filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("create state directory: %w", err)
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("state root must be a real directory, not a symlink")
	}
	var st unix.Stat_t
	if err := unix.Lstat(dir, &st); err != nil {
		return nil, err
	}
	if err := validatePrivate(st); err != nil {
		return nil, fmt.Errorf("state directory must be private (0700): %w", err)
	}
	return &Store{dir: dir}, nil
}

func key(p Pane) string {
	sum := sha256.Sum256([]byte(p.Server + "\x00" + p.Block))
	return hex.EncodeToString(sum[:])
}

func validateCommand(args []string) error {
	if len(args) == 0 {
		return errors.New("sessionless record requires command argv including executable")
	}
	if args[0] == "" {
		return errors.New("sessionless record requires command argv including executable")
	}
	return nil
}

func defaultDirectory() (string, error) {
	dir := os.Getenv("XDG_STATE_HOME")
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("state home: %w", err)
		}
		dir = filepath.Join(home, ".local", "state")
	}
	if !filepath.IsAbs(dir) {
		return "", errors.New("state home must be absolute")
	}
	return filepath.Join(dir, "rex-restore"), nil
}

func validatePrivate(st unix.Stat_t) error {
	if int(st.Uid) != os.Getuid() {
		return errors.New("must be owned by current user")
	}
	if st.Mode&0o077 != 0 {
		return errors.New("must not grant group or other permissions")
	}
	return nil
}

func openPrivate(path string, flags int) (*os.File, error) {
	fd, err := unix.Open(path, flags|unix.O_CLOEXEC|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
	if err != nil {
		return nil, err
	}
	f := os.NewFile(uintptr(fd), path)
	var st unix.Stat_t
	if err := unix.Fstat(fd, &st); err != nil {
		_ = f.Close()
		return nil, err
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		_ = f.Close()
		return nil, errors.New("state file must be a private regular file owned by current user")
	}
	if err := validatePrivate(st); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("state file: %w", err)
	}
	return f, nil
}
