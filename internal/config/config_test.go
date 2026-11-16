package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/rex-restore/internal/config"
)

func load(t *testing.T, text string) (config.Config, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.toml")
	require.NoError(t, os.WriteFile(path, []byte(text), 0o600))
	return config.Load(path)
}

func TestSelectionAndResolution(t *testing.T) {
	c, err := load(t, `exclude = ["hx", "pi"]
[programs.work]
aliases = ["work-cli"]
`)
	require.NoError(t, err)
	for name, want := range map[string]bool{"pi": false, "hermes": true, "nvim": true, "hx": false, "helix": false, "work": true, "unknown": false} {
		assert.Equal(t, want, c.Enabled(name), "Enabled(%q)", name)
	}
	for executable, want := range map[string]string{"pi": "pi", "hermes": "hermes", "nvim": "nvim", "/bin/hx": "helix", "helix": "helix", "work": "work", "/bin/work-cli": "work"} {
		got, ok := c.Resolve(executable)
		assert.True(t, ok, "Resolve(%q)", executable)
		assert.Equal(t, want, got, "Resolve(%q)", executable)
	}
	_, ok := c.Resolve("unknown")
	assert.False(t, ok, "unknown executable resolved")
	assert.Equal(t, []string{"nvim", "work", "work-cli"}, c.Wrappers())
}

func TestExplicitInclude(t *testing.T) {
	for _, tc := range []struct {
		text string
		want []string
	}{
		{`include = ["hx", "nvim"]
exclude = ["helix"]`, []string{"nvim"}},
		{`include = []`, []string{}},
		{`include = ["hermes", "pi"]`, []string{}},
		{``, []string{"helix", "hx", "nvim"}},
		{`include = ["work"]
[programs.work]
aliases = ["work-cli"]`, []string{"work", "work-cli"}},
		{`exclude = ["work"]
[programs.work]
aliases = ["work-cli"]`, []string{"helix", "hx", "nvim"}},
	} {
		c, err := load(t, tc.text)
		require.NoError(t, err)
		assert.Equal(t, tc.want, c.Wrappers(), "config %q", tc.text)
	}
}

func TestRejectInvalidConfig(t *testing.T) {
	for _, text := range []string{
		`include = [`, `include = "pi"`, `include = ["unknown"]`, `exclude = ["unknown"]`, `include = ["work-alias"]
[programs.work]
aliases = ["work-alias"]`, `[programs.1bad]`, `[programs."bad.name"]`, `[programs.foo]
aliases = ["-bad"]`, `[programs.foo]
aliases = ["bad.name"]`, `unknown = true`, `[programs.foo]
unknown = true`, `[programs.foo]
aliases = ["hermes"]`, `[programs.pi]
aliases = []`, `[programs.foo]
aliases = ["bad;name"]`, `[programs.foo]
command = [""]`, `[programs.foo]
aliases = ["same"]
[programs.bar]
aliases = ["same"]`,
	} {
		t.Run(strings.ReplaceAll(text, "\n", " "), func(t *testing.T) {
			_, err := load(t, text)
			require.Error(t, err, "invalid config accepted")
		})
	}
}

func TestDefaultAndExplicitPaths(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	_, err := config.Load("")
	require.NoError(t, err, "absent default")
	_, err = config.Load(filepath.Join(home, "absent"))
	require.ErrorIs(t, err, os.ErrNotExist)
	xdg := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", xdg)
	dir := filepath.Join(xdg, "rex-restore")
	require.NoError(t, os.Mkdir(dir, 0o700))
	require.NoError(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte(`include = ["nvim"]`), 0o600))
	c, err := config.Load("")
	require.NoError(t, err)
	assert.Equal(t, []string{"nvim"}, c.Wrappers(), "XDG config not loaded")
}
