package app

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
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
