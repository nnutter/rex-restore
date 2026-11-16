// Package config loads rex-restore's program selection and executable aliases.
package config

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

type Config struct {
	Include  []string           `toml:"include"`
	Exclude  []string           `toml:"exclude"`
	Programs map[string]Program `toml:"programs"`
}

// Enabled applies include selection to canonical program names. With no include
// list, builtins and configured custom programs are enabled. Exclude wins.
func (c Config) Enabled(name string) bool {
	name = canonical(name)
	for _, excluded := range c.Exclude {
		if canonical(excluded) == name {
			return false
		}
	}
	if c.Include != nil {
		for _, included := range c.Include {
			if canonical(included) == name {
				return true
			}
		}
		return false
	}
	if _, ok := builtins[name]; ok {
		return true
	}
	_, ok := c.Programs[name]
	return ok
}

// Resolve identifies an executable by basename, independently of Enabled.
func (c Config) Resolve(executable string) (string, bool) {
	executable = filepath.Base(executable)
	if n, ok := builtins[executable]; ok {
		return n, true
	}
	// Sort for deterministic behavior even for a manually constructed Config.
	names := make([]string, 0, len(c.Programs))
	for name := range c.Programs {
		names = append(names, name)
	}
	slices.Sort(names)
	for _, name := range names {
		p := c.Programs[name]
		if executable == name || slices.Contains(p.Aliases, executable) {
			return name, true
		}
	}
	return "", false
}

// Wrappers lists enabled shell wrapper names. pi and hermes use native hooks.
func (c Config) Wrappers() []string {
	names := map[string]bool{}
	for _, name := range []string{"nvim", "hx", "helix"} {
		if c.Enabled(name) {
			names[name] = true
		}
	}
	for name, p := range c.Programs {
		if !c.Enabled(name) {
			continue
		}
		names[name] = true
		for _, alias := range p.Aliases {
			names[alias] = true
		}
	}
	out := make([]string, 0, len(names))
	for name := range names {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func (c Config) knownProgram(name string) bool {
	if _, ok := builtins[name]; ok {
		return true
	}
	_, ok := c.Programs[name]
	return ok
}

func (c Config) validate() error {
	if err := c.validateSelection(); err != nil {
		return err
	}
	claimed := map[string]string{}
	maps.Copy(claimed, builtins)
	for name, p := range c.Programs {
		if err := validateProgram(name); err != nil {
			return err
		}
		if err := claimAliases(claimed, name, p.Aliases); err != nil {
			return err
		}
	}
	return nil
}

func (c Config) validateSelection() error {
	for _, names := range [][]string{c.Include, c.Exclude} {
		for _, name := range names {
			if !validName(name) {
				return fmt.Errorf("invalid program name %q", name)
			}
			if !c.knownProgram(name) {
				return fmt.Errorf("unknown program %q", name)
			}
		}
	}
	return nil
}

// Program opts a custom executable and its aliases into raw argv capture.
type Program struct {
	Aliases []string `toml:"aliases"`
}

var builtins = map[string]string{"pi": "pi", "hermes": "hermes", "nvim": "nvim", "hx": "helix", "helix": "helix"}

// Load reads strict TOML. An absent default config is allowed; an absent explicit
// path is an error. The default is $XDG_CONFIG_HOME/rex-restore/config.toml,
// falling back to $HOME/.config/rex-restore/config.toml.
func Load(path string) (Config, error) {
	explicit := path != ""
	if !explicit {
		root, err := os.UserConfigDir()
		if err != nil {
			return Config{}, fmt.Errorf("config directory: %w", err)
		}
		path = filepath.Join(root, "rex-restore", "config.toml")
	}
	f, err := os.Open(path)
	if !explicit {
		if errors.Is(err, os.ErrNotExist) {
			return Config{}, nil
		}
	}
	if err != nil {
		return Config{}, fmt.Errorf("open config: %w", err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	if err != nil {
		return Config{}, fmt.Errorf("read config: %w", err)
	}
	if len(data) > 1<<20 {
		return Config{}, errors.New("config exceeds size limit")
	}
	var cfg Config
	if err := toml.NewDecoder(strings.NewReader(string(data))).DisallowUnknownFields().Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("decode config: %w", err)
	}
	if err := cfg.validate(); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func canonical(name string) string {
	if n, ok := builtins[name]; ok {
		return n
	}
	return name
}

var programName = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_-]*$`)

func validName(name string) bool { return programName.MatchString(name) }

func validateProgram(name string) error {
	if !validName(name) {
		return fmt.Errorf("invalid program name %q", name)
	}
	if _, exists := builtins[name]; exists {
		return fmt.Errorf("program %q conflicts with a builtin", name)
	}
	return nil
}

func claimAliases(claimed map[string]string, name string, aliases []string) error {
	for _, alias := range append([]string{name}, aliases...) {
		if !validName(alias) {
			return fmt.Errorf("invalid alias %q", alias)
		}
		if owner, exists := claimed[alias]; exists {
			if owner != name {
				return fmt.Errorf("alias %q conflicts with program %q", alias, owner)
			}
		}
		claimed[alias] = name
	}
	return nil
}
