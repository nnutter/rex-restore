package main

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"syscall"

	"github.com/charmbracelet/fang"

	"github.com/nnutter/rex-restore/internal/app"
	"github.com/nnutter/rex-restore/internal/cmd"
)

var version = "dev"

func main() { os.Exit(execute()) }

func execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	root := cmd.New()
	if err := fang.Execute(ctx, root, fang.WithVersion(version), fang.WithErrorHandler(func(w io.Writer, styles fang.Styles, err error) {
		if _, ok := errors.AsType[*app.ExitError](err); !ok {
			fang.DefaultErrorHandler(w, styles, err)
		}
	})); err != nil {
		if exit, ok := errors.AsType[*app.ExitError](err); ok {
			return exit.Code
		}
		return 1
	}
	return 0
}
