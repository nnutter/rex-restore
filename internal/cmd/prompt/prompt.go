// Package prompt wires shell prompt lifecycle events.
package prompt

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nnutter/rex-restore/internal/app"
)

// New builds the prompt command.
func New(a *app.App) *cobra.Command {
	var first bool
	var status int
	cmd := &cobra.Command{
		Use:   "prompt",
		Short: "Handle the previous command's status and optionally restore a new shell",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := a.Prompt(cmd.Context(), first, status); err != nil {
				return fmt.Errorf("handle prompt: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&first, "first", false, "This is the first prompt in a newly initialized shell")
	cmd.Flags().IntVar(&status, "status", 0, "Exit status of the previous shell command")
	return cmd
}
