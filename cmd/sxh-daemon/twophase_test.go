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

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// readyGateEnv makes this test binary run as sxh-daemon (TestMain) with
// a module whose Recover holds the Ready phase until its context ends
// (a stop); the variable names the file created once Recover is entered.
const readyGateEnv = "SXH_TEST_READY_GATE"

func TestMain(m *testing.M) {
	if entered := os.Getenv(readyGateEnv); entered != "" {
		application.RegisterModule("test_ready_gate", func() application.Module { return &readyGateModule{entered: entered} })
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// readyGateModule's Recover blocks until the Ready phase is cancelled.
type readyGateModule struct{ entered string }

func (*readyGateModule) Name() string                     { return "test_ready_gate" }
func (*readyGateModule) Init(*application.Services) error { return nil }
func (m *readyGateModule) Recover(ctx context.Context) error {
	if err := os.WriteFile(m.entered, nil, 0o600); err != nil {
		return err
	}
	<-ctx.Done()
	return ctx.Err()
}
func (*readyGateModule) Close(context.Context) error { return nil }

// daemonEnv is a private home, settings file, socket and database for a
// daemon under test.
type daemonEnv struct {
	dir, cfg, sock, db string
	env                []string
}

func newDaemonEnv(t *testing.T, logLevel string) *daemonEnv {
	t.Helper()
	// Short: the socket path must fit sun_path.
	dir, err := os.MkdirTemp("", "sxhtp")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	e := &daemonEnv{dir: dir, cfg: filepath.Join(dir, "c.json"), sock: filepath.Join(dir, "d.sock"), db: filepath.Join(dir, "db", "sxh.db")}
	e.env = []string{"HOME=" + dir, "XDG_CONFIG_HOME=" + filepath.Join(dir, ".config"),
		"XDG_RUNTIME_DIR=" + filepath.Join(dir, "run"), "PATH=" + os.Getenv("PATH")}
	body := fmt.Sprintf(`{"daemon":{"socket":{"path":%q},"database":{"path":%q},"http":{"enabled":false},"log":{"level":%q}}}`, e.sock, e.db, logLevel)
	if err := os.WriteFile(e.cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return e
}

func (e *daemonEnv) command(bin string, env ...string) *exec.Cmd {
	d := exec.Command(bin, "-settings", e.cfg)
	d.Env = append(append([]string(nil), e.env...), env...)
	d.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return d
}

// waitFor polls cond until it holds (60 s).
func waitFor(t *testing.T, d *exec.Cmd, log *bytes.Buffer, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			_ = d.Process.Kill()
			t.Fatalf("%s: timed out\n%s", what, log.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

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
	e := newDaemonEnv(t, "error")
	sock, db := e.sock, e.db

	// A first start creates the database and recovers (the pid file is
	// written once the Ready phase is done); it stops on SIGTERM.
	d := e.command(bin)
	var log1 bytes.Buffer
	d.Stdout, d.Stderr = &log1, &log1
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, d, &log1, "first daemon ready", func() bool { return exists(config.PIDPath(sock)) })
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

	d = e.command(bin)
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

// PERF-BOOT-11: a stop (SIGTERM) while the Ready phase runs (a module's
// Recover holds it) is a stop, not a failed start: exit status 0, the
// stop's log ("shutting down", reason signal, then "sxh daemon
// stopped"), and the socket and pid files removed.
func TestStopDuringReadyIsAStop(t *testing.T) {
	e := newDaemonEnv(t, "info")
	entered := filepath.Join(e.dir, "recovering")
	d := e.command(os.Args[0], readyGateEnv+"="+entered)
	var log bytes.Buffer
	d.Stdout, d.Stderr = &log, &log
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	waitFor(t, d, &log, "Ready phase held", func() bool { return exists(entered) && runtimedir.Live(e.sock) })
	_ = d.Process.Signal(syscall.SIGTERM)
	done := make(chan error, 1)
	go func() { done <- d.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("exit: %v\n%s", err, log.String())
		}
	case <-time.After(60 * time.Second):
		_ = d.Process.Kill()
		t.Fatalf("the daemon did not stop\n%s", log.String())
	}
	out := log.String()
	stopAt := strings.Index(out, `"msg":"shutting down","reason":"signal"`)
	if stopAt < 0 || !strings.Contains(out[stopAt:], `"msg":"sxh daemon stopped"`) {
		t.Errorf("not the stop's log:\n%s", out)
	}
	if strings.Contains(out, "sxh-daemon:") || strings.Contains(out, "sxh daemon started") {
		t.Errorf("reported as a start (failed or done):\n%s", out)
	}
	if exists(e.sock) {
		t.Error("the socket file is left")
	}
	if exists(config.PIDPath(e.sock)) {
		t.Error("the pid file is left")
	}
}
