package cmd_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/rex-restore/internal/app"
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

func TestRunForwardsArgumentsStreamsAndExitStatus(t *testing.T) {
	executable, err := os.Executable()
	require.NoError(t, err)
	t.Setenv("REX_RESTORE_CLI_TEST_CHILD", "1")
	t.Setenv("REX_BLOCK", "")
	var out, stderr bytes.Buffer
	root := cmd.New()
	root.SetIn(strings.NewReader("child input"))
	root.SetOut(&out)
	root.SetErr(&stderr)
	root.SetArgs([]string{"run", "--", executable, "-test.run=^TestCLIChild$", "--", "--config", "child-value", "space value"})
	err = root.ExecuteContext(t.Context())
	exit, ok := errors.AsType[*app.ExitError](err)
	require.True(t, ok, "expected child exit error, got %v", err)
	require.NotNil(t, exit)
	assert.Equal(t, 23, exit.Code)
	var result struct {
		Args  []string
		Input string
	}
	require.NoError(t, json.Unmarshal(out.Bytes(), &result))
	assert.Equal(t, []string{"--config", "child-value", "space value"}, result.Args)
	assert.Equal(t, "child input", result.Input)
	assert.Equal(t, "child diagnostic", stderr.String())
}

func TestCLIChild(t *testing.T) {
	if os.Getenv("REX_RESTORE_CLI_TEST_CHILD") != "1" {
		t.Skip("subprocess fixture")
	}
	input, err := io.ReadAll(os.Stdin)
	require.NoError(t, err)
	separator := slices.Index(os.Args, "--")
	require.NotEqual(t, -1, separator)
	result := struct {
		Args  []string
		Input string
	}{os.Args[separator+1:], string(input)}
	require.NoError(t, json.NewEncoder(os.Stdout).Encode(result))
	_, err = io.WriteString(os.Stderr, "child diagnostic")
	require.NoError(t, err)
	os.Exit(23)
}
