// Package hermes wires Hermes lifecycle input.
package hermes

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nnutter/rex-restore/internal/app"
)

// New builds the Hermes hook command.
func New(a *app.App) *cobra.Command {
	return &cobra.Command{
		Use:   "hermes",
		Short: "Read a Hermes lifecycle event from standard input",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := a.HermesHook(cmd.Context(), a.In); err != nil {
				return fmt.Errorf("handle Hermes hook: %w", err)
			}
			return nil
		},
	}
}
