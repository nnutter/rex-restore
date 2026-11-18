// Package app manages pane restore lifecycles independently of the CLI.
package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/nnutter/rex-restore/internal/config"
	"github.com/nnutter/rex-restore/internal/state"
)

// App holds command options and terminal streams, not a process context.
type App struct {
	ConfigPath string
	StateDir   string
	In         io.Reader
	Out        io.Writer
	Err        io.Writer
}

// launchPath resolves a bare name through PATH. A name with a directory
// component waits for execute to change directory first, like exec.Cmd did.
func launchPath(name string) (string, error) {
	if strings.ContainsRune(name, os.PathSeparator) {
		return name, nil
	}
	return exec.LookPath(name)
}

// Forget clears the current pane's restore target explicitly.
func (a *App) Forget() error {
	pane, err := state.CurrentPane()
	if err != nil {
		return err
	}
	_, store, err := a.load()
	if err != nil {
		return err
	}
	return store.WithLock(pane, func() error {
		r, err := store.Read(pane)
		if err != nil {
			return err
		}
		if r == nil {
			return nil
		}
		return store.Remove(pane, r.Token)
	})
}

// HermesHook consumes Hermes's native on_session_open stdin payload.
func (a *App) HermesHook(ctx context.Context, input io.Reader) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if os.Getenv("REX_BLOCK") == "" {
		return nil
	}
	if os.Getenv("REX_RESTORE_TOKEN") == "" {
		return nil
	}
	event, err := readHermesEvent(input)
	if err != nil {
		return err
	}
	if event.Extra.Platform != "cli" {
		return nil
	}
	return a.Record("hermes", event.Session, event.Cwd, false, hermesProfileArgs(event.Profile))
}

// InitZsh prints a shell adapter; it never edits shell configuration.
func (a *App) InitZsh() (string, error) {
	cfg, err := config.Load(a.ConfigPath)
	if err != nil {
		return "", err
	}
	executable, err := os.Executable()
	if err != nil {
		return "", err
	}
	var script strings.Builder
	script.WriteString("() {\n")
	script.WriteString("[[ -o interactive && -n ${REX_BLOCK-} ]] || return 0\n")
	script.WriteString("(( ${+_rex_restore_loaded} )) && return 0\n")
	script.WriteString("[[ ${_REX_RESTORE_OWNER-} != $REX_BLOCK ]] || return 0\n")
	script.WriteString("typeset -g _rex_restore_loaded=1 _rex_restore_first=1\n")
	fmt.Fprintf(&script, "export REX_RESTORE_BIN=%s\n", shellQuote(executable))
	if a.ConfigPath != "" {
		fmt.Fprintf(&script, "export REX_RESTORE_CONFIG=%s\n", shellQuote(a.ConfigPath))
	}
	if a.StateDir != "" {
		fmt.Fprintf(&script, "export REX_RESTORE_STATE_DIR=%s\n", shellQuote(a.StateDir))
	}
	script.WriteString("export _REX_RESTORE_OWNER=$REX_BLOCK\nexport REX_RESTORE_TOKEN=\"$$-$RANDOM-$RANDOM\"\n")
	script.WriteString(`_rex_restore_precmd() {
  local rr_status=$? rr_first=() rr_launch=0
  if (( _rex_restore_first )); then
    _rex_restore_first=0
    rr_first=(--first)
  fi
  "$REX_RESTORE_BIN" prompt --status "$rr_status" "${rr_first[@]}" || rr_launch=$?
  if (( ${#rr_first} )); then
    "$REX_RESTORE_BIN" settle --status "$rr_launch" || :
  fi
  return "$rr_status"
}
autoload -Uz add-zsh-hook
add-zsh-hook precmd _rex_restore_precmd
`)
	valid := regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_-]*$`)
	for _, name := range cfg.Wrappers() {
		if !valid.MatchString(name) {
			return "", fmt.Errorf("cannot create zsh wrapper for %q", name)
		}
		fmt.Fprintf(&script, "function %s { \"$REX_RESTORE_BIN\" run -- %s \"$@\"; }\n", name, shellQuote(name))
	}
	script.WriteString("}\n")
	return script.String(), nil
}

// List lists saved targets, including pending agent sessions.
func (a *App) List() ([]state.Record, error) {
	_, store, err := a.load()
	if err != nil {
		return nil, err
	}
	return store.List()
}

// Prompt runs before each shell prompt. Only a new, outermost shell may resume.
func (a *App) Prompt(first bool, status int) error {
	err := a.prompt(first, status, false)
	if errors.Is(err, state.ErrBusy) {
		return nil
	}
	return err
}

// Record saves an agent's exact native session identity.
func (a *App) Record(program, session, cwd string, pending bool, args []string) error {
	if os.Getenv("REX_BLOCK") == "" {
		return nil
	}
	pane, err := state.CurrentPane()
	if err != nil {
		return err
	}
	owner, err := token()
	if err != nil {
		return err
	}
	cfg, store, err := a.load()
	if err != nil {
		return err
	}
	if !slices.Contains([]string{"pi", "hermes"}, program) {
		return fmt.Errorf("%q is not a supported agent", program)
	}
	if !cfg.Enabled(program) {
		return nil
	}
	if err := validateAgentSession(program, session); err != nil {
		return err
	}
	cwd, err = sessionDirectory(cwd)
	if err != nil {
		return err
	}
	r := state.Record{Pane: pane, Program: program, Session: session, Cwd: cwd, Token: owner, Pending: pending, Args: args}
	return store.WithLock(pane, func() error { return store.Write(r) })
}

// Restore explicitly retries the current pane's saved target.
func (a *App) Restore() error { return a.prompt(true, 0, true) }

// Run replaces this process with a program while tracking editor arguments.
func (a *App) Run(args []string) error {
	if len(args) == 0 {
		return errors.New("a program is required")
	}
	if os.Getenv("REX_BLOCK") == "" {
		return a.execute(args, "", nil)
	}
	cfg, store, err := a.load()
	if err != nil {
		return err
	}
	program, ok := cfg.Resolve(args[0])
	if !ok || !cfg.Enabled(program) {
		return a.execute(args, "", nil)
	}
	if slices.Contains([]string{"pi", "hermes"}, program) {
		return a.execute(args, "", nil)
	}
	return runTrackedProgram(a, store, program, args)
}

// Settle clears the current shell's launched target after its program exits.
// Interrupted programs stay restorable for a later shell.
func (a *App) Settle(status int) error {
	if os.Getenv("REX_BLOCK") == "" {
		return nil
	}
	pane, err := state.CurrentPane()
	if err != nil {
		return err
	}
	owner, err := token()
	if err != nil {
		return err
	}
	_, store, err := a.load()
	if err != nil {
		return err
	}
	return store.WithLock(pane, func() error {
		r, err := store.Read(pane)
		if err != nil {
			return err
		}
		if !ownedBy(r, owner) {
			return nil
		}
		if interrupted(status) {
			return nil
		}
		return store.Remove(pane, owner)
	})
}

// execute replaces this process with the program, so the terminal's foreground
// process group belongs to the program instead of a wrapper. The lease, when
// given, passes to the program and stays held until it exits.
func (a *App) execute(args []string, cwd string, lease *state.RunLease) error {
	path, err := launchPath(args[0])
	if err != nil {
		return fmt.Errorf("find %s: %w", args[0], err)
	}
	if cwd != "" {
		if err := os.Chdir(cwd); err != nil {
			return fmt.Errorf("change to %s: %w", cwd, err)
		}
	}
	if lease != nil {
		if err := lease.SurviveExec(); err != nil {
			return fmt.Errorf("keep run lease: %w", err)
		}
	}
	if err := syscall.Exec(path, args, os.Environ()); err != nil {
		return fmt.Errorf("exec %s: %w", args[0], err)
	}
	return nil
}

func (a *App) launchTracked(lease *state.RunLease, r state.Record, args []string) error {
	return a.execute(args, r.Cwd, lease)
}

func (a *App) load() (config.Config, *state.Store, error) {
	cfg, err := config.Load(a.ConfigPath)
	if err != nil {
		return cfg, nil, err
	}
	store, err := state.New(a.StateDir)
	return cfg, store, err
}

func (a *App) prompt(first bool, status int, force bool) error {
	if os.Getenv("REX_BLOCK") == "" {
		return nil
	}
	pane, err := state.CurrentPane()
	if err != nil {
		return err
	}
	owner, err := token()
	if err != nil {
		return err
	}
	cfg, store, err := a.load()
	if err != nil {
		return err
	}
	lease, err := store.AcquireRunLease(pane)
	if err != nil {
		return err
	}
	defer func() { _ = lease.Release() }()
	return restoreSavedTarget(a, store, lease, pane, cfg, owner, first, status, force)
}

// ownedBy reports whether r is present and belongs to the given shell token.
func ownedBy(r *state.Record, owner string) bool {
	if r == nil {
		return false
	}
	return r.Token == owner
}

func token() (string, error) {
	value := os.Getenv("REX_RESTORE_TOKEN")
	if value == "" {
		return "", errors.New("REX_RESTORE_TOKEN is missing; load rex-restore init zsh in your Rex shell")
	}
	return value, nil
}

func interrupted(status int) bool { return slices.Contains([]int{129, 130, 131, 137, 143}, status) }

func validateAgentSession(program, session string) error {
	if session == "" {
		return errors.New("session must not be empty")
	}
	if program == "pi" && !filepath.IsAbs(session) {
		return errors.New("pi session must be an absolute session file path")
	}
	return nil
}

func sessionDirectory(cwd string) (string, error) {
	if cwd == "" {
		return os.Getwd()
	}
	return cwd, nil
}

func runTrackedProgram(a *App, store *state.Store, program string, args []string) error {
	pane, err := state.CurrentPane()
	if err != nil {
		return err
	}
	owner, err := token()
	if err != nil {
		return err
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	r := state.Record{Pane: pane, Program: program, Cwd: cwd, Args: args, Token: owner}
	lease, err := store.AcquireRunLease(pane)
	if err != nil {
		return err
	}
	defer func() { _ = lease.Release() }()
	if err := store.WithLock(pane, func() error { return store.Write(r) }); err != nil {
		return err
	}
	return a.launchTracked(lease, r, args)
}

// A claim retains the original record until a restored child successfully starts.
type restoreClaim struct {
	original state.Record
	target   state.Record
	args     []string
}

func restoreSavedTarget(a *App, store *state.Store, lease *state.RunLease, pane state.Pane, cfg config.Config, owner string, first bool, status int, force bool) error {
	var claim *restoreClaim
	err := store.WithLock(pane, func() error {
		var err error
		claim, err = claimRestoreTarget(store, pane, cfg, owner, first, status, force)
		return err
	})
	if err != nil {
		return err
	}
	if claim == nil {
		return nil
	}
	err = a.launchTracked(lease, claim.target, claim.args)
	if err == nil {
		return nil
	}
	// A failed exec must not discard the conversation. Do not overwrite a
	// newer identity exported by an agent that did manage to start.
	return errors.Join(err, rollbackRestoreClaim(store, *claim))
}

func claimRestoreTarget(store *state.Store, pane state.Pane, cfg config.Config, owner string, first bool, status int, force bool) (*restoreClaim, error) {
	r, err := store.Read(pane)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return nil, nil
	}
	if ownsPromptTarget(*r, owner, force) {
		if !interrupted(status) {
			return nil, store.Remove(pane, owner)
		}
		return nil, nil
	}
	if !canRestoreTarget(*r, cfg, first) {
		return nil, nil
	}
	return prepareRestoreClaim(store, *r, owner)
}

func ownsPromptTarget(r state.Record, owner string, force bool) bool {
	if force {
		return false
	}
	return r.Token == owner
}

func canRestoreTarget(r state.Record, cfg config.Config, first bool) bool {
	if !first {
		return false
	}
	if r.Pending {
		return false
	}
	return cfg.Enabled(r.Program)
}

func prepareRestoreClaim(store *state.Store, r state.Record, owner string) (*restoreClaim, error) {
	args, err := resumeArgs(r)
	if err != nil {
		return nil, err
	}
	if err := preflight(args, r.Cwd); err != nil {
		return nil, err
	}
	claim := &restoreClaim{original: r, args: args}
	r.Token = owner
	if err := store.Write(r); err != nil {
		return nil, err
	}
	claim.target = r
	return claim, nil
}

func rollbackRestoreClaim(store *state.Store, claim restoreClaim) error {
	return store.WithLock(claim.target.Pane, func() error {
		current, err := store.Read(claim.target.Pane)
		if err != nil {
			return err
		}
		if current == nil {
			return nil
		}
		if current.Token != claim.target.Token {
			return nil
		}
		if current.Session != claim.target.Session {
			return nil
		}
		return store.Write(claim.original)
	})
}

func resumeArgs(r state.Record) ([]string, error) {
	switch r.Program {
	case "pi":
		info, err := os.Stat(r.Session)
		if err != nil {
			return nil, fmt.Errorf("pi session file: %w", err)
		}
		if !info.Mode().IsRegular() {
			return nil, errors.New("pi session is not a regular file")
		}
		return []string{"pi", "--session", r.Session}, nil
	case "hermes":
		args := []string{"hermes"}
		args = append(args, r.Args...)
		return append(args, "--resume", r.Session), nil
	default:
		if len(r.Args) == 0 {
			return nil, errors.New("saved command has no arguments")
		}
		return r.Args, nil
	}
}
