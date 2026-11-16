// Package restore wires explicit session restoration.
package restore

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nnutter/rex-restore/internal/app"
)

// New builds the restore command.
func New(a *app.App) *cobra.Command {
	return &cobra.Command{
		Use:   "restore",
		Short: "Restore the current pane's saved target",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := a.Restore(cmd.Context()); err != nil {
				return fmt.Errorf("restore target: %w", err)
			}
			return nil
		},
	}
}
