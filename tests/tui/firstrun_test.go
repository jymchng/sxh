package tui

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/pkg/client"
	"github.com/sxh-io/sxh/tests/tui/harness"
)

// installEnv is the environment of a freshly installed sxh: a private
// home, no SXH_*/API-key variables, and sxh-daemon on PATH (install.sh
// puts both binaries into one directory).
func installEnv(t *testing.T, home string, extra ...string) []string {
	t.Helper()
	path := filepath.Dir(harness.DaemonBinary(t)) + string(os.PathListSeparator) + os.Getenv("PATH")
	return harness.HermeticEnv(home, append([]string{"PATH=" + path}, extra...)...)
}

// defaultSocket is the socket an install under home resolves for the data
// dir when none is configured: sxh.sock in the runtime directory that
// harness.HermeticEnv gives the binaries.
func defaultSocket(t *testing.T, home, data string) string {
	t.Helper()
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(home, ".run"))
	t.Setenv("SXH_RUNTIME_DIR", "")
	return runtimedir.ClientSocket(data)
}

// runSxh runs an sxh subcommand to completion.
func runSxh(t *testing.T, env []string, timeout time.Duration, args ...string) (string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), harness.Scale(timeout))
	defer cancel()
	cmd := exec.CommandContext(ctx, harness.TUIBinary(t), args...)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		t.Fatalf("sxh %s did not finish within %s (it must never hang):\n%s", strings.Join(args, " "), timeout, out)
	}
	code := 0
	if err != nil {
		ee, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("sxh %s: %v", strings.Join(args, " "), err)
		}
		code = ee.ExitCode()
	}
	return string(out), code
}

func stopDaemon(t *testing.T, env []string) {
	t.Helper()
	cmd := exec.Command(harness.TUIBinary(t), "daemon", "stop")
	cmd.Env = env
	_ = cmd.Run()
}

// LAUNCH-22: a fresh install with no provider configured starts, says so
// on the first screen, and never answers from a fake model.
func TestFirstRunWithoutProvider(t *testing.T) {
	harness.Require(t)
	home := t.TempDir()
	data := harness.ShortTempDir(t, "sxh-fr-")
	// The data dir only keeps the socket path short and the test private;
	// there is no configuration file and no API key.
	env := installEnv(t, home, "SXH_DATA_DIR="+data, "SXH_HTTP_ENABLED=false")
	writeTUIConfig(t, home)
	t.Cleanup(func() { stopDaemon(t, env) })

	term := harness.Open(t, harness.Options{
		Command: harness.Command{Path: harness.TUIBinary(t), Env: env, Dir: t.TempDir()},
		Cols:    normal.cols, Rows: normal.rows,
	})
	// The shipped configuration asks before it works in a folder nobody
	// trusted (TOOL-82): "No, exit" has the focus, Yes is below it.
	trust := term.WaitFor(harness.All("Trust this folder?", "Yes, I trust this folder", "enter to confirm"))
	if !trust.Contains("❯ No, exit") {
		t.Errorf("trust dialog: \"No, exit\" is not the focused first option:\n%s", trust)
	}
	// Claude Code 2.1.353 (D353-99, captures cc-2.1.353/trust): one
	// warning and the link's address; nothing of the 2.1.351 dialog.
	if !trust.Contains("Files here can run code without asking.") ||
		!trust.Contains("Learn more: https://code.claude.com/docs/en/permissions") ||
		trust.Contains("Accessing workspace:") || trust.Contains("Quick safety check") || trust.Contains("Security guide") {
		t.Errorf("trust dialog: not the 2.1.353 dialog:\n%s", trust)
	}
	term.Send(harness.KeyDown, harness.KeyEnter)
	term.WaitFor(harness.All(promptGlyph, "No model provider is configured"))
	scr := term.Checkpoint("first-run")
	for _, want := range []string{
		"ANTHROPIC_API_KEY", "OPENAI_API_KEY", "~/.sxh/settings.json",
		`"baseUrl": "http://localhost:4000/v1"`, "sxh daemon stop",
	} {
		if !scr.Contains(want) {
			t.Errorf("first-run screen lacks %q:\n%s", want, scr)
		}
	}
	waitReady(term)

	// The autostarted daemon reports the placeholder, not a fake model.
	ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
	defer cancel()
	c, err := client.DialUnix(ctx, defaultSocket(t, home, data), client.Options{ClientID: "e2e-first-run"})
	if err != nil {
		t.Fatalf("the TUI did not start a daemon on the resolved socket: %v", err)
	}
	defer c.Close()
	var models struct {
		Default struct {
			Provider string `json:"provider"`
		} `json:"default"`
		Providers []struct {
			Name string `json:"name"`
			Type string `json:"type"`
		} `json:"providers"`
	}
	if err := c.Do(ctx, "model.list", map[string]any{}, &models); err != nil {
		t.Fatal(err)
	}
	if len(models.Providers) != 1 || models.Providers[0].Type != "unconfigured" || models.Default.Provider != models.Providers[0].Name {
		t.Fatalf("model.list on a bare install = %+v, want only the unconfigured placeholder", models)
	}

	// A prompt is refused with the reason and stays in the composer.
	submit(term, "hello there")
	term.WaitFor("submit failed")
	if s := term.Screen(); !s.ContainsFlat("hello there") {
		t.Errorf("the refused prompt was lost:\n%s", s)
	}
	var sessions struct {
		Sessions []struct {
			ID string `json:"id"`
		} `json:"sessions"`
	}
	if err := c.Do(ctx, "session.list", map[string]any{}, &sessions); err != nil || len(sessions.Sessions) != 1 {
		t.Fatalf("session.list: %v %+v", err, sessions)
	}
	if h := history(t, c, sessions.Sessions[0].ID); strings.Contains(h, "hello there") {
		t.Errorf("a refused prompt reached the session history:\n%s", h)
	}
	// The first Ctrl+C clears the restored draft; two more exit.
	term.Send(harness.KeyCtrlC)
	term.WaitGone(harness.Flat("hello there"))
	if code := exitTwice(term); code != 0 {
		t.Errorf("exit code %d", code)
	}

	// Headless mode fails with the same explanation instead of hanging.
	out, code := runSxh(t, env, 20*time.Second, "-p", "hello")
	if code == 0 || !strings.Contains(out, "No model provider is configured") {
		t.Errorf("sxh -p on an unconfigured install: exit %d:\n%s", code, out)
	}
}

// A key in the environment selects the provider without any file.
func TestFirstRunDetectsAPIKey(t *testing.T) {
	harness.Require(t)
	home := t.TempDir()
	data := harness.ShortTempDir(t, "sxh-fk-")
	env := installEnv(t, home, "SXH_DATA_DIR="+data, "SXH_HTTP_ENABLED=false",
		"OPENAI_API_KEY=sk-test-not-a-real-key", "OPENAI_BASE_URL=http://127.0.0.1:9/v1")
	t.Cleanup(func() { stopDaemon(t, env) })

	out, code := runSxh(t, env, 30*time.Second, "daemon", "start")
	if code != 0 {
		t.Fatalf("sxh daemon start: exit %d:\n%s", code, out)
	}
	ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
	defer cancel()
	c, err := client.DialUnix(ctx, defaultSocket(t, home, data), client.Options{ClientID: "e2e-first-run"})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	var models struct {
		Default   map[string]string   `json:"default"`
		Providers []map[string]any    `json:"providers"`
		Models    []map[string]any    `json:"models"`
		Extra     map[string][]string `json:"-"`
	}
	if err := c.Do(ctx, "model.list", map[string]any{}, &models); err != nil {
		t.Fatal(err)
	}
	if models.Default["provider"] != "openai" || models.Default["model"] == "" || len(models.Providers) != 1 || models.Providers[0]["type"] != "openai" {
		t.Fatalf("model.list with OPENAI_API_KEY = %+v", models)
	}
	// The key is referenced by name and written nowhere.
	_ = filepath.WalkDir(home, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if b, rerr := os.ReadFile(p); rerr == nil && strings.Contains(string(b), "sk-test-not-a-real-key") {
				t.Errorf("the API key was written to %s", p)
			}
		}
		return nil
	})
	if b, err := os.ReadFile(filepath.Join(data, "daemon.log")); err == nil && strings.Contains(string(b), "sk-test-not-a-real-key") {
		t.Error("the API key was written to the daemon log")
	}
}

// `SXH_DAEMON_SETTINGS=... sxh daemon start` starts the daemon on that file (it
// used to start on built-in defaults and hang waiting for the configured
// socket), and a daemon that cannot start is reported with its log.
func TestDaemonStartHonoursDaemonSettings(t *testing.T) {
	harness.Require(t)
	home := t.TempDir()
	dir := harness.ShortTempDir(t, "sxh-ds-")
	data := filepath.Join(dir, "data")
	socket := filepath.Join(dir, "custom.sock")
	cfgPath := filepath.Join(dir, "daemon.json")
	write := func(httpCfg map[string]any) {
		raw, _ := json.Marshal(map[string]any{
			"daemon": map[string]any{
				"dataDir": data,
				"socket":  map[string]any{"path": socket},
				"http":    httpCfg,
			},
			"model": "fake/" + harness.FakeModel,
			"providers": map[string]any{
				"fake": map[string]any{"type": "fake"},
			},
		})
		if err := os.WriteFile(cfgPath, raw, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(map[string]any{"enabled": false})
	env := installEnv(t, home, "SXH_DAEMON_SETTINGS="+cfgPath)
	t.Cleanup(func() { stopDaemon(t, env) })

	out, code := runSxh(t, env, 30*time.Second, "daemon", "start")
	if code != 0 || !strings.Contains(out, "sxh daemon started, socket: "+socket) {
		t.Fatalf("sxh daemon start: exit %d:\n%s", code, out)
	}
	// The daemon listens where the configuration says, and nowhere else.
	if _, err := os.Stat(socket); err != nil {
		t.Fatalf("configured socket missing: %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, ".sxh", "sxh.db")); err == nil {
		t.Fatal("the daemon also created the default data directory: it ignored SXH_DAEMON_SETTINGS")
	}
	status, code := runSxh(t, env, 20*time.Second, "daemon", "status")
	if code != 0 || !strings.Contains(status, `"status"`) {
		t.Fatalf("sxh daemon status: exit %d:\n%s", code, status)
	}
	var sessions string
	if sessions, code = runSxh(t, env, 20*time.Second, "session", "list"); code != 0 {
		t.Fatalf("sxh session list: exit %d:\n%s", code, sessions)
	}
	// Starting again is harmless.
	if out, code = runSxh(t, env, 20*time.Second, "daemon", "start"); code != 0 || !strings.Contains(out, "already running") {
		t.Fatalf("second start: exit %d:\n%s", code, out)
	}
	if out, code = runSxh(t, env, 20*time.Second, "daemon", "stop"); code != 0 {
		t.Fatalf("sxh daemon stop: exit %d:\n%s", code, out)
	}
	eventually(t, "the daemon to stop", func() bool {
		_, err := net.DialTimeout("unix", socket, 200*time.Millisecond)
		return err != nil
	})

	// A daemon that cannot start (its HTTP port is taken) is reported
	// promptly, with the log path, instead of a silent hang.
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("no TCP listener: %v", err)
	}
	defer ln.Close()
	write(map[string]any{"enabled": true, "listen": ln.Addr().String()})
	out, code = runSxh(t, env, 30*time.Second, "daemon", "start")
	logPath := filepath.Join(data, "daemon.log")
	if code == 0 || !strings.Contains(out, "sxh-daemon") || !strings.Contains(out, logPath) {
		t.Fatalf("failed start: exit %d, want an error naming %s:\n%s", code, logPath, out)
	}
	if b, _ := os.ReadFile(logPath); !strings.Contains(string(b), "http transport") {
		t.Errorf("daemon log does not explain the failure:\n%s", b)
	}
}
