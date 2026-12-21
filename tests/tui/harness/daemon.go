package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

// Live gateway opt-in and its settings.
const (
	EnvLive        = "SXH_LIVE_OPENAI"   // =1 enables live-provider tests
	EnvLiveBaseURL = "SXH_LIVE_BASE_URL" // default http://localhost:4000/v1
	EnvLiveModel   = "SXH_LIVE_MODEL"    // default gpt-6-luna
	EnvLiveAPIKey  = "SXH_LIVE_API_KEY"  // default dummy

	liveKeyEnv = "SXH_E2E_LIVE_KEY" // variable the daemon reads the key from
)

// Provider is a daemon provider preset.
type Provider struct {
	name     string
	registry map[string]any
	env      []string
	script   string // fake script to install ("" = none)
}

// IsZero reports whether no preset was chosen.
func (p Provider) IsZero() bool { return p.name == "" }

// FakeModel is the model name of the scripted fake provider.
const FakeModel = "sxh-fake-1"

// FakeScript is the deterministic fake provider driven by a JSON script
// (internal/providers/fake: rules matched on the prompt, step lists,
// gates). scriptPath is copied into the daemon's directory;
// Daemon.SetScript swaps it while the daemon runs.
func FakeScript(scriptPath string) Provider {
	return Provider{
		name:     "fake",
		registry: map[string]any{"fake": map[string]any{"type": "fake", "model": FakeModel}},
		script:   scriptPath,
	}
}

// FakeScriptsSupported reports whether the daemon under test loads JSON
// fake-provider scripts: this checkout has internal/providers/fake
// script support (Phase 0), or a prebuilt daemon was named with
// SXHD_BIN (assumed current).
func FakeScriptsSupported() bool {
	if os.Getenv(EnvDaemonBin) != "" {
		return true
	}
	root, err := RepoRoot()
	if err != nil {
		return false
	}
	_, err = os.Stat(filepath.Join(root, "internal", "providers", "fake", "script.go"))
	return err == nil
}

// LiveEnabled reports whether live-provider tests are switched on
// (SXH_LIVE_OPENAI=1).
func LiveEnabled() bool { return truthy(os.Getenv(EnvLive)) }

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

// LiveModel returns the live model name ($SXH_LIVE_MODEL or gpt-6-luna).
func LiveModel() string { return envOr(EnvLiveModel, "gpt-6-luna") }

// LiveOpenAI is the live OpenAI-compatible gateway: by default the
// local gateway http://localhost:4000/v1, model gpt-6-luna and a dummy
// key, each overridable through SXH_LIVE_BASE_URL, SXH_LIVE_MODEL and
// SXH_LIVE_API_KEY. The test is skipped unless SXH_LIVE_OPENAI=1.
func LiveOpenAI(tb testing.TB) Provider {
	tb.Helper()
	if !LiveEnabled() {
		tb.Skipf("live provider test: set %s=1 to run it against %s", EnvLive, envOr(EnvLiveBaseURL, "http://localhost:4000/v1"))
	}
	return Provider{
		name: "live",
		registry: map[string]any{
			// The daemon requires the fake provider to stay configured.
			"fake": map[string]any{"type": "fake", "model": FakeModel},
			"live": map[string]any{
				"type":      "openai",
				"model":     LiveModel(),
				"baseUrl":   envOr(EnvLiveBaseURL, "http://localhost:4000/v1"),
				"apiKeyEnv": liveKeyEnv,
				"timeout":   "120s",
			},
		},
		env: []string{liveKeyEnv + "=" + envOr(EnvLiveAPIKey, "dummy")},
	}
}

// Rule is a permission rule: tool-name patterns and allow|deny|ask.
type Rule struct {
	Tools  []string `json:"tools"`
	Effect string   `json:"effect"`
}

// Ask returns a rule that makes the named tools require approval.
func Ask(tools ...string) Rule { return Rule{Tools: tools, Effect: "ask"} }

// Allow returns a rule that allows the named tools.
func Allow(tools ...string) Rule { return Rule{Tools: tools, Effect: "allow"} }

// DaemonOptions configure StartDaemon.
type DaemonOptions struct {
	// Provider defaults to the fake provider without a script.
	Provider Provider
	// DefaultEffect is the permission default (default "allow"); Rules
	// are evaluated before it.
	DefaultEffect string
	Rules         []Rule
	// Config is merged over the generated settings document (nested
	// maps merge key by key), for settings the options above do not
	// cover: {"daemon": {"http": {...}}}, {"sandbox": {...}}, ...
	Config map[string]any
	// Env adds environment variables ("K=V") to the daemon process.
	Env []string
	// UserSettings is written as the daemon's user settings file
	// (<home>/.sxh/settings.json) before it starts: the preferences the
	// TUI reads through settings.get.
	UserSettings map[string]any
	// Bin overrides the sxh-daemon binary (default: $SXHD_BIN or built once).
	Bin string
}

// Daemon is a real sxh-daemon subprocess with a private data directory and a
// short Unix socket path.
type Daemon struct {
	tb  testing.TB
	bin string
	env []string

	// Dir holds everything the daemon owns; it is removed with the test.
	Dir        string
	Socket     string
	DataDir    string
	ConfigPath string
	LogPath    string
	GateDir    string
	scriptPath string
	// pprofSocket is the daemon's profiling socket (SXH_PPROF_SOCKET):
	// the harness reads the daemon's goroutine stacks there when a
	// scenario fails (DumpGoroutines).
	pprofSocket string
	// dumped is set once the goroutines were written for this test.
	dumped bool

	cmd    *exec.Cmd
	exited chan struct{}
}

func mergeMaps(dst, src map[string]any) {
	for k, v := range src {
		if sm, ok := v.(map[string]any); ok {
			if dm, ok := dst[k].(map[string]any); ok {
				mergeMaps(dm, sm)
				continue
			}
		}
		dst[k] = v
	}
}

// StartDaemon starts sxh-daemon and waits until it answers runtime.health. The
// daemon is stopped, and its log attached to a failing test, when the
// test ends.
func StartDaemon(tb testing.TB, o DaemonOptions) *Daemon {
	tb.Helper()
	bin := o.Bin
	if bin == "" {
		bin = DaemonBinary(tb)
	}
	// A short directory: the socket path must stay under the sun_path
	// limit (104-108 bytes), which t.TempDir() can exceed.
	dir := ShortTempDir(tb, "sxh-daemon-")
	d := &Daemon{
		tb: tb, bin: bin,
		Dir:        dir,
		Socket:     filepath.Join(dir, "s.sock"),
		DataDir:    filepath.Join(dir, "data"),
		ConfigPath: filepath.Join(dir, "daemon-settings.json"),
		LogPath:    filepath.Join(dir, "sxh-daemon.log"),
		GateDir:    filepath.Join(dir, "gates"),
		scriptPath: filepath.Join(dir, "script.json"),
		// p.sock: the socket path stays short (sun_path limit).
		pprofSocket: filepath.Join(dir, "p.sock"),
	}
	home := filepath.Join(dir, "home")
	for _, p := range []string{d.DataDir, d.GateDir, home} {
		if err := os.MkdirAll(p, 0o700); err != nil {
			tb.Fatal(err)
		}
	}
	if o.UserSettings != nil {
		raw, err := json.Marshal(o.UserSettings)
		if err != nil {
			tb.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Join(home, ".sxh"), 0o700); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(home, ".sxh", "settings.json"), raw, 0o600); err != nil {
			tb.Fatal(err)
		}
	}
	prov := o.Provider
	if prov.name == "" {
		prov = FakeScript("")
	}
	effect := o.DefaultEffect
	if effect == "" {
		effect = "allow"
	}
	rules := o.Rules
	if rules == nil {
		rules = []Rule{}
	}
	// The daemon's flag settings (sxh-daemon -settings): the "daemon"
	// section, the providers and the default model.
	cfg := map[string]any{
		"daemon": map[string]any{
			"dataDir":     d.DataDir,
			"database":    map[string]any{"path": filepath.Join(d.DataDir, "sxh.db")},
			"socket":      map[string]any{"path": d.Socket},
			"http":        map[string]any{"enabled": false},
			"artifacts":   map[string]any{"dir": filepath.Join(d.DataDir, "artifacts")},
			"log":         map[string]any{"level": "debug", "format": "text"},
			"workers":     map[string]any{"approvalWaitTimeout": "5m"},
			"permissions": map[string]any{"defaultEffect": effect, "rules": rules},
			// Scenarios open temporary workspaces nobody trusted: the
			// trust gate (on by default) is off unless a scenario turns
			// it on.
			"workspace": map[string]any{"requireTrust": false},
			// Generated session titles (HUB-31) are a model call of
			// their own: off, so a scripted provider sees the scenario's
			// calls only; a scenario about them turns the switch on.
			// Scripted subagents end with their report as plain text:
			// SubagentHandback is off unless a scenario turns it on.
			"agents": map[string]any{"autoName": false, "disableSubagentHandback": true},
		},
		"model":     prov.name + "/",
		"providers": prov.registry,
		// The scenarios predate the auto mode and script every model
		// call: sessions start in the manual mode, as with a configured
		// default, so no classifier request takes a scripted step. A
		// scenario about the auto mode clears permissions.defaultMode
		// (Config).
		"permissions": map[string]any{"defaultMode": "default"},
		// Prompt suggestions and the session recap are model calls of
		// their own (session.side_query purposes): off, so a scripted
		// provider sees the scenario's calls only.
		"promptSuggestionEnabled": false,
		"awaySummaryEnabled":      false,
		// The one-time auto-mode notice would change the auto-mode
		// scenarios' screens: accepted, as after Claude Code's opt-in.
		"skipAutoPermissionPrompt": true,
	}
	mergeMaps(cfg, o.Config)
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		tb.Fatal(err)
	}
	if err := os.WriteFile(d.ConfigPath, raw, 0o600); err != nil {
		tb.Fatal(err)
	}
	// Wakeups fire within seconds (Claude Code clamps them to 60 s).
	// SXH_PPROF_SOCKET: the daemon serves its profiles on a private
	// socket, so a failed scenario can attach the goroutine stacks of
	// a daemon that hung (DumpGoroutines). GOTRACEBACK=all: a daemon
	// that panics logs every goroutine.
	env := []string{"SXH_FAKE_GATE_DIR=" + d.GateDir, "SXH_TEST_WAKEUP_MIN_SECONDS=1",
		"SXH_PPROF_SOCKET=" + d.pprofSocket, "GOTRACEBACK=all"}
	if prov.script != "" {
		d.SetScript(prov.script)
		// The environment variable works on every daemon version that
		// has scripts; the config key script_path would be rejected as
		// an unknown field by older ones.
		env = append(env, "SXH_FAKE_SCRIPT="+d.scriptPath)
	}
	d.env = MergeEnv(baseEnv(home), env, prov.env, o.Env)

	tb.Cleanup(func() {
		if tb.Failed() {
			// Before the stop: the stacks of the daemon as the
			// scenario left it (a hang shows where it waits).
			d.DumpGoroutines("test failed")
		}
		d.Stop()
		if tb.Failed() {
			d.attachLog()
		}
	})
	d.start()
	return d
}

func (d *Daemon) start() {
	d.tb.Helper()
	logf, err := os.OpenFile(d.LogPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		d.tb.Fatal(err)
	}
	defer logf.Close()
	cmd := exec.Command(d.bin, "-settings", d.ConfigPath)
	cmd.Env = d.env
	cmd.Dir = d.Dir
	cmd.Stdout, cmd.Stderr = logf, logf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if err := cmd.Start(); err != nil {
		d.tb.Fatalf("start sxh-daemon: %v", err)
	}
	d.cmd, d.exited = cmd, make(chan struct{})
	exited := d.exited
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	d.waitHealthy()
}

func (d *Daemon) waitHealthy() {
	d.tb.Helper()
	deadline := time.Now().Add(Scale(20 * time.Second))
	var last error
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		c, err := client.DialUnix(ctx, d.Socket, client.Options{ClientID: "e2e-health"})
		if err == nil {
			_, err = c.Health(ctx)
			_ = c.Close()
		}
		cancel()
		if err == nil {
			return
		}
		last = err
		select {
		case <-d.exited:
			d.tb.Fatalf("sxh-daemon exited during start-up; log:\n%s", d.Logs())
		default:
		}
		if time.Now().After(deadline) {
			d.tb.Fatalf("sxh-daemon not healthy on %s: %v; log:\n%s", d.Socket, last, d.Logs())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// Running reports whether the daemon process is alive.
func (d *Daemon) Running() bool {
	if d.cmd == nil {
		return false
	}
	select {
	case <-d.exited:
		return false
	default:
		return true
	}
}

// PID returns the daemon's process id (0 when it is not running).
func (d *Daemon) PID() int {
	if !d.Running() {
		return 0
	}
	return d.cmd.Process.Pid
}

// Stop shuts the daemon down gracefully (SIGTERM, then SIGKILL after a
// grace period). It is a no-op when the daemon is not running.
func (d *Daemon) Stop() {
	if !d.Running() {
		return
	}
	_ = d.cmd.Process.Signal(syscall.SIGTERM)
	select {
	case <-d.exited:
	case <-time.After(Scale(10 * time.Second)):
		_ = d.cmd.Process.Kill()
		<-d.exited
	}
}

// Kill crashes the daemon (SIGKILL): no shutdown hooks run, the socket
// file is left behind, in-flight turns are abandoned.
func (d *Daemon) Kill() {
	if !d.Running() {
		return
	}
	_ = d.cmd.Process.Kill()
	<-d.exited
}

// Start starts the daemon again after Stop or Kill, on the same data
// directory and socket, and waits until it is healthy.
func (d *Daemon) Start() {
	d.tb.Helper()
	if d.Running() {
		d.tb.Fatal("harness: daemon already running")
	}
	d.start()
}

// Restart stops the daemon gracefully and starts it again.
func (d *Daemon) Restart() {
	d.tb.Helper()
	d.Stop()
	d.start()
}

// Logs returns the daemon's log (stdout and stderr, across restarts).
func (d *Daemon) Logs() string {
	b, _ := os.ReadFile(d.LogPath)
	return string(b)
}

// artifactDir is the daemon's failure artifact directory,
// <root>/daemon/<test name>.
func (d *Daemon) artifactDir() string {
	return filepath.Join(ArtifactRoot(), "daemon", safeName(strings.ReplaceAll(d.tb.Name(), "/", "__")))
}

// DumpGoroutines writes the running daemon's goroutine stacks
// (pprof goroutine?debug=2, read on its profiling socket) to
// goroutines.txt in the daemon's failure artifact directory, with why
// on the first line. It does not stop the daemon. Only the first dump
// of a test is written: call it where a hang is first seen (an RPC that
// timed out), before the test fails; the test's cleanup dumps a failed
// test that did not.
func (d *Daemon) DumpGoroutines(why string) {
	if d.dumped || !d.Running() {
		return
	}
	d.dumped = true
	dir := d.artifactDir()
	path := filepath.Join(dir, "goroutines.txt")
	body, err := d.goroutines()
	if err != nil {
		body = []byte("harness: goroutine dump failed: " + err.Error() + "\n")
	}
	head := fmt.Sprintf("# sxh-daemon goroutines at %s: %s\n\n", time.Now().UTC().Format(time.RFC3339Nano), why)
	if err := os.MkdirAll(dir, 0o755); err == nil {
		_ = os.WriteFile(path, append([]byte(head), body...), 0o644)
	}
	d.tb.Logf("sxh-daemon goroutines (%s): %s", why, path)
}

// goroutines reads the daemon's goroutine stacks on its profiling
// socket.
func (d *Daemon) goroutines() ([]byte, error) {
	hc := &http.Client{
		Timeout: 10 * time.Second,
		Transport: &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var dl net.Dialer
			return dl.DialContext(ctx, "unix", d.pprofSocket)
		}},
	}
	defer hc.CloseIdleConnections()
	resp, err := hc.Get("http://sxh-daemon/debug/pprof/goroutine?debug=2")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("%s: %s", resp.Status, b)
	}
	return b, nil
}

func (d *Daemon) attachLog() {
	logs := d.Logs()
	dir := d.artifactDir()
	path := filepath.Join(dir, "sxh-daemon.log")
	if err := os.MkdirAll(dir, 0o755); err == nil {
		_ = os.WriteFile(path, []byte(logs), 0o644)
	}
	d.tb.Logf("sxh-daemon log: %s; last lines:\n%s", path, tail([]byte(logs), 4096))
}

// SetScript installs a fake-provider script (the provider re-reads the
// file when it changes). The file is replaced atomically.
func (d *Daemon) SetScript(path string) {
	d.tb.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		d.tb.Fatalf("fake script: %v", err)
	}
	if !json.Valid(b) {
		d.tb.Fatalf("fake script %s: not valid JSON", path)
	}
	tmp := d.scriptPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		d.tb.Fatal(err)
	}
	if err := os.Rename(tmp, d.scriptPath); err != nil {
		d.tb.Fatal(err)
	}
}

// WaitHeld waits until a fake-provider stream is parked on the named
// gate (a script step with "hold": "<gate>"), i.e. the stream is frozen
// mid-flight.
func (d *Daemon) WaitHeld(gate string, timeout ...time.Duration) {
	d.tb.Helper()
	deadline := time.Now().Add(timeoutOf(timeout))
	held := filepath.Join(d.GateDir, gate+".held")
	for {
		if _, err := os.Stat(held); err == nil {
			return
		}
		if time.Now().After(deadline) {
			d.tb.Fatalf("timeout waiting for a stream to park on gate %q; sxh-daemon log tail:\n%s", gate, tail([]byte(d.Logs()), 2048))
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// Release opens a gate; streams parked on it continue, and later holds
// on it pass straight through until Rearm.
func (d *Daemon) Release(gate string) {
	d.tb.Helper()
	if err := os.WriteFile(filepath.Join(d.GateDir, gate), nil, 0o600); err != nil {
		d.tb.Fatal(err)
	}
}

// Rearm closes a released gate again.
func (d *Daemon) Rearm(gate string) {
	if err := os.Remove(filepath.Join(d.GateDir, gate)); err != nil && !errors.Is(err, os.ErrNotExist) {
		d.tb.Fatal(err)
	}
}

// Dial connects an SDK client to the daemon; it is closed with the test.
func (d *Daemon) Dial(clientID string) *client.Client {
	d.tb.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), Scale(10*time.Second))
	defer cancel()
	c, err := client.DialUnix(ctx, d.Socket, client.Options{ClientID: clientID})
	if err != nil {
		d.tb.Fatalf("dial sxh-daemon: %v", err)
	}
	d.tb.Cleanup(func() { _ = c.Close() })
	return c
}

// Do calls a protocol method with a fresh connection and decodes the
// result into a generic map (for one-off assertions on daemon state).
func (d *Daemon) Do(method string, params any) (map[string]any, error) {
	ctx, cancel := context.WithTimeout(context.Background(), Scale(10*time.Second))
	defer cancel()
	c, err := client.DialUnix(ctx, d.Socket, client.Options{ClientID: "e2e-probe"})
	if err != nil {
		return nil, fmt.Errorf("dial sxh-daemon: %w", err)
	}
	defer c.Close()
	var out map[string]any
	if err := c.Do(ctx, method, params, &out); err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			d.DumpGoroutines(method + ": " + err.Error())
		}
		return nil, err
	}
	return out, nil
}
