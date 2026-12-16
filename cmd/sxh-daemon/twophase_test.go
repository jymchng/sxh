package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// PERF-BOOT-11: a failure of the Ready phase (here recovery, on a
// database whose idempotency table is gone) is reported as a failed
// start always was: "sxh-daemon: daemon: <why>" on stderr, exit status
// 1, and the socket and pid files the Bind phase created are removed.
func TestReadyFailureReportedAsStartFailure(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "sxh-daemon")
	build := exec.Command("go", "build", "-buildvcs=false", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	dir, err := os.MkdirTemp("", "sxhtp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	env := []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + filepath.Join(dir, ".config"),
		"XDG_RUNTIME_DIR=" + filepath.Join(dir, "run"), "PATH=" + os.Getenv("PATH")}
	cfg, sock, db := filepath.Join(dir, "c.json"), filepath.Join(dir, "d.sock"), filepath.Join(dir, "db", "sxh.db")
	body := fmt.Sprintf(`{"daemon":{"socket":{"path":%q},"database":{"path":%q},"http":{"enabled":false},"log":{"level":"error"}}}`, sock, db)
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func() *exec.Cmd {
		d := exec.Command(bin, "-settings", cfg)
		d.Env = env
		d.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		return d
	}

	// A first start creates the database; it stops on SIGTERM.
	d := run()
	var log1 bytes.Buffer
	d.Stdout, d.Stderr = &log1, &log1
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(60 * time.Second)
	for !runtimedir.Live(sock) {
		if time.Now().After(deadline) {
			_ = d.Process.Kill()
			t.Fatalf("daemon did not start\n%s", log1.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = d.Process.Signal(syscall.SIGTERM)
	if err := d.Wait(); err != nil {
		t.Fatalf("first daemon: %v\n%s", err, log1.String())
	}

	// Recovery now fails.
	ctx := context.Background()
	h, err := sqlite.Open(ctx, db, time.Second, 1)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.SQL().ExecContext(ctx, `DROP TABLE idempotency_keys`); err != nil {
		t.Fatal(err)
	}
	_ = h.Close()

	d = run()
	var stderr bytes.Buffer
	d.Stderr = &stderr
	done := make(chan error, 1)
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { done <- d.Wait() }()
	select {
	case err = <-done:
	case <-time.After(60 * time.Second):
		_ = d.Process.Kill()
		t.Fatal("the daemon did not exit")
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 1 {
		t.Fatalf("exit: %v", err)
	}
	if want := "sxh-daemon: daemon: recovery: idempotency cleanup: "; !strings.Contains(stderr.String(), want) {
		t.Fatalf("stderr %q, want %q", stderr.String(), want)
	}
	if _, err := os.Lstat(sock); !os.IsNotExist(err) {
		t.Errorf("the socket file is left: %v", err)
	}
	if _, err := os.Lstat(config.PIDPath(sock)); !os.IsNotExist(err) {
		t.Errorf("the pid file is left: %v", err)
	}
}
