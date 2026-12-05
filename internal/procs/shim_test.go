package procs

import (
	"context"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/execution"
)

// The test binary doubles as the shim (cmd/sxh-daemon does the same
// with the daemon binary). SXH_TEST_PROCS_SHIM=1 runs every manager of
// the package's tests under the shim.
func TestMain(m *testing.M) {
	if IsShim(os.Args) {
		os.Exit(RunShim(os.Args[2:]))
	}
	os.Exit(m.Run())
}

func shimOn(c *Config) {
	exe, err := os.Executable()
	if err != nil {
		panic(err)
	}
	c.ShimBinary = exe
}

// defaultTestConfig, when set, applies to every test manager.
var defaultTestConfig func(*Config)

func init() {
	if os.Getenv("SXH_TEST_PROCS_SHIM") == "1" {
		defaultTestConfig = shimOn
	}
}

// simulateCrash makes m behave as a daemon killed with SIGKILL: its
// pipes to the shims close and it records nothing more.
func (m *Manager) simulateCrash() {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closing {
		return
	}
	m.closing = true
	close(m.quit)
	close(m.leave)
	for _, p := range m.live {
		p.mu.Lock()
		p.left = true
		for _, f := range []*os.File{p.frames, p.ctl} {
			if f != nil {
				_ = f.Close()
			}
		}
		p.mu.Unlock()
	}
}

func (h *harness) waitRecStatus(id string, want Status) *Process {
	h.t.Helper()
	var rec *Process
	eventually(h.t, "process "+id+" "+string(want), func() bool {
		r, err := h.store.GetProcess(context.Background(), id)
		rec = r
		return err == nil && r.Status == want
	})
	return rec
}

func (h *harness) outputText(id string) string {
	h.mu.Lock()
	defer h.mu.Unlock()
	var b strings.Builder
	for _, o := range h.output {
		if o["process_id"] == id {
			b.WriteString(o["chunk"].(string))
		}
	}
	return b.String()
}

// A background command keeps running when the daemon dies; the next
// daemon adopts it, streams its new output and records its end with the
// completion notice (ARCH-19).
func TestShimBackgroundSurvivesCrash(t *testing.T) {
	h := newHarness(t, shimOn)
	ws := t.TempDir()
	rec, err := h.m.Start(context.Background(), StartSpec{
		SessionID: "ses_1", Command: "echo one; sleep 1; echo two; echo err >&2; exit 3", Cwd: ws,
		StartedBy: StartedByAgent, NotifyOnExit: true, Name: "build",
	})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "first output", func() bool { return strings.Contains(h.outputText(rec.ID), "one") })
	h.m.simulateCrash()
	if !execution.GroupAlive(rec.PGID) {
		t.Fatal("the command ended with the daemon")
	}

	m2 := h.newManager(shimOn)
	t.Cleanup(func() { _ = m2.Close(context.Background()) })
	if err := m2.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := m2.StartAdopted(); n != 1 {
		t.Fatalf("adopted %d processes", n)
	}
	got := h.waitRecStatus(rec.ID, StatusExited)
	if got.ExitCode == nil || *got.ExitCode != 3 || got.OutputBytes != int64(len("one\ntwo\nerr\n")) {
		t.Fatalf("adopted end = %+v", got)
	}
	if out := h.outputText(rec.ID); !strings.Contains(out, "two") {
		t.Fatalf("live output after adoption = %q", out)
	}
	chunk, eof, err := m2.Logs(context.Background(), rec.ID, LogsRequest{})
	if err != nil || !eof || !strings.HasPrefix(string(chunk.Chunk), "one\n") || len(chunk.Chunk) != len("one\ntwo\nerr\n") ||
		!strings.Contains(string(chunk.Chunk), "two\n") || !strings.Contains(string(chunk.Chunk), "err\n") {
		t.Fatalf("logs = %q eof=%v err=%v", chunk.Chunk, eof, err)
	}
	eventually(t, "completion notice", func() bool {
		for _, d := range h.delivered() {
			if d.meta[MetaKind] == KindProcessExit && strings.Contains(d.input, "exited with code 3") && strings.Contains(d.input, "two") {
				return true
			}
		}
		return false
	})
	if _, err := os.Stat(shimStatusPath(rec.LogPath)); !os.IsNotExist(err) {
		t.Fatalf("status file left behind: %v", err)
	}
}

// A command that ends while no daemon runs is recorded by the next one,
// and stop works on an adopted command.
func TestShimAdoptEndedAndStopAdopted(t *testing.T) {
	h := newHarness(t, shimOn)
	ws := t.TempDir()
	quick, err := h.m.Start(context.Background(), StartSpec{SessionID: "ses_1", Command: "sleep 0.3; echo done", Cwd: ws, NotifyOnExit: true})
	if err != nil {
		t.Fatal(err)
	}
	long, err := h.m.Start(context.Background(), StartSpec{SessionID: "ses_1", Command: "sleep 60", Cwd: ws})
	if err != nil {
		t.Fatal(err)
	}
	h.m.simulateCrash()
	eventually(t, "status file", func() bool { _, ok := readShimStatus(quick.LogPath); return ok })

	m2 := h.newManager(shimOn)
	t.Cleanup(func() { _ = m2.Close(context.Background()) })
	if err := m2.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	m2.StartAdopted()
	if got := h.waitRecStatus(quick.ID, StatusExited); *got.ExitCode != 0 {
		t.Fatalf("quick = %+v", got)
	}
	cur, err := m2.Get(context.Background(), long.ID)
	if err != nil || cur.Status != StatusRunning {
		t.Fatalf("long after adoption: %v %+v", err, cur)
	}
	stopped, err := m2.StopByUser(context.Background(), long.ID, "")
	if err != nil || stopped.Status != StatusKilled {
		t.Fatalf("stop adopted: %v %+v", err, stopped)
	}
	eventually(t, "group gone", func() bool { return !execution.GroupAlive(long.PGID) })
}

// A foreground run (a tool call in progress) ends with the daemon, as it
// did when the daemon held its pipes; a promoted one survives.
func TestShimForegroundEndsWithDaemonPromotedSurvives(t *testing.T) {
	h := newHarness(t, shimOn)
	ws := t.TempDir()
	type res struct {
		r   ForegroundResult
		err error
	}
	fg := make(chan res, 2)
	go func() {
		r, err := h.m.RunForeground(context.Background(), ForegroundSpec{SessionID: "ses_1", CallID: "c1", Command: "echo go; sleep 60", Cwd: ws, Timeout: time.Minute})
		fg <- res{r, err}
	}()
	go func() {
		r, err := h.m.RunForeground(context.Background(), ForegroundSpec{SessionID: "ses_1", CallID: "c2", Command: "echo bg; sleep 1; echo later", Cwd: ws, Timeout: time.Minute})
		fg <- res{r, err}
	}()
	eventually(t, "both running", func() bool { return len(h.m.ForegroundCalls("ses_1")) == 2 })
	promoted, err := h.m.Background(context.Background(), "ses_1", "c2")
	if err != nil {
		t.Fatal(err)
	}
	var unpromotedPGID int
	h.m.mu.Lock()
	for _, p := range h.m.fg {
		if p.rec.CallID == "c1" {
			unpromotedPGID = p.rec.PGID
		}
	}
	h.m.mu.Unlock()
	h.m.simulateCrash()
	eventually(t, "the unpromoted run ended with the daemon", func() bool { return !execution.GroupAlive(unpromotedPGID) })

	m2 := h.newManager(shimOn)
	t.Cleanup(func() { _ = m2.Close(context.Background()) })
	if err := m2.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := m2.StartAdopted(); n != 1 {
		t.Fatalf("adopted %d", n)
	}
	h.waitRecStatus(promoted.ID, StatusExited)
	chunk, _, _ := m2.Logs(context.Background(), promoted.ID, LogsRequest{})
	if string(chunk.Chunk) != "bg\nlater\n" {
		t.Fatalf("promoted log = %q", chunk.Chunk)
	}
}

// A planned restart (Handoff) leaves background commands running for the
// next daemon, which goes on delivering output from where the previous
// one stopped; foreground runs and monitors end as at a stop.
func TestShimHandoff(t *testing.T) {
	h := newHarness(t, shimOn)
	ws := t.TempDir()
	rec, err := h.m.Start(context.Background(), StartSpec{SessionID: "ses_1", Command: "echo a; sleep 0.8; echo b", Cwd: ws, NotifyOnExit: true})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "first output", func() bool { return h.outputText(rec.ID) == "a\n" })
	if err := h.m.Handoff(context.Background()); err != nil {
		t.Fatal(err)
	}
	if cur, _ := h.store.GetProcess(context.Background(), rec.ID); cur.Status != StatusRunning {
		t.Fatalf("handed-over record = %+v", cur)
	}
	if mk, ok := readShimMarker(rec.LogPath); !ok || mk.Forwarded != 2 {
		t.Fatalf("marker = %+v %v", mk, ok)
	}
	m2 := h.newManager(shimOn)
	t.Cleanup(func() { _ = m2.Close(context.Background()) })
	if err := m2.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	m2.StartAdopted()
	h.waitRecStatus(rec.ID, StatusExited)
	if out := h.outputText(rec.ID); out != "a\nb\n" {
		t.Fatalf("output across the handoff = %q (no gap, no repeat)", out)
	}
}

// A shim killed with its group (SIGKILL) leaves no status: the adopted
// process is recorded as ended by SIGKILL.
func TestShimKilledWithoutStatus(t *testing.T) {
	h := newHarness(t, shimOn)
	rec, err := h.m.Start(context.Background(), StartSpec{SessionID: "ses_1", Command: "sleep 60", Cwd: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	h.m.simulateCrash()
	m2 := h.newManager(shimOn)
	t.Cleanup(func() { _ = m2.Close(context.Background()) })
	if err := m2.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	m2.StartAdopted()
	_ = syscall.Kill(-rec.PGID, syscall.SIGKILL)
	got := h.waitRecStatus(rec.ID, StatusExited)
	if got.Signal != "KILL" {
		t.Fatalf("killed shim = %+v", got)
	}
}
