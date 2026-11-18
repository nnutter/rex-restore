package tests_test

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/rex-restore/internal/state"
)

var binary struct {
	once sync.Once
	path string
	err  error
}

func TestMain(m *testing.M) {
	code := m.Run()
	if binary.path != "" {
		_ = os.RemoveAll(filepath.Dir(binary.path))
	}
	os.Exit(code)
}

// cliPath builds the CLI once for every process-level test.
func cliPath(t *testing.T) string {
	t.Helper()
	binary.once.Do(func() {
		dir, err := os.MkdirTemp("", "rex-restore-cli-")
		if err != nil {
			binary.err = err
			return
		}
		binary.path = filepath.Join(dir, "rex-restore")
		build := exec.Command("go", "build", "-o", binary.path, "./cmd/rex-restore")
		build.Dir = ".."
		if output, err := build.CombinedOutput(); err != nil {
			binary.err = fmt.Errorf("build CLI: %w: %s", err, output)
		}
	})
	require.NoError(t, binary.err)
	return binary.path
}

type cliFixture struct {
	root, bin, cwd, state, config, capture string
	env                                    []string
}

func newCLIFixture(t *testing.T) *cliFixture {
	t.Helper()
	root := t.TempDir()
	f := &cliFixture{
		root:    root,
		bin:     filepath.Join(root, "bin"),
		cwd:     filepath.Join(root, "work dir"),
		state:   filepath.Join(root, "state"),
		config:  filepath.Join(root, "config.toml"),
		capture: filepath.Join(root, "capture"),
	}
	require.NoError(t, os.Mkdir(f.bin, 0o700))
	require.NoError(t, os.Mkdir(f.cwd, 0o700))
	require.NoError(t, os.WriteFile(f.config, nil, 0o600))
	f.env = []string{
		"HOME=" + root,
		"XDG_CONFIG_HOME=" + root,
		"XDG_STATE_HOME=" + root,
		"PATH=" + f.bin + ":" + os.Getenv("PATH"),
		"REX_BLOCK=block-1",
		"REX_SERVER=server-1",
		"REX_RESTORE_CONFIG=" + f.config,
		"REX_RESTORE_STATE_DIR=" + f.state,
		"CAPTURE=" + f.capture,
	}
	return f
}

func (f *cliFixture) captured(t *testing.T) []string {
	t.Helper()
	data, err := os.ReadFile(f.capture)
	require.NoError(t, err)
	require.NotEmpty(t, data)
	require.Zero(t, data[len(data)-1], "capture must end with NUL")
	return strings.Split(string(data[:len(data)-1]), "\x00")
}

// command builds a CLI invocation for one shell token and pane.
func (f *cliFixture) command(t *testing.T, token string, args ...string) *exec.Cmd {
	t.Helper()
	return f.commandContext(t.Context(), t, token, args...)
}

func (f *cliFixture) commandContext(ctx context.Context, t *testing.T, token string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, cliPath(t), args...)
	cmd.Env = append(append([]string{}, f.env...), "REX_RESTORE_TOKEN="+token)
	return cmd
}

// program installs a shell script in the fixture PATH.
func (f *cliFixture) program(t *testing.T, name, body string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.bin, name), []byte("#!/bin/sh\n"+body), 0o700))
}

func (f *cliFixture) record(t *testing.T) *state.Record {
	t.Helper()
	r, err := f.store(t).Read(state.Pane{Block: "block-1", Server: "server-1"})
	require.NoError(t, err)
	return r
}

func (f *cliFixture) run(t *testing.T, token string, args ...string) string {
	t.Helper()
	cmd := f.command(t, token, args...)
	cmd.Dir = f.root
	output, err := cmd.CombinedOutput()
	require.NoError(t, err, string(output))
	return string(output)
}

func (f *cliFixture) seed(t *testing.T, r state.Record) {
	t.Helper()
	r.Pane = state.Pane{Block: "block-1", Server: "server-1"}
	require.NoError(t, f.store(t).Write(r))
}

func (f *cliFixture) store(t *testing.T) *state.Store {
	t.Helper()
	store, err := state.New(f.state)
	require.NoError(t, err)
	return store
}

func exitStatus(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	require.ErrorAs(t, err, &exit)
	if status, ok := exit.Sys().(syscall.WaitStatus); ok && status.Signaled() {
		return 128 + int(status.Signal())
	}
	return exit.ExitCode()
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	require.Eventually(t, func() bool {
		_, err := os.Stat(path)
		return err == nil
	}, 5*time.Second, 5*time.Millisecond, "program did not start")
}

// captureProgram reports its identity and argv, reads stdin, and exits in the
// way the case body asks. The launched program inherits the writer's pid only
// when rex-restore replaces itself with it.
const captureProgram = `printf '%s\0' "$$" "$PWD" "$@" > "$CAPTURE"
cat > "$CAPTURE.stdin"
`

func TestRunExecsProgramInPlace(t *testing.T) {
	cases := []struct {
		name, action string
		status       int
		keep         bool
	}{
		{"normal exit", "exit 0", 0, false},
		{"ordinary failure", "exit 19", 19, false},
		{"HUP", "kill -HUP $$", 129, true},
		{"KILL", "kill -KILL $$", 137, true},
		{"TERM", "kill -TERM $$", 143, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newCLIFixture(t)
			f.program(t, "nvim", captureProgram+tc.action+"\n")
			args := []string{"run", "--", "nvim", "--", "one.go", "semi;colon.go", ""}
			cmd := f.command(t, "shell-1", args...)
			cmd.Dir = f.cwd
			cmd.Stdin = strings.NewReader("child input")
			status := exitStatus(t, cmd.Run())
			assert.Equal(t, tc.status, status)
			got := f.captured(t)
			assert.Equal(t, strconv.Itoa(cmd.Process.Pid), got[0], "run must exec the program in place")
			assert.Equal(t, f.cwd, got[1], "program working directory")
			assert.Equal(t, []string{"--", "one.go", "semi;colon.go", ""}, got[2:], "program argv")
			input, err := os.ReadFile(f.capture + ".stdin")
			require.NoError(t, err)
			assert.Equal(t, "child input", string(input), "program stdin")
			saved := f.record(t)
			require.NotNil(t, saved, "running program must remain restorable")
			assert.Equal(t, args[2:], saved.Args)
			// The next prompt settles the record from the program's status.
			f.run(t, "shell-1", "prompt", "--status", strconv.Itoa(tc.status))
			if tc.keep {
				assert.NotNil(t, f.record(t), "interrupted launch must remain restorable")
			} else {
				assert.Nil(t, f.record(t), "completed launch must be cleared")
			}
		})
	}
}

func TestRestoreExecsSavedTargetInPlace(t *testing.T) {
	cases := []struct {
		name, program, session string
		args                   []string
		want                   []string
	}{
		{name: "editor command", program: "nvim", args: []string{"nvim", "--", "a file"}, want: []string{"--", "a file"}},
		{name: "pi session file", program: "pi", want: nil},
		{name: "hermes profile", program: "hermes", session: "native-id", args: []string{"--profile", "work profile"}, want: []string{"--profile", "work profile", "--resume", "native-id"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newCLIFixture(t)
			f.program(t, tc.program, captureProgram+"exit 0\n")
			session := tc.session
			if tc.program == "pi" {
				session = filepath.Join(f.cwd, "session file.jsonl")
				require.NoError(t, os.WriteFile(session, []byte("{}\n"), 0o600))
				tc.want = []string{"--session", session}
			}
			f.seed(t, state.Record{Program: tc.program, Session: session, Cwd: f.cwd, Args: tc.args, Token: "old-shell"})
			cmd := f.command(t, "new-shell", "prompt", "--first", "--status", "0")
			cmd.Dir = f.root
			require.NoError(t, cmd.Run())
			got := f.captured(t)
			assert.Equal(t, strconv.Itoa(cmd.Process.Pid), got[0], "restore must exec the program in place")
			assert.Equal(t, f.cwd, got[1], "restored working directory")
			assert.Equal(t, tc.want, got[2:], "restored argv")
			saved := f.record(t)
			require.NotNil(t, saved)
			assert.Equal(t, "new-shell", saved.Token, "claim must belong to the restoring shell")
			// The hook settles the claim with the restored program's status.
			f.run(t, "new-shell", "settle", "--status", "0")
			assert.Nil(t, f.record(t), "completed restore must be cleared")
		})
	}
}

func TestSettleRetainsInterruptedRestore(t *testing.T) {
	f := newCLIFixture(t)
	f.program(t, "nvim", captureProgram+"exit 143\n")
	f.seed(t, state.Record{Program: "nvim", Cwd: f.cwd, Args: []string{"nvim"}, Token: "old-shell"})
	cmd := f.command(t, "new-shell", "prompt", "--first", "--status", "0")
	cmd.Dir = f.root
	assert.Equal(t, 143, exitStatus(t, cmd.Run()))
	f.run(t, "new-shell", "settle", "--status", "143")
	assert.NotNil(t, f.record(t), "interrupted restore must remain restorable")
	f.run(t, "new-shell", "settle", "--status", "0")
	assert.Nil(t, f.record(t))
}

func TestExplicitRestoreRetriesSameShellTarget(t *testing.T) {
	f := newCLIFixture(t)
	f.program(t, "nvim", captureProgram+"exit 0\n")
	f.seed(t, state.Record{Program: "nvim", Cwd: f.cwd, Args: []string{"nvim", "retry.txt"}, Token: "shell-1"})
	cmd := f.command(t, "shell-1", "restore")
	cmd.Dir = f.root
	require.NoError(t, cmd.Run())
	got := f.captured(t)
	assert.Equal(t, strconv.Itoa(cmd.Process.Pid), got[0])
	assert.Equal(t, []string{"retry.txt"}, got[2:])
	f.run(t, "shell-1", "prompt", "--status", "0")
	assert.Nil(t, f.record(t))
}

func TestRunLeaseOutlivesExec(t *testing.T) {
	f := newCLIFixture(t)
	ready := filepath.Join(f.root, "ready")
	f.program(t, "nvim", fmt.Sprintf(`printf '%%s\0' "$$" >> "$CAPTURE"
: > %q
exec sleep 60
`, ready))
	running := f.command(t, "shell-1", "run", "--", "nvim")
	running.Dir = f.cwd
	require.NoError(t, running.Start())
	t.Cleanup(func() {
		_ = running.Process.Kill()
		_ = running.Wait()
	})
	waitForFile(t, ready)
	require.NotNil(t, f.record(t))

	// A nested shell must not restore a second copy while the first one runs.
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	nested := f.commandContext(ctx, t, "new-shell", "prompt", "--first", "--status", "0")
	nested.Dir = f.root
	require.NoError(t, nested.Run(), "nested prompt blocked on a second launch")
	assert.Len(t, f.captured(t), 1, "nested shell launched a second program")

	// Session hooks still update the record while the lease is held.
	f.run(t, "shell-1", "record", "--program", "hermes", "--session", "hook-session", "--cwd", f.cwd)
	hooked := f.record(t)
	require.NotNil(t, hooked)
	assert.Equal(t, "hook-session", hooked.Session)

	// An explicit restore reports the busy pane.
	busy := f.command(t, "new-shell", "restore")
	busy.Dir = f.root
	output, err := busy.CombinedOutput()
	require.Error(t, err)
	assert.Contains(t, string(output), "busy")
}

func TestExcludedProgramStillExecutesWithoutTracking(t *testing.T) {
	f := newCLIFixture(t)
	f.program(t, "nvim", captureProgram+"exit 19\n")
	require.NoError(t, os.WriteFile(f.config, []byte("exclude = [\"nvim\"]\n"), 0o600))
	cmd := f.command(t, "shell-1", "run", "--", "nvim", "expanded file")
	cmd.Dir = f.cwd
	assert.Equal(t, 19, exitStatus(t, cmd.Run()))
	got := f.captured(t)
	assert.Equal(t, strconv.Itoa(cmd.Process.Pid), got[0])
	assert.Equal(t, []string{"expanded file"}, got[2:])
	assert.Nil(t, f.record(t), "excluded program must not be tracked")
}
