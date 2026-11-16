// Package record wires native agent session reports.
package record

import (
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/nnutter/rex-restore/internal/app"
)

// New builds the record command.
func New(a *app.App) *cobra.Command {
	var program, session, cwd string
	var pending bool
	cmd := &cobra.Command{
		Use:   "record [flags]",
		Short: "Record an exact native agent session for the current pane",
		Args: func(cmd *cobra.Command, args []string) error {
			if err := cobra.NoArgs(cmd, args); err != nil {
				return err
			}
			switch program {
			case "pi", "hermes":
			default:
				return errors.New("--program must be pi or hermes")
			}
			if strings.TrimSpace(session) == "" {
				return errors.New("--session must not be empty")
			}
			return nil
		},
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := a.Record(program, session, cwd, pending, nil); err != nil {
				return fmt.Errorf("record session: %w", err)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&program, "program", "", "Agent program: pi or hermes")
	cmd.Flags().StringVar(&session, "session", "", "Exact native session ID or absolute Pi session file path")
	cmd.Flags().StringVar(&cwd, "cwd", "", "Session working directory (default: current directory)")
	cmd.Flags().BoolVar(&pending, "pending", false, "Do not resume this session until a later report clears pending")
	return cmd
}
