package app_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/nnutter/rex-restore/internal/app"
	"github.com/nnutter/rex-restore/internal/state"
)

type fixture struct {
	app               *app.App
	bin, cwd, capture string
}

func (f fixture) executable(t *testing.T, name, body string) {
	t.Helper()
	require.NoError(t, os.WriteFile(filepath.Join(f.bin, name), []byte(body), 0o700))
}

func (f fixture) piSession(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(f.cwd, name)
	require.NoError(t, os.WriteFile(path, []byte("{}\n"), 0o600))
	return path
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	root := t.TempDir()
	f := fixture{bin: filepath.Join(root, "bin"), cwd: filepath.Join(root, "work dir"), capture: filepath.Join(root, "child argv")}
	for _, dir := range []string{f.bin, f.cwd} {
		require.NoError(t, os.Mkdir(dir, 0o700))
	}
	cfg := filepath.Join(root, "config.toml")
	require.NoError(t, os.WriteFile(cfg, nil, 0o600))
	f.app = &app.App{ConfigPath: cfg, StateDir: filepath.Join(root, "private state"), In: strings.NewReader("0\n"), Out: io.Discard, Err: io.Discard}
	for name, value := range map[string]string{"HOME": root, "XDG_CONFIG_HOME": root, "XDG_STATE_HOME": root, "PATH": f.bin, "REX_BLOCK": "block-1", "REX_SERVER": "server-1", "REX_RESTORE_TOKEN": "old-shell", "RR_CAPTURE": f.capture} {
		t.Setenv(name, value)
	}
	return f
}

// The shell uses only builtins, so the empty fixture PATH cannot find host tools.
const captureScript = `#!/bin/sh
printf '%s\000' "$PWD" "$@" > "$RR_CAPTURE"
: > "$RR_CAPTURE.ready"
IFS= read -r action
case "$action" in
 HUP|KILL|TERM) kill "-$action" "$$" ;;
 *) exit "${action:-0}" ;;
esac
`

func records(t *testing.T, a *app.App) []state.Record {
	t.Helper()
	r, err := a.List()
	require.NoError(t, err)
	return r
}

func onlyRecord(t *testing.T, a *app.App) state.Record {
	t.Helper()
	r := records(t, a)
	require.Len(t, r, 1, "saved targets")
	return r[0]
}

func noRecords(t *testing.T, a *app.App) {
	t.Helper()
	assert.Empty(t, records(t, a), "completed target remains")
}

func captured(t *testing.T, path string) []string {
	t.Helper()
	require.Eventually(t, func() bool {
		_, err := os.Stat(path + ".ready")
		return err == nil
	}, 3*time.Second, 5*time.Millisecond, "child did not capture argv")
	data, err := os.ReadFile(path)
	require.NoError(t, err)
	require.NotEmpty(t, data)
	require.Zero(t, data[len(data)-1], "capture must end with NUL")
	return strings.Split(string(data[:len(data)-1]), "\x00")
}

func expectCapture(t *testing.T, f fixture, args []string) {
	t.Helper()
	assert.Equal(t, append([]string{f.cwd}, args...), captured(t, f.capture), "child cwd/argv")
}

func noLaunch(t *testing.T, f fixture) {
	t.Helper()
	_, err := os.Stat(f.capture)
	require.ErrorIs(t, err, os.ErrNotExist, "unexpected child launch")
}

func TestFirstPromptResumesNativeIdentity(t *testing.T) {
	cases := []struct {
		name, program string
		args          []string
	}{{"pi exact session file", "pi", nil}, {"hermes profile", "hermes", []string{"--profile", "work profile"}}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			f.executable(t, tc.program, captureScript)
			session := "hermes-session-17"
			want := append(append([]string{}, tc.args...), "--resume", session)
			if tc.program == "pi" {
				session = f.piSession(t, "session with spaces.jsonl")
				want = []string{"--session", session}
			}
			require.NoError(t, f.app.Record(tc.program, session, f.cwd, false, tc.args))
			t.Setenv("REX_RESTORE_TOKEN", "replacement-shell")
			require.NoError(t, f.app.Prompt(t.Context(), true, 0))
			expectCapture(t, f, want)
			noRecords(t, f.app)
		})
	}
}

func TestPromptOwnershipAndShutdownStatus(t *testing.T) {
	cases := []struct {
		name           string
		first          bool
		status         int
		newOwner, keep bool
	}{
		{"same shell ordinary exit clears", false, 0, false, false},
		{"same shell failed command clears", false, 7, false, false},
		{"same shell HUP retains", false, 129, false, true},
		{"same shell KILL retains", false, 137, false, true},
		{"same shell TERM retains", false, 143, false, true},
		{"not first prompt never restores", false, 0, true, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			require.NoError(t, f.app.Record("hermes", "saved-session", f.cwd, false, nil))
			if tc.newOwner {
				t.Setenv("REX_RESTORE_TOKEN", "new-shell")
			}
			require.NoError(t, f.app.Prompt(t.Context(), tc.first, tc.status))
			noLaunch(t, f)
			if tc.keep {
				assert.Equal(t, "saved-session", onlyRecord(t, f.app).Session)
			} else {
				noRecords(t, f.app)
			}
		})
	}
}

func TestPendingSessionSuppressesOlderConversation(t *testing.T) {
	f := newFixture(t)
	f.executable(t, "pi", captureScript)
	old := f.piSession(t, "old.jsonl")
	pending := f.piSession(t, "new.jsonl")
	require.NoError(t, f.app.Record("pi", old, f.cwd, false, nil))
	require.NoError(t, f.app.Record("pi", pending, f.cwd, true, nil))
	t.Setenv("REX_RESTORE_TOKEN", "new-shell")
	require.NoError(t, f.app.Prompt(t.Context(), true, 0))
	noLaunch(t, f)
	got := onlyRecord(t, f.app)
	assert.True(t, got.Pending)
	assert.Equal(t, pending, got.Session)
	require.NoError(t, f.app.Forget())
	noRecords(t, f.app)
}

func TestExcludesPreventCaptureAndAutomaticRestore(t *testing.T) {
	f := newFixture(t)
	t.Chdir(f.cwd)
	f.executable(t, "hermes", captureScript)
	f.executable(t, "nvim", captureScript)
	require.NoError(t, f.app.Record("hermes", "original", f.cwd, false, nil))
	require.NoError(t, os.WriteFile(f.app.ConfigPath, []byte("exclude = ['hermes', 'nvim']\n"), 0o600))
	require.NoError(t, f.app.Record("hermes", "excluded-new", f.cwd, false, nil))
	t.Setenv("REX_RESTORE_TOKEN", "new-shell")
	require.NoError(t, f.app.Prompt(t.Context(), true, 0))
	noLaunch(t, f)
	// Excluded editors still execute but must not replace or clear saved state.
	require.NoError(t, f.app.Run(t.Context(), []string{"nvim", "expanded file"}))
	expectCapture(t, f, []string{"expanded file"})
	got := onlyRecord(t, f.app)
	assert.Equal(t, "original", got.Session)
	assert.Equal(t, "old-shell", got.Token)
}

func TestRestorePreflightPreservesTargetForRetry(t *testing.T) {
	cases := []struct{ name, keyword string }{{"missing program", "program"}, {"missing cwd", "directory"}, {"missing pi file", "session"}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			session := f.piSession(t, "session.jsonl")
			if tc.name != "missing program" {
				f.executable(t, "pi", captureScript)
			}
			if tc.name == "missing cwd" {
				// Keep the pi session valid so the failure reaches cwd preflight.
				external := filepath.Join(f.bin, "saved.jsonl")
				require.NoError(t, os.Rename(session, external))
				session = external
			}
			require.NoError(t, f.app.Record("pi", session, f.cwd, false, nil))
			original := onlyRecord(t, f.app)
			switch tc.name {
			case "missing cwd":
				require.NoError(t, os.Remove(f.cwd))
			case "missing pi file":
				require.NoError(t, os.Remove(session))
			}
			t.Setenv("REX_RESTORE_TOKEN", "new-shell")
			err := f.app.Prompt(t.Context(), true, 0)
			require.ErrorContains(t, err, tc.keyword)
			assert.Equal(t, original, onlyRecord(t, f.app), "failed restore changed target")
			noLaunch(t, f)
			switch tc.name {
			case "missing program":
				f.executable(t, "pi", captureScript)
			case "missing cwd":
				require.NoError(t, os.Mkdir(f.cwd, 0o700))
			case "missing pi file":
				require.NoError(t, os.WriteFile(session, []byte("{}\n"), 0o600))
			}
			require.NoError(t, f.app.Restore(t.Context()))
			expectCapture(t, f, []string{"--session", original.Session})
			noRecords(t, f.app)
		})
	}
}

func TestExplicitRestoreWorksWithSameShellToken(t *testing.T) {
	f := newFixture(t)
	f.executable(t, "hermes", captureScript)
	require.NoError(t, f.app.Record("hermes", "manual-retry", f.cwd, false, nil))
	require.NoError(t, f.app.Restore(t.Context()))
	expectCapture(t, f, []string{"--resume", "manual-retry"})
	noRecords(t, f.app)
}

// A pipe keeps the real child alive until the test has inspected public state.
func holdChild(t *testing.T, a *app.App, launch func() error) (func(string) error, <-chan error) {
	t.Helper()
	input, release := io.Pipe()
	a.In = input
	done := make(chan error, 1)
	go func() { done <- launch() }()
	t.Cleanup(func() { _ = release.Close(); _ = input.Close() })
	return func(action string) error { _, err := fmt.Fprintln(release, action); _ = release.Close(); return err }, done
}

func waitChild(t *testing.T, done <-chan error) error {
	t.Helper()
	select {
	case err := <-done:
		return err
	case <-time.After(4 * time.Second):
		require.FailNow(t, "child lifecycle hung")
		return nil
	}
}

func TestEditorRunCapturesExpandedArgvAndExitLifecycle(t *testing.T) {
	cases := []struct {
		name, action string
		code         int
		keep         bool
	}{{"normal exit", "0", 0, false}, {"ordinary failure", "19", 19, false}, {"HUP", "HUP", 129, true}, {"KILL", "KILL", 137, true}, {"TERM", "TERM", 143, true}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			t.Chdir(f.cwd)
			f.executable(t, "nvim", captureScript)
			args := []string{"nvim", "--", "expanded one.go", "semi;colon.go", ""}
			release, done := holdChild(t, f.app, func() error { return f.app.Run(t.Context(), args) })
			expectCapture(t, f, args[1:])
			got := onlyRecord(t, f.app)
			assert.Equal(t, "nvim", got.Program)
			assert.Equal(t, f.cwd, got.Cwd)
			assert.Equal(t, args, got.Args)
			require.NoError(t, release(tc.action))
			err := waitChild(t, done)
			if tc.code == 0 {
				require.NoError(t, err)
			} else {
				var exit *app.ExitError
				require.ErrorAs(t, err, &exit)
				require.NotNil(t, exit)
				assert.Equal(t, tc.code, exit.Code)
			}
			if tc.keep {
				assert.Equal(t, args, onlyRecord(t, f.app).Args, "interrupted argv lost")
			} else {
				noRecords(t, f.app)
			}
		})
	}
}

func TestCanceledEditorRetainsTargetWhenTermHandlerExitsZero(t *testing.T) {
	f := newFixture(t)
	t.Chdir(f.cwd)
	f.executable(t, "nvim", `#!/bin/sh
trap 'exit 0' TERM
printf '%s\000' "$PWD" "$@" > "$RR_CAPTURE"
: > "$RR_CAPTURE.ready"
while :; do :; done
`)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- f.app.Run(ctx, []string{"nvim", "unfinished file"}) }()
	expectCapture(t, f, []string{"unfinished file"})
	original := onlyRecord(t, f.app)
	cancel()
	var exit *app.ExitError
	require.ErrorAs(t, waitChild(t, done), &exit)
	require.NotNil(t, exit)
	assert.Equal(t, 143, exit.Code, "a successful TERM trap must not hide shell shutdown")
	assert.Equal(t, original, onlyRecord(t, f.app), "cancellation must retain the restore target")
}

func TestRunLeaseRejectsDoubleRestoreButAllowsSessionHooks(t *testing.T) {
	f := newFixture(t)
	f.executable(t, "hermes", captureScript)
	require.NoError(t, f.app.Record("hermes", "old-chat", f.cwd, false, nil))
	t.Setenv("REX_RESTORE_TOKEN", "new-shell")
	release, done := holdChild(t, f.app, func() error { return f.app.Prompt(t.Context(), true, 0) })
	expectCapture(t, f, []string{"--resume", "old-chat"})
	require.NoError(t, f.app.Prompt(t.Context(), true, 0))
	require.ErrorContains(t, f.app.Restore(t.Context()), "busy", "double restore must be rejected")
	require.NoError(t, f.app.Record("hermes", "new-chat-from-hook", f.cwd, false, []string{"--profile", "active"}))
	assert.Equal(t, "new-chat-from-hook", onlyRecord(t, f.app).Session, "hook must update active session")
	require.NoError(t, release("TERM"))
	require.NoError(t, waitChild(t, done))
	assert.Equal(t, "new-chat-from-hook", onlyRecord(t, f.app).Session, "shutdown must retain hooked session")
}

func TestHermesHookPayloadContract(t *testing.T) {
	cases := []struct {
		name, event, platform, profile               string
		outside, withoutToken, wantError, wantRecord bool
		args                                         []string
	}{
		{name: "named CLI profile", event: "on_session_open", platform: "cli", profile: "research profile", wantRecord: true, args: []string{"--profile", "research profile"}},
		{name: "default profile", event: "on_session_open", platform: "cli", profile: "default", wantRecord: true},
		{name: "other event rejected", event: "on_session_close", platform: "cli", wantError: true},
		{name: "gateway ignored", event: "on_session_open", platform: "telegram"},
		{name: "outside Rex ignores invalid stdin", outside: true},
		{name: "outside initialized shell ignores stdin", withoutToken: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			payload, err := json.Marshal(map[string]any{"hook_event_name": tc.event, "session_id": "native-hermes-session", "cwd": f.cwd, "profile": tc.profile, "extra": map[string]string{"platform": tc.platform}, "future_field": true})
			require.NoError(t, err)
			if tc.outside {
				t.Setenv("REX_BLOCK", "")
				payload = []byte("not JSON")
			}
			if tc.withoutToken {
				t.Setenv("REX_RESTORE_TOKEN", "")
				payload = []byte("not JSON")
			}
			err = f.app.HermesHook(t.Context(), strings.NewReader(string(payload)))
			if tc.wantError {
				require.ErrorContains(t, err, "event")
			} else {
				require.NoError(t, err)
			}
			if tc.wantRecord {
				got := onlyRecord(t, f.app)
				assert.Equal(t, "hermes", got.Program)
				assert.Equal(t, "native-hermes-session", got.Session)
				assert.Equal(t, f.cwd, got.Cwd)
				assert.Equal(t, tc.args, got.Args)
			} else {
				noRecords(t, f.app)
			}
		})
	}
}
