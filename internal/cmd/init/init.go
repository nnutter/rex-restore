// Package initcmd groups shell initialization commands.
package initcmd

import (
	"github.com/spf13/cobra"

	"github.com/nnutter/rex-restore/internal/app"
	"github.com/nnutter/rex-restore/internal/cmd/init/zsh"
)

// New builds the shell initialization command group.
func New(a *app.App) *cobra.Command {
	cmd := &cobra.Command{Use: "init", Short: "Print shell integration code", Args: cobra.NoArgs}
	cmd.AddCommand(zsh.New(a))
	return cmd
}
