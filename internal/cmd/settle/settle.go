// Package settle wires the exit status of a restored program.
package settle

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nnutter/rex-restore/internal/app"
)

// New builds the settle command.
func New(a *app.App) *cobra.Command {
	var status int
	cmd := &cobra.Command{
		Use:   "settle",
		Short: "Clear the current pane's launched target after its program exits",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := a.Settle(status); err != nil {
				return fmt.Errorf("settle launched target: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().IntVar(&status, "status", 0, "Exit status of the launched program")
	return cmd
}
