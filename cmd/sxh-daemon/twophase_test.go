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

// stuckCloseEnv makes this test binary run as sxh-daemon with a module
// whose Close never returns, whatever its deadline (a stop that hangs).
const stuckCloseEnv = "SXH_TEST_STUCK_CLOSE"

func TestMain(m *testing.M) {
	entered, stuck := os.Getenv(readyGateEnv), os.Getenv(stuckCloseEnv) != ""
	if os.Getenv(plainDaemonEnv) != "" {
		main()
		os.Exit(0)
	}
	if entered != "" || stuck {
		if entered != "" {
			application.RegisterModule("test_ready_gate", func() application.Module { return &readyGateModule{entered: entered} })
		}
		if stuck {
			application.RegisterModule("test_stuck_close", func() application.Module { return stuckCloseModule{} })
		}
		main()
		os.Exit(0)
	}
	os.Exit(m.Run())
}

// stuckCloseMark is what stuckCloseModule writes to stderr once its Close
// is reached: from then on the stop hangs in it.
const stuckCloseMark = "test_stuck_close: closing"

// stuckCloseModule's Close blocks for good.
type stuckCloseModule struct{}

func (stuckCloseModule) Name() string                     { return "test_stuck_close" }
func (stuckCloseModule) Init(*application.Services) error { return nil }
func (stuckCloseModule) Recover(context.Context) error    { return nil }
func (stuckCloseModule) Close(context.Context) error {
	fmt.Fprintln(os.Stderr, stuckCloseMark)
	<-make(chan struct{})
	return nil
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
	// A daemon that exited while a process it started holds its output
	// does not keep Wait (waitExit) waiting.
	d.WaitDelay = 10 * time.Second
	return d
}

// outputPipe names the pipe on the running daemon's standard error
// ("pipe:[inode]", Linux), to find who else holds it (waitExit).
func outputPipe(d *exec.Cmd) string {
	link, _ := os.Readlink(fmt.Sprintf("/proc/%d/fd/2", d.Process.Pid))
	return link
}

// waitExit waits up to limit for the daemon to exit and returns Wait's
// error. A daemon still running then is asked for its goroutines'
// stacks (SIGQUIT, into its log) and killed, and the test fails with
// its log; so does a daemon that exited while another process still
// holds its output (pipe, from outputPipe), which is named.
func waitExit(t *testing.T, d *exec.Cmd, log func() string, pipe string, limit time.Duration) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- d.Wait() }()
	select {
	case err := <-done:
		if errors.Is(err, exec.ErrWaitDelay) {
			t.Fatalf("the daemon exited but its output is still held open by %v\n%s", pipeHolders(pipe), log())
		}
		return err
	case <-time.After(limit):
	}
	_ = d.Process.Signal(syscall.SIGQUIT)
	time.Sleep(2 * time.Second)
	_ = d.Process.Kill()
	<-done // the log is complete once Wait returns
	t.Fatalf("the daemon did not exit within %s; its goroutines (SIGQUIT) and log:\n%s", limit, log())
	return nil
}

// pipeHolders lists the processes holding pipe open (Linux).
func pipeHolders(pipe string) []string {
	if pipe == "" {
		return nil
	}
	var out []string
	fds, _ := filepath.Glob("/proc/[0-9]*/fd/*")
	for _, fd := range fds {
		if link, err := os.Readlink(fd); err == nil && link == pipe {
			proc := filepath.Dir(filepath.Dir(fd))
			cmdline, _ := os.ReadFile(filepath.Join(proc, "cmdline"))
			out = append(out, filepath.Base(proc)+": "+strings.ReplaceAll(strings.TrimRight(string(cmdline), "\x00"), "\x00", " "))
		}
	}
	return out
}

// waitFor polls cond until it holds (60 s).
func waitFor(t *testing.T, d *exec.Cmd, log func() string, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			_ = d.Process.Kill()
			t.Fatalf("%s: timed out\n%s", what, log())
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
	waitFor(t, d, log1.String, "first daemon ready", func() bool { return exists(config.PIDPath(sock)) })
	pipe := outputPipe(d)
	_ = d.Process.Signal(syscall.SIGTERM)
	if err := waitExit(t, d, log1.String, pipe, 60*time.Second); err != nil {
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
	if err := d.Start(); err != nil {
		t.Fatal(err)
	}
	err = waitExit(t, d, stderr.String, "", 60*time.Second)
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
	waitFor(t, d, log.String, "Ready phase held", func() bool { return exists(entered) && runtimedir.Live(e.sock) })
	pipe := outputPipe(d)
	_ = d.Process.Signal(syscall.SIGTERM)
	if err := waitExit(t, d, log.String, pipe, 60*time.Second); err != nil {
		t.Fatalf("exit: %v\n%s", err, log.String())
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
