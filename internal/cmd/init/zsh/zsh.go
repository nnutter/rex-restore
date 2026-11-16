// Package zsh wires Zsh initialization output.
package zsh

import (
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/nnutter/rex-restore/internal/app"
)

// New builds the Zsh initialization command.
func New(a *app.App) *cobra.Command {
	return &cobra.Command{
		Use:   "zsh",
		Short: "Print Zsh initialization code for eval",
		Args:  cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			script, err := a.InitZsh()
			if err != nil {
				return fmt.Errorf("initialize zsh: %w", err)
			}
			if _, err := io.WriteString(a.Out, script); err != nil {
				return fmt.Errorf("write zsh initialization: %w", err)
			}
			return nil
		},
	}
}
