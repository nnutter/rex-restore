// Package list wires JSON state inspection.
package list

import (
	"encoding/json"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/nnutter/rex-restore/internal/app"
)

// New builds the list command.
func New(a *app.App) *cobra.Command {
	return &cobra.Command{
		Use:   "list",
		Short: "List saved pane targets as JSON",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			records, err := a.List()
			if err != nil {
				return fmt.Errorf("list targets: %w", err)
			}
			if err := json.NewEncoder(a.Out).Encode(records); err != nil {
				return fmt.Errorf("write targets: %w", err)
			}
			return nil
		},
	}
}
