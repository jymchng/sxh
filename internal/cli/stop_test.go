package cli

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/server"
)

// `sxh daemon stop -settings <file>`: the flags may follow the subcommand.
// They used to be ignored, so stop looked in the default data directory.
func TestDaemonStopFlagsFollowSubcommand(t *testing.T) {
	isolate(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "settings.json")
	writeConfig(t, cfgPath, dir)
	cfg, err := clientPlan(parseStartFlags([]string{"-settings", cfgPath, "-socket", filepath.Join(dir, "x.sock")}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.DataDir != dir || cfg.Socket.Path != filepath.Join(dir, "x.sock") {
		t.Fatalf("plan ignored the flags: data_dir %q socket %q", cfg.DataDir, cfg.Socket.Path)
	}
}

// With neither a live pid nor an answering socket, stop says so and names
// both places it looked.
func TestDaemonStopNothingRunning(t *testing.T) {
	isolate(t)
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Workspace.RequireTrust = false // sessions in temporary folders nobody trusted
	cfg.DataDir = dir
	cfg.Socket.Path = filepath.Join(dir, "none.sock")
	_, err := stopDaemon(context.Background(), &cfg)
	if err == nil || !strings.Contains(err.Error(), config.PIDPath(cfg.Socket.Path)) || !strings.Contains(err.Error(), "does not answer") {
		t.Fatalf("err = %v", err)
	}
}

// A daemon without a pid file (auto-started by the TUI, or an older
// daemon) is stopped through its socket with runtime.shutdown, and stop
// returns once the socket no longer answers. A stale pid file (a process
// that no longer exists) falls back the same way.
func TestDaemonStopThroughSocket(t *testing.T) {
	isolate(t)
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Workspace.RequireTrust = false // sessions in temporary folders nobody trusted
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "d.db")
	cfg.Socket.Path = filepath.Join(dir, "d.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "artifacts")
	cfg.Log.Level = "error"
	if err := os.WriteFile(config.PIDPath(cfg.Socket.Path), []byte("999999999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	app, err := application.New(context.Background(), &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatal(err)
	}
	srv := server.New(app, &cfg)
	unix := server.NewUnixTransport(srv, cfg.Socket.Path)
	if err := unix.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { srv.Close(); _ = app.Close(context.Background()) })
	// The daemon main loop's part: stop listening once shutdown is asked.
	go func() {
		<-app.ShutdownRequested()
		_ = unix.Stop(context.Background())
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	how, err := stopDaemon(ctx, &cfg)
	if err != nil {
		t.Fatal(err)
	}
	if how != "socket "+cfg.Socket.Path {
		t.Fatalf("how = %q", how)
	}
}

// A pid file whose process is alive but is not an sxh-daemon (the pid
// was reused) is never signalled; a live sxh-daemon's is. The legacy
// <data_dir>/sxh.pid is not read: a daemon sharing the data directory
// but listening on another socket must not be stopped.
func TestDaemonPIDOnlyNamesALiveDaemon(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "s.sock.pid")
	other := exec.Command("sleep", "30")
	if err := other.Start(); err != nil {
		t.Skip("sleep:", err)
	}
	t.Cleanup(func() { _ = other.Process.Kill(); _ = other.Wait() })
	for _, c := range []struct {
		body string
		ok   bool
	}{
		{"", false}, {"x\n", false}, {"0\n", false}, {"999999999\n", false},
		{strconv.Itoa(other.Process.Pid) + "\n", false}, // alive, not sxh
	} {
		if err := os.WriteFile(path, []byte(c.body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, ok := daemonPID(path); ok != c.ok {
			t.Errorf("daemonPID(%q) ok = %v", c.body, ok)
		}
	}
	// A process whose program is named like the daemon is taken (a shell
	// run as "sxh-daemon"; "; :" keeps it from exec'ing sleep).
	bin := filepath.Join(dir, "sxh-daemon")
	if err := os.Symlink(mustLookPath(t, "sh"), bin); err != nil {
		t.Fatal(err)
	}
	fakeDaemon := exec.Command(bin, "-c", "sleep 30; :")
	if err := fakeDaemon.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fakeDaemon.Process.Kill(); _ = fakeDaemon.Wait() })
	if err := os.WriteFile(path, []byte(strconv.Itoa(fakeDaemon.Process.Pid)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Until the child has exec'd, /proc shows the test binary.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if raw, _ := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", fakeDaemon.Process.Pid)); strings.Contains(string(raw), "sxh-daemon") {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if pid, ok := daemonPID(path); !ok || pid != fakeDaemon.Process.Pid {
		t.Fatalf("daemonPID = %d %v, want the live daemon %d", pid, ok, fakeDaemon.Process.Pid)
	}
	if got := config.PIDPath("/run/x/sxh.sock"); got != "/run/x/sxh.sock.pid" {
		t.Fatalf("PIDPath = %q", got)
	}
}

func mustLookPath(t *testing.T, name string) string {
	t.Helper()
	p, err := exec.LookPath(name)
	if err != nil {
		t.Skip(name, err)
	}
	return p
}

// `sxh plugin` is listed; it runs in sxh-daemon (ARCH-01: the client
// links no extension loader), see internal/plugins/plugincli.
func TestPluginIsListedSubcommand(t *testing.T) {
	if !IsCommand("plugin") || !strings.Contains(Usage, "sxh plugin validate") {
		t.Fatal("plugin is not a listed subcommand")
	}
}
