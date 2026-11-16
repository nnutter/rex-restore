// Package run wires program execution.
package run

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nnutter/rex-restore/internal/app"
)

// New builds the run command. A double dash ends rex-restore flag parsing.
func New(a *app.App) *cobra.Command {
	return &cobra.Command{
		Use:   "run -- PROGRAM [ARGS...]",
		Short: "Run a program and track its restorable session",
		Args:  cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := a.Run(cmd.Context(), args); err != nil {
				return fmt.Errorf("run program: %w", err)
			}
			return nil
		},
	}
}
