package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	"github.com/charmbracelet/fang"

	"github.com/nnutter/rex-restore/internal/cmd"
)

var version = "dev" //nolint:unmodified // The linker sets this via -X.

func main() { os.Exit(execute()) }

func execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	if err := fang.Execute(ctx, cmd.New(), fang.WithVersion(version)); err != nil {
		return 1
	}
	return 0
}
