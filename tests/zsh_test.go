package tests_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/nnutter/rex-restore/internal/state"
)

// Exercise the generated adapter with real zsh and the built CLI. No user's
// shell files, Rex server, agent, or editor is involved.
func TestZshEditorRecovery(t *testing.T) {
	zsh, err := exec.LookPath("zsh")
	if err != nil {
		t.Skip("zsh is not installed")
	}
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	require.NoError(t, os.Mkdir(bin, 0o700))
	cli := filepath.Join(bin, "rex-restore")
	build := exec.CommandContext(t.Context(), "go", "build", "-o", cli, "./cmd/rex-restore")
	build.Dir = ".."
	output, err := build.CombinedOutput()
	require.NoError(t, err, string(output))
	cwd := filepath.Join(root, "project")
	require.NoError(t, os.Mkdir(cwd, 0o700))
	config := filepath.Join(root, "config.toml")
	require.NoError(t, os.WriteFile(config, nil, 0o600))
	log := filepath.Join(root, "invocations")
	marker := filepath.Join(root, "started")
	editor := `#!/bin/sh
printf '%s\000' "$PWD" "$@" >> "$INVOCATIONS"
if [ ! -f "$STARTED" ]; then
  : > "$STARTED"
  exit 129
fi
exit 0
`
	require.NoError(t, os.WriteFile(filepath.Join(bin, "nvim"), []byte(editor), 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(cwd, "a.txt"), nil, 0o600))
	require.NoError(t, os.WriteFile(filepath.Join(cwd, "b.txt"), nil, 0o600))
	env := append(os.Environ(), "HOME="+root, "ZDOTDIR="+root, "PATH="+bin, "CLI="+cli,
		"REX_BLOCK=block:editor", "REX_SERVER=server:test", "REX_RESTORE_CONFIG="+config,
		"REX_RESTORE_STATE_DIR="+filepath.Join(root, "state"), "INVOCATIONS="+log, "STARTED="+marker,
		"_REX_RESTORE_OWNER=", "REX_RESTORE_TOKEN=", "REX_RESTORE_BIN=")
	runShell := func(script string) string {
		t.Helper()
		command := exec.CommandContext(t.Context(), zsh, "-dfi", "-c", script)
		command.Dir = cwd
		command.Env = env
		out, err := command.CombinedOutput()
		require.NoError(t, err, string(out))
		return string(out)
	}
	malicious := "literal ' $(touch NOT_EXECUTED) ; file"
	env = append(env, "FILE_ARGUMENT="+malicious)
	runShell(`eval "$("$CLI" init zsh)"
_rex_restore_precmd
nvim "$FILE_ARGUMENT" *.txt
_rex_restore_precmd
:
`)
	store, err := state.New(filepath.Join(root, "state"))
	require.NoError(t, err)
	pane := state.Pane{Block: "block:editor", Server: "server:test"}
	record, err := store.Read(pane)
	require.NoError(t, err)
	require.NotNil(t, record)
	require.Equal(t, []string{"nvim", malicious, "a.txt", "b.txt"}, record.Args)
	require.Equal(t, cwd, record.Cwd)
	// A fresh shell gets a new token and launches exactly the saved argv once.
	result := runShell(`eval "$("$CLI" init zsh)"
_rex_restore_precmd
"$CLI" list
_rex_restore_precmd
`)
	require.Contains(t, result, "[]", "a completed restore must settle immediately")
	record, err = store.Read(pane)
	require.NoError(t, err)
	require.Nil(t, record)
	data, err := os.ReadFile(log)
	require.NoError(t, err)
	invocation := strings.Join([]string{cwd, malicious, "a.txt", "b.txt", ""}, "\x00")
	require.Equal(t, invocation+invocation, string(data))
	_, err = os.Stat(filepath.Join(cwd, "NOT_EXECUTED"))
	require.ErrorIs(t, err, os.ErrNotExist)

	t.Run("prompt status and nested shells", func(t *testing.T) {
		result := runShell(`eval "$("$CLI" init zsh)"
(exit 7)
_rex_restore_precmd
print -r -- "status=$?"
"` + zsh + `" -dfi -c 'eval "$("$CLI" init zsh)"; print -r -- "nested=${+functions[nvim]}"'
REX_BLOCK=block:other "` + zsh + `" -dfi -c 'eval "$("$CLI" init zsh)"; print -r -- "other=${+functions[nvim]}"'
`)
		require.Contains(t, result, "status=7")
		require.Contains(t, result, "nested=0")
		require.Contains(t, result, "other=1")
	})
}
