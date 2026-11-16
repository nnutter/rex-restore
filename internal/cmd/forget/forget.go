// Package forget wires explicit state removal.
package forget

import (
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nnutter/rex-restore/internal/app"
)

// New builds the forget command.
func New(a *app.App) *cobra.Command {
	return &cobra.Command{
		Use:   "forget",
		Short: "Forget the current pane's restore target",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := a.Forget(); err != nil {
				return fmt.Errorf("forget target: %w", err)
			}
			return nil
		},
	}
}
