package app

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"syscall"

	"github.com/nnutter/rex-restore/internal/state"
)

func preflight(args []string, cwd string) error {
	if len(args) == 0 {
		return errors.New("saved command is empty")
	}
	if args[0] == "" {
		return errors.New("saved command is empty")
	}
	if _, err := exec.LookPath(args[0]); err != nil {
		return fmt.Errorf("find saved program: %w", err)
	}
	info, err := os.Stat(cwd)
	if err != nil {
		return fmt.Errorf("restore working directory: %w", err)
	}
	if !info.IsDir() {
		return errors.New("restore working directory is not a directory")
	}
	return nil
}

func finishTrackedRun(ctx context.Context, a *App, store *state.Store, r state.Record, restoring bool, err error) error {
	code := 0
	if exit, ok := errors.AsType[*ExitError](err); ok {
		code = exit.Code
	} else if err != nil {
		// Failed launches keep the saved target for inspection or a later shell.
		return err
	}
	if ctx.Err() == nil && !interrupted(code) {
		removeErr := store.WithLock(r.Pane, func() error { return store.Remove(r.Pane, r.Token) })
		if removeErr != nil {
			if err == nil {
				return removeErr
			}
			a.warn("clear completed restore target", removeErr)
		}
	}
	// Prompt hooks must not turn an agent's ordinary nonzero exit into a hook
	// failure. Explicit run still returns the launched program's exit status.
	if restoring {
		return nil
	}
	return err
}

// A supervised cancellation remains an interruption even if the child handles
// SIGTERM and returns an ordinary status. Preserve an actual terminating signal.
func canceledProcessExit(err error) *ExitError {
	exit, ok := errors.AsType[*exec.ExitError](err)
	if !ok {
		return &ExitError{Code: 143}
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	if !ok {
		return &ExitError{Code: 143}
	}
	if status.Signaled() {
		return &ExitError{Code: 128 + int(status.Signal())}
	}
	return &ExitError{Code: 143}
}
