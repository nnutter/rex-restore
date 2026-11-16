// Package hook groups native agent hooks.
package hook

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/rex-restore/internal/app"
	"github.com/nnutter/rex-restore/internal/cmd/hook/hermes"
)

// New builds the native agent hook command group.
func New(a *app.App) *cobra.Command {
	cmd := &cobra.Command{Use: "hook", Short: "Handle native agent lifecycle hooks", Args: cobra.NoArgs}
	cmd.AddCommand(hermes.New(a))
	return cmd
}
