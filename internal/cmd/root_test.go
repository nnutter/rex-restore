package cmd_test

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/rex-restore/internal/cmd"
)

func TestArgumentValidation(t *testing.T) {
	type testCase struct {
		name    string
		args    []string
		keyword string
	}
	cases := []testCase{
		{"run needs a program", []string{"run"}, "arg"},
		{"unknown flag", []string{"run", "--not-a-flag"}, "unknown flag"},
		{"record rejects extra args", []string{"record", "--program", "hermes", "--session", "id", "extra"}, "extra"},
		{"record needs a supported program", []string{"record", "--program", "editor", "--session", "id"}, "--program"},
		{"record needs session", []string{"record", "--program", "hermes"}, "--session"},
		{"pending still needs session", []string{"record", "--program", "pi", "--pending"}, "--session"},
		{"list rejects args", []string{"list", "extra"}, "extra"},
		{"forget rejects args", []string{"forget", "extra"}, "extra"},
		{"restore rejects args", []string{"restore", "extra"}, "extra"},
		{"prompt rejects args", []string{"prompt", "extra"}, "extra"},
		{"status must be integer", []string{"prompt", "--status", "bad"}, "invalid"},
		{"settle rejects args", []string{"settle", "extra"}, "extra"},
		{"settle status must be integer", []string{"settle", "--status", "bad"}, "invalid"},
		{"zsh rejects args", []string{"init", "zsh", "extra"}, "extra"},
		{"hermes rejects args", []string{"hook", "hermes", "extra"}, "extra"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := cmd.New()
			root.SetOut(io.Discard)
			root.SetErr(io.Discard)
			root.SetArgs(tc.args)
			err := root.ExecuteContext(t.Context())
			require.ErrorContains(t, err, tc.keyword)
		})
	}
}

func TestListUsesConfiguredStreamsAndPaths(t *testing.T) {
	configPath := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(configPath, nil, 0o600))
	stateDir := filepath.Join(t.TempDir(), "state")
	t.Setenv("REX_RESTORE_CONFIG", configPath)
	t.Setenv("REX_RESTORE_STATE_DIR", stateDir)
	var out bytes.Buffer
	root := cmd.New()
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"list"})
	require.NoError(t, root.ExecuteContext(t.Context()))
	assert.JSONEq(t, "[]", out.String())

	// Explicit flags override the integration's inherited defaults.
	t.Setenv("REX_RESTORE_CONFIG", filepath.Join(t.TempDir(), "unused.toml"))
	t.Setenv("REX_RESTORE_STATE_DIR", filepath.Join(t.TempDir(), "unused"))
	out.Reset()
	root = cmd.New()
	root.SetOut(&out)
	root.SetErr(io.Discard)
	root.SetArgs([]string{"--config", configPath, "--state-dir", stateDir, "list"})
	require.NoError(t, root.ExecuteContext(t.Context()))
	assert.JSONEq(t, "[]", out.String())
}
