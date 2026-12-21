package daemonlink_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// OWN-100: a restarted sxh-daemon keeps no session keys; the link sends
// the keys of its shell again when it re-attaches, so the session keeps
// using them (runtime.keys for the session says shell: true before and
// after the restart).
func TestLinkResendsSessionKeysAfterRestart(t *testing.T) {
	if testing.Short() {
		t.Skip("builds and runs sxh-daemon")
	}
	bin := t.TempDir()
	build := exec.Command("go", "build", "-buildvcs=false", "-o", filepath.Join(bin, "sxh-daemon"), "./cmd/sxh-daemon")
	build.Dir = filepath.Join("..", "..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	dir, err := os.MkdirTemp("", "sxhks")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "rt", "sxh.sock")
	data := filepath.Join(dir, "data")
	if err := os.MkdirAll(filepath.Dir(sock), 0o700); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "cfg.json")
	body := fmt.Sprintf(`{"daemon":{"dataDir":%q,"socket":{"path":%q},"http":{"enabled":false},"log":{"level":"info"},"workspace":{"requireTrust":false}},
		"model":"gw/m","providers":{"gw":{"type":"openai","model":"m","baseUrl":"http://127.0.0.1:9/v1","apiKeyEnv":"TEST_LINK_GW_KEY"}}}`, data, sock)
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfghome"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "statehome"))
	t.Setenv("TEST_LINK_GW_KEY", "")
	start := daemonlink.AutostartOptions{Socket: sock, DataDir: data, ConfigPath: cfg, ClientID: "tui-keys",
		Binary: filepath.Join(bin, "sxh-daemon"), Wait: 20 * time.Second}
	pidOf := func() int {
		raw, _ := os.ReadFile(config.PIDPath(sock))
		pid, _ := strconv.Atoi(strings.TrimSpace(string(raw)))
		return pid
	}
	t.Cleanup(func() {
		if pid := pidOf(); pid > 0 {
			_ = syscall.Kill(pid, syscall.SIGTERM)
			for i := 0; i < 100 && syscall.Kill(pid, 0) == nil; i++ {
				time.Sleep(50 * time.Millisecond)
			}
		}
		if t.Failed() {
			raw, _ := os.ReadFile(filepath.Join(data, "daemon.log"))
			t.Logf("daemon log:\n%s", raw)
		}
		_ = os.RemoveAll(dir)
	})
	ctx := context.Background()
	if err := daemonlink.EnsureDaemon(ctx, start); err != nil {
		t.Fatal(err)
	}
	l, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: sock, ClientID: "tui-keys",
		Respawn: func(ctx context.Context) error { return daemonlink.EnsureDaemon(ctx, start) }})
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	caps, err := l.Capabilities(ctx)
	if err != nil || !caps.Features["session_keys"] {
		t.Fatalf("session_keys not advertised: %v", err)
	}
	ws := filepath.Join(dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	sess, err := l.CreateSession(ctx, "keys", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	environ := []string{"PATH=/usr/bin", "TEST_LINK_GW_KEY=sk-test-link-shell-8888"}
	if _, err := daemonlink.ApplyLaunchEnv(ctx, l, caps, sess.ID, environ); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Attach(ctx, sess.ID, daemonlink.RoleApprover); err != nil {
		t.Fatal(err)
	}
	shell := func() bool {
		var raw json.RawMessage
		if l.Call(ctx, "runtime.keys", map[string]any{"session_id": sess.ID}, &raw) != nil {
			return false
		}
		return strings.Contains(string(raw), `"shell":true`) && !strings.Contains(string(raw), "sk-test-link-shell-8888")
	}
	if !shell() {
		t.Fatal("the session did not take the shell's key")
	}
	oldPID := pidOf()
	if err := l.Call(ctx, "runtime.restart", map[string]any{"drain_ms": 2000}, nil); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, "a new daemon", func() bool { p := pidOf(); return p > 0 && p != oldPID && runtimedir.Live(sock) })
	waitUntil(t, "the keys sent again", shell)
	if raw, err := os.ReadFile(filepath.Join(data, "daemon.log")); err == nil && strings.Contains(string(raw), "sk-test-link-shell-8888") {
		t.Fatal("the key reached the daemon log")
	}
}
