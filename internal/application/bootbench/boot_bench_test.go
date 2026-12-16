package bootbench_test

// Daemon boot benchmarks (OWN-070, docs/perf/research/startup.md): the
// cost of application.New with every registered module, on a fresh
// database (first start: migrations) and on an existing one (every
// later start). They run only with -bench:
//
//	go test ./internal/application/bootbench -run '^$' -bench BenchmarkDaemonBoot -benchtime 10x -cpuprofile /tmp/boot.prof

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	_ "github.com/sxh-io/sxh/internal/modules/all"
	"github.com/sxh-io/sxh/internal/observability"
)

func bootConfig(b *testing.B, dir string) *config.Config {
	b.Helper()
	cfg := config.Default()
	cfg.DataDir = filepath.Join(dir, "data")
	cfg.DerivePaths()
	cfg.HTTP.Enabled = false
	cfg.Log.Level = "error"
	return &cfg
}

// bootHome points HOME and the sxh directories at an empty folder, so
// the benchmark never reads the machine's ~/.sxh or ~/.claude.
func bootHome(b *testing.B) string {
	b.Helper()
	dir := b.TempDir()
	home := filepath.Join(dir, "home")
	if err := os.MkdirAll(home, 0o700); err != nil {
		b.Fatal(err)
	}
	b.Setenv("HOME", home)
	b.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	b.Setenv("SXH_CONFIG_DIR", "")
	b.Setenv("CLAUDE_CONFIG_DIR", "")
	return dir
}

func bootOnce(b *testing.B, cfg *config.Config) {
	b.Helper()
	app, err := application.New(context.Background(), cfg, observability.NewNopLogger())
	if err != nil {
		b.Fatal(err)
	}
	if err := app.Close(context.Background()); err != nil {
		b.Fatal(err)
	}
}

// BenchmarkDaemonBootFreshDB is the first start: an empty data folder.
func BenchmarkDaemonBootFreshDB(b *testing.B) {
	bootHome(b)
	for b.Loop() {
		b.StopTimer()
		cfg := bootConfig(b, b.TempDir())
		b.StartTimer()
		bootOnce(b, cfg)
	}
}

// BenchmarkDaemonBootExistingDB is every later start: the database and
// its migrations are in place.
func BenchmarkDaemonBootExistingDB(b *testing.B) {
	dir := bootHome(b)
	cfg := bootConfig(b, dir)
	bootOnce(b, cfg)
	for b.Loop() {
		bootOnce(b, cfg)
	}
}

// BenchmarkDaemonBindExistingDB is the Bind phase of a later start
// (PERF-BOOT-11, application.Open): what runs before the daemon binds its
// socket. The Ready phase (Start: recovery, the modules' Recover,
// resumed turns, the queue drain) runs after it; Close waits for neither.
func BenchmarkDaemonBindExistingDB(b *testing.B) {
	dir := bootHome(b)
	cfg := bootConfig(b, dir)
	bootOnce(b, cfg)
	for b.Loop() {
		app, err := application.Open(context.Background(), cfg, observability.NewNopLogger(), application.Options{})
		if err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		if err := app.Close(context.Background()); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}

// BenchmarkDaemonReadyExistingDB is the Ready phase of a later start
// (application's Start), timed alone.
func BenchmarkDaemonReadyExistingDB(b *testing.B) {
	dir := bootHome(b)
	cfg := bootConfig(b, dir)
	bootOnce(b, cfg)
	for b.Loop() {
		b.StopTimer()
		app, err := application.Open(context.Background(), cfg, observability.NewNopLogger(), application.Options{})
		if err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
		if err := app.Start(context.Background()); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		if err := app.Close(context.Background()); err != nil {
			b.Fatal(err)
		}
		b.StartTimer()
	}
}
