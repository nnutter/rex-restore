// Package cmd constructs the rex-restore command tree.
package cmd

import (
	"os"

	"github.com/spf13/cobra"

	"github.com/nnutter/rex-restore/internal/app"
	"github.com/nnutter/rex-restore/internal/cmd/forget"
	"github.com/nnutter/rex-restore/internal/cmd/hook"
	initcmd "github.com/nnutter/rex-restore/internal/cmd/init"
	"github.com/nnutter/rex-restore/internal/cmd/list"
	"github.com/nnutter/rex-restore/internal/cmd/prompt"
	"github.com/nnutter/rex-restore/internal/cmd/record"
	"github.com/nnutter/rex-restore/internal/cmd/restore"
	"github.com/nnutter/rex-restore/internal/cmd/run"
	"github.com/nnutter/rex-restore/internal/cmd/settle"
)

// New builds a command tree with an independent application instance.
func New() *cobra.Command {
	a := &app.App{}
	root := &cobra.Command{
		Use:           "rex-restore",
		Short:         "Restore native agent sessions and editor commands in Rex panes",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(command *cobra.Command, _ []string) error {
			a.In, a.Out, a.Err = command.InOrStdin(), command.OutOrStdout(), command.ErrOrStderr()
			return nil
		},
	}
	root.PersistentFlags().StringVar(&a.ConfigPath, "config", os.Getenv("REX_RESTORE_CONFIG"), "Explicit configuration file path")
	root.PersistentFlags().StringVar(&a.StateDir, "state-dir", os.Getenv("REX_RESTORE_STATE_DIR"), "State directory (default: $XDG_STATE_HOME/rex-restore or ~/.local/state/rex-restore)")
	root.AddCommand(run.New(a), record.New(a), list.New(a), forget.New(a), prompt.New(a), settle.New(a), initcmd.New(a), hook.New(a), restore.New(a))
	return root
}
