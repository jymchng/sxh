package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/version"
	"github.com/sxh-io/sxh/pkg/client"
)

// fakeAuto is an autoRestarter over test seams: settings keys, files
// signature, idleness and the binary are set by the test.
type fakeAuto struct {
	a        *autoRestarter
	keys     map[string]string
	keysErr  error
	cfg      *config.Config
	sig      string
	busy     bool
	envKey   bool
	fileID   string
	probeVer string
	probeErr error
	notices  []application.DaemonRestartNotice
	requests []restartRequest
	refuse   bool
	now      time.Time
}

func newFakeAuto(t *testing.T) *fakeAuto {
	t.Helper()
	f := &fakeAuto{
		keys:   map[string]string{"providers": "user\x00/u\x00{\"a\":1}\n"},
		cfg:    &config.Config{},
		sig:    "s0",
		fileID: "id0",
		now:    time.Unix(1000, 0),
	}
	a := &autoRestarter{
		log: slog.New(slog.NewTextHandler(io.Discard, nil)),
		load: func() (*config.Config, error) {
			if f.keysErr != nil {
				return nil, f.keysErr
			}
			return f.cfg, nil
		},
		keys: func() (map[string]string, error) {
			cp := map[string]string{}
			for k, v := range f.keys {
				cp[k] = v
			}
			return cp, nil
		},
		envKey: func() bool { return f.envKey },
		sig:    func() string { return f.sig },
		idle:   func(context.Context) bool { return !f.busy },
		notify: func(_ context.Context, n application.DaemonRestartNotice) { f.notices = append(f.notices, n) },
		request: func(r restartRequest) bool {
			if f.refuse {
				return false
			}
			f.requests = append(f.requests, r)
			return true
		},
		probe:         func(context.Context, string) (string, error) { return f.probeVer, f.probeErr },
		fileID:        func(string) (string, error) { return f.fileID, nil },
		interval:      time.Second,
		providerEvery: 10 * time.Second,
		binaryEvery:   5 * time.Second,
		failed:        map[string]bool{},
		warned:        map[string]bool{},
	}
	keys, _ := a.keys()
	a.start(keys, f.sig, "/bin/sxh-daemon")
	a.lastProvider, a.lastBinary = f.now, f.now
	f.a = a
	return f
}

func (f *fakeAuto) tick() {
	f.now = f.now.Add(time.Second)
	f.a.tick(context.Background(), f.now)
}

func TestAutoRestartSettingsChangeRestartsWhenIdle(t *testing.T) {
	f := newFakeAuto(t)
	f.tick()
	if len(f.requests) != 0 {
		t.Fatal("restart without a change")
	}
	// An edit of providers: the files change, then stay the same.
	f.keys["providers"] = "user\x00/u\x00{\"a\":2}\n"
	f.sig = "s1"
	f.busy = true
	f.tick() // changed: waits for one stable check
	if f.a.pending != nil {
		t.Fatal("evaluated before the files were stable")
	}
	f.tick() // stable: evaluated; a turn runs
	if f.a.pending == nil || f.a.pending.reason != reasonSettings {
		t.Fatalf("pending = %+v", f.a.pending)
	}
	if len(f.requests) != 0 {
		t.Fatal("restarted while a turn runs")
	}
	if len(f.notices) != 1 || f.notices[0].Phase != application.RestartPending ||
		f.notices[0].Message != "sxh-daemon settings changed (providers) · restarts when no turn is running" {
		t.Fatalf("notices = %+v", f.notices)
	}
	f.tick() // still busy: no second pending notice
	if len(f.notices) != 1 {
		t.Fatalf("notices = %+v", f.notices)
	}
	f.busy = false
	f.tick()
	if len(f.requests) != 1 || f.requests[0].reason != reasonSettings || f.requests[0].target == "" || f.requests[0].drain != restartDrain {
		t.Fatalf("requests = %+v", f.requests)
	}
	last := f.notices[len(f.notices)-1]
	if last.Phase != application.RestartNow || last.Message != "sxh-daemon settings changed (providers) · restarting to apply" {
		t.Fatalf("notice = %+v", last)
	}
	f.tick()
	if len(f.requests) != 1 {
		t.Fatal("restart requested twice")
	}
}

func TestAutoRestartIgnoresFormattingAndSessionKeys(t *testing.T) {
	f := newFakeAuto(t)
	// The files changed (a session key, or whitespace) but the
	// daemon-level keys read the same.
	f.sig = "s1"
	f.tick()
	f.tick()
	f.busy = false
	f.tick()
	if f.a.pending != nil || len(f.requests) != 0 || len(f.notices) != 0 {
		t.Fatalf("pending=%+v requests=%+v notices=%+v", f.a.pending, f.requests, f.notices)
	}
}

func TestAutoRestartInvalidEditKeepsConfiguration(t *testing.T) {
	f := newFakeAuto(t)
	f.keysErr = errors.New("config: /u: providers.x: unknown type")
	f.sig = "s1"
	f.tick()
	f.tick()
	f.tick()
	if len(f.requests) != 0 || f.a.pending != nil {
		t.Fatal("an invalid edit restarted the daemon")
	}
	if len(f.notices) != 1 || f.notices[0].Phase != application.RestartInvalid ||
		f.notices[0].Message != "sxh-daemon settings have an error and didn't load · run sxh doctor" {
		t.Fatalf("notices = %+v", f.notices)
	}
	// The same error again is not repeated.
	f.sig = "s2"
	f.tick()
	f.tick()
	if len(f.notices) != 1 {
		t.Fatalf("notices = %+v", f.notices)
	}
	// Fixed: the valid change restarts.
	f.keysErr = nil
	f.keys["daemon"] = "user\x00/u\x00{\"log\":{}}\n"
	f.sig = "s3"
	f.tick()
	f.tick()
	if len(f.requests) != 1 {
		t.Fatalf("requests = %+v", f.requests)
	}
}

func TestAutoRestartEditedBackDropsPending(t *testing.T) {
	f := newFakeAuto(t)
	f.busy = true
	old := f.keys["providers"]
	f.keys["providers"] = "changed"
	f.sig = "s1"
	f.tick()
	f.tick()
	if f.a.pending == nil {
		t.Fatal("no pending restart")
	}
	f.keys["providers"] = old
	f.sig = "s2"
	f.tick()
	f.tick()
	if f.a.pending != nil {
		t.Fatal("an edit undone still restarts")
	}
}

func TestAutoRestartNeverLoops(t *testing.T) {
	f := newFakeAuto(t)
	f.keys["apiKeyHelper"] = "user\x00/u\x00\"x\"\n"
	f.sig = "s1"
	f.tick()
	f.tick()
	if len(f.requests) != 1 {
		t.Fatalf("requests = %+v", f.requests)
	}
	target := f.requests[0].target

	// The hand-over failed: never tried again for the same change.
	f.a.restartFailed(context.Background(), target, errors.New("boom"))
	last := f.notices[len(f.notices)-1]
	if last.Phase != application.RestartFailed || !strings.Contains(last.Message, "run sxh daemon restart to retry") {
		t.Fatalf("notice = %+v", last)
	}
	f.sig = "s2"
	f.tick()
	f.tick()
	f.tick()
	if len(f.requests) != 1 {
		t.Fatalf("retried a failed restart: %+v", f.requests)
	}

	// A successor started for this change that still sees it does not
	// restart again.
	g := newFakeAuto(t)
	g.a.startedFor = target
	g.keys["apiKeyHelper"] = "user\x00/u\x00\"x\"\n"
	g.sig = "s1"
	g.tick()
	g.tick()
	g.tick()
	if len(g.requests) != 0 {
		t.Fatalf("successor restarted again for its own change: %+v", g.requests)
	}
}

func TestAutoRestartFirstProviderKey(t *testing.T) {
	f := newFakeAuto(t)
	f.a.unconfigured = true
	f.cfg = unconfiguredConfig()
	// No change for providerEvery: nothing.
	for i := 0; i < 12; i++ {
		f.tick()
	}
	if len(f.requests) != 0 {
		t.Fatal("restart without a key")
	}
	// `sxh auth set anthropic`: the configuration now finds a provider.
	f.cfg = &config.Config{}
	for i := 0; i < 11 && len(f.requests) == 0; i++ {
		f.tick()
	}
	if len(f.requests) != 1 || f.requests[0].reason != reasonProvider {
		t.Fatalf("requests = %+v", f.requests)
	}
	if n := f.notices[len(f.notices)-1]; n.Message != "Provider key found · sxh-daemon restarting to apply" {
		t.Fatalf("notice = %+v", n)
	}

	// A settings env key: detected by the next daemon.
	g := newFakeAuto(t)
	g.a.unconfigured = true
	g.cfg = unconfiguredConfig()
	g.envKey = true
	g.sig = "s1"
	g.tick()
	g.tick()
	if len(g.requests) != 1 || g.requests[0].reason != reasonProvider {
		t.Fatalf("requests = %+v", g.requests)
	}

	// A configured daemon ignores keys appearing.
	h := newFakeAuto(t)
	h.envKey = true
	h.sig = "s1"
	h.tick()
	h.tick()
	if len(h.requests) != 0 {
		t.Fatalf("requests = %+v", h.requests)
	}
}

func unconfiguredConfig() *config.Config {
	return &config.Config{Providers: config.Providers{Default: config.UnconfiguredName,
		Registry: map[string]config.ProviderConfig{config.UnconfiguredName: {Type: config.ProviderTypeUnconfigured}}}}
}

func TestAutoRestartBinaryReplaced(t *testing.T) {
	cur := version.Version
	t.Cleanup(func() { version.Version = cur })
	version.Version = "1.2.3"

	f := newFakeAuto(t)
	f.fileID = "id1"
	f.probeVer = "1.2.4"
	for i := 0; i < 5; i++ {
		f.tick() // first check sees the new file
	}
	if f.a.pending != nil {
		t.Fatal("restarted before the file was stable")
	}
	for i := 0; i < 5; i++ {
		f.tick()
	}
	if len(f.requests) != 1 || f.requests[0].reason != reasonBinary || f.requests[0].target != "binary:id1" {
		t.Fatalf("requests = %+v", f.requests)
	}
	if n := f.notices[len(f.notices)-1]; n.Message != "sxh-daemon 1.2.4 installed · restarting to apply" || n.Version != "1.2.4" {
		t.Fatalf("notice = %+v", n)
	}

	// Never a downgrade.
	g := newFakeAuto(t)
	g.fileID = "id1"
	g.probeVer = "1.2.2"
	for i := 0; i < 20; i++ {
		g.tick()
	}
	if len(g.requests) != 0 || g.a.pending != nil {
		t.Fatalf("downgraded: %+v", g.requests)
	}

	// The same version rebuilt: restarts.
	h := newFakeAuto(t)
	h.fileID = "id1"
	h.probeVer = "1.2.3"
	for i := 0; i < 10; i++ {
		h.tick()
	}
	if len(h.requests) != 1 {
		t.Fatalf("rebuild not restarted: %+v", h.requests)
	}

	// A binary that does not run: not restarted.
	k := newFakeAuto(t)
	k.fileID = "id1"
	k.probeErr = errors.New("exec format error")
	for i := 0; i < 20; i++ {
		k.tick()
	}
	if len(k.requests) != 0 {
		t.Fatalf("restarted onto a broken binary: %+v", k.requests)
	}
}

func TestAutoRestartRetriesWhenRestartUnderWay(t *testing.T) {
	f := newFakeAuto(t)
	f.refuse = true
	f.keys["providers"] = "x"
	f.sig = "s1"
	f.tick()
	f.tick()
	if len(f.requests) != 0 || f.a.pending == nil {
		t.Fatal("pending dropped while a manual restart was under way")
	}
	f.refuse = false
	f.tick()
	if len(f.requests) != 1 {
		t.Fatalf("requests = %+v", f.requests)
	}
}

func TestDaemonKeyValuesCanonical(t *testing.T) {
	dir := t.TempDir()
	user := filepath.Join(dir, "settings.json")
	t.Setenv(config.EnvUserFile, user)
	t.Setenv(config.EnvManagedFile, filepath.Join(dir, "none.json"))
	t.Setenv(config.EnvSettings, "")
	write := func(s string) map[string]string {
		t.Helper()
		if err := os.WriteFile(user, []byte(s), 0o600); err != nil {
			t.Fatal(err)
		}
		k, err := daemonKeyValues("")
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	a := write(`{"providers":{"x":{"type":"openai","model":"m"}},"permissions":{"allow":[]}}`)
	b := write(`{
  "permissions": {"allow": ["Bash"]},
  "providers": {"x": {"model": "m", "type": "openai"}}
}`)
	if got := changedKeys(a, b); len(got) != 0 {
		t.Fatalf("formatting or a session key counted: %v", got)
	}
	c := write(`{"providers":{"x":{"type":"openai","model":"n"}},"apiKeyHelper":"h"}`)
	if got := changedKeys(b, c); strings.Join(got, ",") != "apiKeyHelper,providers" {
		t.Fatalf("changed = %v", got)
	}
	if targetKey(a, false) != targetKey(b, false) || targetKey(b, false) == targetKey(c, false) || targetKey(a, false) == targetKey(a, true) {
		t.Fatal("targetKey does not follow the values")
	}
}

func TestTakeRestartTarget(t *testing.T) {
	t.Setenv(envRestartTarget, "settings:abc")
	if got := takeRestartTarget(); got != "settings:abc" {
		t.Fatalf("got %q", got)
	}
	if _, ok := os.LookupEnv(envRestartTarget); ok {
		t.Fatal("the variable stays in the environment")
	}
	t.Setenv(envAutoRestart, "0")
	if !autoRestartOff() {
		t.Fatal("SXH_DAEMON_AUTO_RESTART=0 not honoured")
	}
}

// plainDaemonEnv makes this test binary run as sxh-daemon (TestMain):
// its restart executes the test binary again, with the same variable.
const plainDaemonEnv = "SXH_TEST_PLAIN_DAEMON"

// OWN-101, end to end: an edit of a daemon-level key in the daemon's
// flag settings file restarts the daemon by itself (a new pid behind
// the same socket), once; an invalid edit does not restart it.
func TestAutoRestartOnDaemonSettingsEdit(t *testing.T) {
	e := newDaemonEnv(t, "info")
	d := e.command(os.Args[0], plainDaemonEnv+"=1")
	var log syncBuffer
	d.Stdout, d.Stderr = &log, &log
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	pidPath := config.PIDPath(e.sock)
	readPID := func() string {
		b, _ := os.ReadFile(pidPath)
		return strings.TrimSpace(string(b))
	}
	waitFor(t, d, log.String, "daemon ready", func() bool { return readPID() != "" })
	first := readPID()
	// runtime.health names the binary; the feature is advertised.
	{
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		c, err := client.DialUnix(ctx, e.sock, client.Options{})
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		h, err := c.Health(ctx)
		var caps struct {
			Features []string `json:"features"`
		}
		cerr := c.Do(ctx, "runtime.capabilities", map[string]any{}, &caps)
		_ = c.Close()
		cancel()
		if err != nil || cerr != nil {
			t.Fatal(err, cerr)
		}
		exe, _ := version.Executable()
		if id, _ := h["build_id"].(string); !strings.HasPrefix(id, version.String()+"+") || h["executable"] != exe {
			t.Errorf("health: %v (executable %s)", h, exe)
		}
		if !slices.Contains(caps.Features, "daemon_auto_restart") {
			t.Errorf("features: %v", caps.Features)
		}
	}
	t.Cleanup(func() {
		if pid := readPID(); pid != "" {
			if p, err := strconv.Atoi(pid); err == nil {
				_ = syscall.Kill(p, syscall.SIGTERM)
			}
		}
		_ = d.Process.Kill()
	})

	body, _ := os.ReadFile(e.cfg)
	edited := strings.Replace(string(body), `"level":"info"`, `"level":"warn"`, 1)
	if edited == string(body) {
		t.Fatalf("settings %s", body)
	}
	if err := os.WriteFile(e.cfg, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, d, log.String, "restarted by itself", func() bool { p := readPID(); return p != "" && p != first })
	if !strings.Contains(log.String(), `"reason":"settings"`) {
		t.Errorf("the restart does not say why:\n%s", log.String())
	}
	second := readPID()

	// An invalid edit: kept, no restart.
	if err := os.WriteFile(e.cfg, []byte(strings.Replace(edited, `"level":"warn"`, `"level":42`, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	time.Sleep(4 * time.Second)
	if p := readPID(); p != second {
		t.Fatalf("an invalid edit restarted the daemon (%s -> %s)\n%s", second, p, log.String())
	}
	if !strings.Contains(log.String(), "daemon settings changed but do not load") {
		t.Errorf("the invalid edit was not reported:\n%s", log.String())
	}
	// No loop: the successor stays.
	if !runtimedir.Live(e.sock) {
		t.Fatalf("the socket does not answer\n%s", log.String())
	}
}

// syncBuffer is a bytes.Buffer safe for the daemon's writes and the
// test's reads.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}
