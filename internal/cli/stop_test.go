package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/server"
)

// `sxh daemon stop -config <file>`: the flags may follow the subcommand.
// They used to be ignored, so stop looked in the default data directory.
func TestDaemonStopFlagsFollowSubcommand(t *testing.T) {
	isolate(t)
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "config.json")
	writeConfig(t, cfgPath, dir)
	cfg, err := clientPlan(parseStartFlags([]string{"-config", cfgPath, "-socket", filepath.Join(dir, "x.sock")}))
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
	cfg.DataDir = dir
	cfg.Socket.Path = filepath.Join(dir, "none.sock")
	_, err := stopDaemon(context.Background(), &cfg)
	if err == nil || !strings.Contains(err.Error(), "sxh.pid") || !strings.Contains(err.Error(), "none.sock") {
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
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "d.db")
	cfg.Socket.Path = filepath.Join(dir, "d.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "artifacts")
	cfg.Log.Level = "error"
	if err := os.WriteFile(filepath.Join(dir, "sxh.pid"), []byte("999999999\n"), 0o600); err != nil {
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

// `sxh plugin` is listed; it runs in sxh-daemon (ARCH-01: the client
// links no extension loader), see internal/plugins/plugincli.
func TestPluginIsListedSubcommand(t *testing.T) {
	if !IsCommand("plugin") || !strings.Contains(Usage, "sxh plugin validate") {
		t.Fatal("plugin is not a listed subcommand")
	}
}
