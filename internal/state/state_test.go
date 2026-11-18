package state_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/rex-restore/internal/state"
)

func store(t *testing.T) (*state.Store, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "state")
	s, err := state.New(dir)
	require.NoError(t, err)
	return s, dir
}

func record(p state.Pane) state.Record {
	return state.Record{Pane: p, Program: "nvim", Cwd: "/tmp", Args: []string{"nvim", "hello world"}, Token: "first"}
}

func filename(dir string, p state.Pane) string {
	sum := sha256.Sum256([]byte(p.Server + "\x00" + p.Block))
	return filepath.Join(dir, hex.EncodeToString(sum[:])+".json")
}

func TestPaneScopeAndTokenOwnership(t *testing.T) {
	s, dir := store(t)
	panes := []state.Pane{{Block: "one", Server: "a"}, {Block: "one", Server: "b"}, {Block: "two", Server: "a"}}
	for _, p := range panes {
		require.NoError(t, s.WithLock(p, func() error { return s.Write(record(p)) }))
	}
	for _, p := range panes {
		r, err := s.Read(p)
		require.NoError(t, err)
		require.NotNil(t, r)
		assert.Equal(t, p, r.Pane)
		assert.Equal(t, 1, r.Version)
		assert.Equal(t, []string{"nvim", "hello world"}, r.Args)
	}
	p := panes[0]
	require.NoError(t, s.WithLock(p, func() error {
		r := record(p)
		r.Token = "new"
		if err := s.Write(r); err != nil {
			return err
		}
		return s.Remove(p, "first")
	}))
	r, err := s.Read(p)
	require.NoError(t, err)
	require.NotNil(t, r)
	assert.Equal(t, "new", r.Token, "stale cleanup must preserve newer record")
	require.NoError(t, s.WithLock(p, func() error { return s.Remove(p, "new") }))
	r, err = s.Read(p)
	require.NoError(t, err)
	assert.Nil(t, r)
	records, err := s.List()
	require.NoError(t, err)
	assert.Len(t, records, 2)
	// Abandoned writes must not replace valid records or appear in List.
	require.NoError(t, os.WriteFile(filepath.Join(dir, ".pending-interrupted"), []byte(`{"version":`), 0o600))
	records, err = s.List()
	require.NoError(t, err)
	assert.Len(t, records, 2)
	// A valid sibling record must not be accepted in this pane's file.
	data, err := os.ReadFile(filename(dir, panes[1]))
	require.NoError(t, err)
	require.NoError(t, os.WriteFile(filename(dir, p), data, 0o600))
	_, err = s.Read(p)
	require.ErrorContains(t, err, "pane")
}

func TestIndependentNonblockingLocks(t *testing.T) {
	s, dir := store(t)
	other, err := state.New(dir)
	require.NoError(t, err)
	p := state.Pane{Block: "pane"}
	lease, err := s.AcquireRunLease(p)
	require.NoError(t, err)
	_, err = other.AcquireRunLease(p)
	require.ErrorIs(t, err, state.ErrBusy)
	require.NoError(t, other.WithLock(p, func() error {
		require.ErrorIs(t, s.WithLock(p, func() error { assert.Fail(t, "duplicate write lock entered"); return nil }), state.ErrBusy)
		return other.Write(record(p))
	}))
	require.NoError(t, lease.Release())
	require.NoError(t, lease.Release())
	sentinel := errors.New("callback failed")
	require.ErrorIs(t, s.WithLock(p, func() error { return sentinel }), sentinel)
	lease, err = other.AcquireRunLease(p)
	require.NoError(t, err)
	require.NoError(t, other.WithLock(p, func() error { return nil }))
	require.NoError(t, lease.Release())
}

func TestValidationPreservesPreviousRecord(t *testing.T) {
	s, _ := store(t)
	p := state.Pane{Block: "pane"}
	good := record(p)
	require.NoError(t, s.Write(good))
	for _, change := range []func(*state.Record){func(r *state.Record) { r.Cwd = "relative" }, func(r *state.Record) { r.Token = "" }, func(r *state.Record) { r.Program = "" }, func(r *state.Record) { r.Args = nil }, func(r *state.Record) { r.Pane.Block = "" }, func(r *state.Record) { r.Session = strings.Repeat("a", 1<<20) }} {
		r := good
		change(&r)
		require.Error(t, s.Write(r))
		got, err := s.Read(p)
		require.NoError(t, err)
		require.NotNil(t, got)
		assert.Equal(t, "first", got.Token, "failed write must preserve previous record")
	}
	for _, r := range []state.Record{{Pane: p, Program: "pi", Cwd: "/tmp", Token: "session", Session: "sid"}, {Pane: p, Program: "pi", Cwd: "/tmp", Token: "pending", Pending: true}} {
		require.NoError(t, s.Write(r))
	}
}

func TestRejectCorruptRecords(t *testing.T) {
	s, dir := store(t)
	p := state.Pane{Block: "pane"}
	r := record(p)
	r.Version = 1
	valid, err := json.Marshal(r)
	require.NoError(t, err)
	for _, data := range []string{`{"version":`, strings.Replace(string(valid), `"version":1`, `"version":2`, 1), strings.TrimSuffix(string(valid), "}") + `,"unknown":true}`, string(valid) + ` {}`, strings.Repeat(" ", (1<<20)+1)} {
		require.NoError(t, os.WriteFile(filename(dir, p), []byte(data), 0o600))
		_, err := s.Read(p)
		require.Error(t, err)
	}
}

func TestPrivateStorage(t *testing.T) {
	s, dir := store(t)
	p := state.Pane{Block: "pane"}
	require.NoError(t, s.Write(record(p)))
	for path, want := range map[string]os.FileMode{dir: 0o700, filename(dir, p): 0o600} {
		info, err := os.Stat(path)
		require.NoError(t, err)
		assert.Equal(t, want, info.Mode().Perm(), "mode of %s", path)
	}
	link := filepath.Join(t.TempDir(), "link")
	require.NoError(t, os.Symlink(dir, link))
	_, err := state.New(link)
	require.ErrorContains(t, err, "symlink")
	insecure := filepath.Join(t.TempDir(), "public")
	require.NoError(t, os.Mkdir(insecure, 0o755))
	_, err = state.New(insecure)
	require.ErrorContains(t, err, "private")
	require.NoError(t, os.Remove(filename(dir, p)))
	require.NoError(t, os.Symlink(filepath.Join(dir, "missing"), filename(dir, p)))
	_, err = s.Read(p)
	require.Error(t, err)
}

func TestDefaultStorageDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", "")
	_, err := state.New("")
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(home, ".local", "state", "rex-restore"))
	require.NoError(t, err)
	xdg := t.TempDir()
	t.Setenv("XDG_STATE_HOME", xdg)
	_, err = state.New("")
	require.NoError(t, err)
	_, err = os.Stat(filepath.Join(xdg, "rex-restore"))
	require.NoError(t, err)
}

func TestCurrentPane(t *testing.T) {
	t.Setenv("REX_BLOCK", "")
	t.Setenv("REX_SERVER", "")
	_, err := state.CurrentPane()
	require.ErrorContains(t, err, "REX_BLOCK")
	t.Setenv("REX_BLOCK", "block")
	p, err := state.CurrentPane()
	require.NoError(t, err)
	assert.Equal(t, state.Pane{Block: "block"}, p)
	t.Setenv("REX_SERVER", "server")
	p, err = state.CurrentPane()
	require.NoError(t, err)
	assert.Equal(t, "server", p.Server)
}
