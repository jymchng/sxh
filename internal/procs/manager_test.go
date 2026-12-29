package procs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/execution"
)

// memStore is an in-memory Store recording the committed events.
type memStore struct {
	mu     sync.Mutex
	procs  map[string]Process
	mons   map[string]Monitor
	events []Event
	failOn string // event type whose commit fails
	held   map[string][]string
}

func (s *memStore) AddNotice(_ context.Context, sessionID, kind, text string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.held == nil {
		s.held = map[string][]string{}
	}
	s.held[sessionID] = append(s.held[sessionID], kind+": "+text)
	return nil
}

func (s *memStore) TakeNotices(_ context.Context, sessionID string) ([]string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := s.held[sessionID]
	delete(s.held, sessionID)
	return out, nil
}

func newMemStore() *memStore {
	return &memStore{procs: map[string]Process{}, mons: map[string]Monitor{}}
}

func (s *memStore) commit(evs []Event) error {
	for _, e := range evs {
		if e.Type == s.failOn {
			return errors.New("store: injected failure")
		}
	}
	s.events = append(s.events, evs...)
	return nil
}

func (s *memStore) InsertProcess(_ context.Context, p *Process, evs ...Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.commit(evs); err != nil {
		return err
	}
	s.procs[p.ID] = *p
	return nil
}

func (s *memStore) UpdateProcess(_ context.Context, p *Process, evs ...Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.procs[p.ID]; !ok {
		return ErrNotFound
	}
	if err := s.commit(evs); err != nil {
		return err
	}
	s.procs[p.ID] = *p
	return nil
}

func (s *memStore) GetProcess(_ context.Context, id string) (*Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.procs[id]
	if !ok {
		return nil, ErrNotFound
	}
	return &p, nil
}

func (s *memStore) ListProcesses(_ context.Context, sessionID string) ([]*Process, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*Process
	for _, p := range s.procs {
		if sessionID == "" || p.SessionID == sessionID {
			p := p
			out = append(out, &p)
		}
	}
	return out, nil
}

func (s *memStore) RunningProcesses(ctx context.Context) ([]*Process, error) {
	all, _ := s.ListProcesses(ctx, "")
	var out []*Process
	for _, p := range all {
		if p.Status == StatusRunning {
			out = append(out, p)
		}
	}
	return out, nil
}

func (s *memStore) InsertMonitor(_ context.Context, m *Monitor, evs ...Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.commit(evs); err != nil {
		return err
	}
	s.mons[m.ID] = *m
	return nil
}

func (s *memStore) UpdateMonitor(_ context.Context, m *Monitor, evs ...Event) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, ok := s.mons[m.ID]; !ok {
		return ErrNotFound
	}
	if err := s.commit(evs); err != nil {
		return err
	}
	s.mons[m.ID] = *m
	return nil
}

func (s *memStore) GetMonitor(_ context.Context, id string) (*Monitor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.mons[id]
	if !ok {
		return nil, ErrNotFound
	}
	return &m, nil
}

func (s *memStore) ListMonitors(_ context.Context, sessionID string) ([]*Monitor, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []*Monitor
	for _, m := range s.mons {
		if sessionID == "" || m.SessionID == sessionID {
			m := m
			out = append(out, &m)
		}
	}
	return out, nil
}

func (s *memStore) ActiveMonitors(ctx context.Context) ([]*Monitor, error) {
	all, _ := s.ListMonitors(ctx, "")
	var out []*Monitor
	for _, m := range all {
		if m.State == MonitorActive {
			out = append(out, m)
		}
	}
	return out, nil
}

func (s *memStore) eventsOf(typ string) []Event {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Event
	for _, e := range s.events {
		if e.Type == typ {
			out = append(out, e)
		}
	}
	return out
}

// harness bundles a manager with recorded deliveries.
type harness struct {
	t     *testing.T
	m     *Manager
	store *memStore
	dir   string

	mu       sync.Mutex
	inputs   []delivered
	output   []map[string]any
	queued   map[string]bool
	enqErr   error
	nextTurn int
	// deferred counts TurnQueued answers of true: monitor flushes that
	// held their batch back because the previous input was still queued.
	deferred int
	// onEnqueue looks at each input before it is queued.
	onEnqueue func(meta map[string]string)
}

type delivered struct {
	session, input, source string
	meta                   map[string]string
	turnID                 string
}

func newHarness(t *testing.T, mut func(*Config)) *harness {
	t.Helper()
	h := &harness{t: t, store: newMemStore(), dir: t.TempDir(), queued: map[string]bool{}}
	h.m = h.newManager(mut)
	t.Cleanup(func() { _ = h.m.Close(context.Background()) })
	return h
}

func (h *harness) newManager(mut func(*Config)) *Manager {
	cfg := Config{
		Dir: filepath.Join(h.dir, "procs"), StopGrace: 500 * time.Millisecond,
		MonitorWindow: 40 * time.Millisecond, WaitDelay: 300 * time.Millisecond,
	}
	if defaultTestConfig != nil {
		defaultTestConfig(&cfg)
	}
	if mut != nil {
		mut(&cfg)
	}
	m, err := NewManager(cfg, Deps{
		Store: h.store,
		Emit: func(sessionID, typ string, payload map[string]any) {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.output = append(h.output, payload)
		},
		Enqueue: func(_ context.Context, sessionID, input, source string, meta map[string]string) (string, error) {
			if h.onEnqueue != nil {
				h.onEnqueue(meta)
			}
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.enqErr != nil {
				return "", h.enqErr
			}
			h.nextTurn++
			id := fmt.Sprintf("trn_%d", h.nextTurn)
			h.inputs = append(h.inputs, delivered{sessionID, input, source, meta, id})
			return id, nil
		},
		TurnQueued: func(_ context.Context, turnID string) bool {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.queued[turnID] {
				h.deferred++
				return true
			}
			return false
		},
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return m
}

func (h *harness) delivered() []delivered {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]delivered(nil), h.inputs...)
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	// Generous: it returns as soon as cond holds, and a loaded machine
	// (dozens of parallel test processes) can stall a child for seconds.
	deadline := time.Now().Add(time.Minute)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func (h *harness) waitStatus(id string, want Status) *Process {
	h.t.Helper()
	var rec *Process
	eventually(h.t, fmt.Sprintf("process %s to be %s", id, want), func() bool {
		var err error
		rec, err = h.m.Get(context.Background(), id)
		return err == nil && rec.Status == want
	})
	return rec
}

func (h *harness) start(cmd string, mut func(*StartSpec)) *Process {
	h.t.Helper()
	spec := StartSpec{SessionID: "ses_1", Command: cmd, Cwd: h.dir, StartedBy: StartedByAgent}
	if mut != nil {
		mut(&spec)
	}
	rec, err := h.m.Start(context.Background(), spec)
	if err != nil {
		h.t.Fatalf("start %q: %v", cmd, err)
	}
	return rec
}

func TestProcessLifecycleAndLogs(t *testing.T) {
	h := newHarness(t, nil)
	t.Setenv("SXH_PROCS_TEST_ENV", "inherited")
	rec := h.start(`echo "env=$SXH_PROCS_TEST_ENV"; echo err >&2; sleep 0.2; for i in 1 2 3; do echo line$i; done; exit 3`, func(s *StartSpec) {
		s.Name = "build"
	})
	if rec.Status != StatusRunning || rec.PID <= 0 || rec.PGID != rec.PID || rec.StartedBy != StartedByAgent {
		t.Fatalf("unexpected started record: %+v", rec)
	}
	done := h.waitStatus(rec.ID, StatusExited)
	if done.ExitCode == nil || *done.ExitCode != 3 || done.EndedAt == nil || done.Signal != "" {
		t.Fatalf("unexpected exit record: %+v", done)
	}
	ctx := context.Background()
	chunk, eof, err := h.m.Logs(ctx, rec.ID, LogsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	text := string(chunk.Chunk)
	for _, want := range []string{"env=inherited\n", "err\n", "line1\nline2\nline3\n"} {
		if !strings.Contains(text, want) {
			t.Fatalf("log misses %q: %q", want, text)
		}
	}
	if !eof || chunk.Offset != 0 || chunk.NextOffset != int64(len(text)) || done.OutputBytes != chunk.End {
		t.Fatalf("unexpected chunk metadata: %+v eof=%v rec=%+v", chunk, eof, done)
	}

	// Paging: two reads cover the log exactly.
	first, eof1, _ := h.m.Logs(ctx, rec.ID, LogsRequest{MaxBytes: 10})
	rest, eof2, _ := h.m.Logs(ctx, rec.ID, LogsRequest{Offset: first.NextOffset})
	if eof1 || !eof2 || string(first.Chunk)+string(rest.Chunk) != text {
		t.Fatalf("paging mismatch: %q + %q (eof %v %v)", first.Chunk, rest.Chunk, eof1, eof2)
	}
	tail, _, _ := h.m.Logs(ctx, rec.ID, LogsRequest{TailLines: 2})
	if string(tail.Chunk) != "line2\nline3\n" || tail.NextOffset != chunk.End {
		t.Fatalf("tail: %q %+v", tail.Chunk, tail)
	}

	started, exited := h.store.eventsOf(EventProcessStarted), h.store.eventsOf(EventProcessExited)
	if len(started) != 1 || len(exited) != 1 {
		t.Fatalf("events: %d started, %d exited", len(started), len(exited))
	}
	if exited[0].Payload["exit_code"] != 3 || exited[0].Payload["reason"] != "exited" || started[0].Payload["name"] != "build" {
		t.Fatalf("payloads: %v %v", started[0].Payload, exited[0].Payload)
	}

	// Live output events carry contiguous offsets per arrival order.
	h.mu.Lock()
	defer h.mu.Unlock()
	var total int64
	for _, o := range h.output {
		if o["process_id"] != rec.ID || o["offset"].(int64) != total {
			t.Fatalf("output event out of order: %v (want offset %d)", o, total)
		}
		total += int64(len(o["chunk"].(string)))
	}
	if total != chunk.End {
		t.Fatalf("live output covered %d of %d bytes", total, chunk.End)
	}
}

func TestStartValidation(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.MaxPerSession = 1 })
	ctx := context.Background()
	for name, spec := range map[string]StartSpec{
		"no session": {Command: "true", Cwd: h.dir},
		"no command": {SessionID: "s", Command: "  ", Cwd: h.dir},
		"rel cwd":    {SessionID: "s", Command: "true", Cwd: "relative"},
		"bad cwd":    {SessionID: "s", Command: "true", Cwd: filepath.Join(h.dir, "missing")},
		"bad origin": {SessionID: "s", Command: "true", Cwd: h.dir, StartedBy: "nobody"},
	} {
		if _, err := h.m.Start(ctx, spec); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
	rec := h.start("sleep 30", nil)
	if _, err := h.m.Start(ctx, StartSpec{SessionID: "ses_1", Command: "true", Cwd: h.dir}); !errors.Is(err, ErrLimit) {
		t.Fatalf("want ErrLimit, got %v", err)
	}
	// Another session has its own budget.
	other, err := h.m.Start(ctx, StartSpec{SessionID: "ses_2", Command: "true", Cwd: h.dir})
	if err != nil {
		t.Fatal(err)
	}
	h.waitStatus(other.ID, StatusExited)
	if _, err := h.m.Stop(ctx, rec.ID, "bogus", ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("want ErrInvalid for a bad signal, got %v", err)
	}
	if _, err := h.m.Get(ctx, "prc_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestStopKillsProcessGroup(t *testing.T) {
	h := newHarness(t, nil)
	// The shell starts a grandchild that ignores SIGTERM: stop must reach
	// the whole group and escalate to SIGKILL after the grace period.
	pidFile := filepath.Join(h.dir, "child.pid")
	rec := h.start(fmt.Sprintf(`sh -c 'trap "" TERM; echo $$ > %s; while :; do sleep 0.05; done' & wait`, pidFile), nil)
	var child int
	eventually(t, "the grandchild pid", func() bool {
		raw, err := os.ReadFile(pidFile)
		if err != nil {
			return false
		}
		_, err = fmt.Sscanf(strings.TrimSpace(string(raw)), "%d", &child)
		return err == nil && child > 0
	})
	start := time.Now()
	stopped, err := h.m.Stop(context.Background(), rec.ID, "", "")
	if err != nil {
		t.Fatal(err)
	}
	if stopped.Status != StatusKilled || stopped.Detail != "stop requested" || stopped.ExitCode == nil {
		t.Fatalf("unexpected stopped record: %+v", stopped)
	}
	if time.Since(start) < 400*time.Millisecond {
		// The leader dies on SIGTERM at once, but the record is final
		// only after the pipes close, i.e. after the group was killed.
		t.Logf("stop returned after %s", time.Since(start))
	}
	eventually(t, "the grandchild to be killed", func() bool {
		return syscall.Kill(child, 0) != nil && !execution.GroupAlive(rec.PGID)
	})
	ev := h.store.eventsOf(EventProcessExited)
	if len(ev) != 1 || ev[0].Payload["reason"] != "killed" {
		t.Fatalf("exit event: %v", ev)
	}
	// Stopping again is a no-op that returns the final record.
	again, err := h.m.Stop(context.Background(), rec.ID, "", "")
	if err != nil || again.Status != StatusKilled {
		t.Fatalf("second stop: %+v %v", again, err)
	}
	// A stopped process does not wake the agent.
	if d := h.delivered(); len(d) != 0 {
		t.Fatalf("unexpected deliveries: %+v", d)
	}
}

func TestExitTrigger(t *testing.T) {
	h := newHarness(t, nil)
	rec := h.start("echo building; echo done; exit 2", func(s *StartSpec) { s.NotifyOnExit = true; s.Name = "ci" })
	quiet := h.start("echo silent", nil)
	h.waitStatus(rec.ID, StatusExited)
	h.waitStatus(quiet.ID, StatusExited)
	eventually(t, "the exit notice", func() bool { return len(h.delivered()) == 1 })
	time.Sleep(50 * time.Millisecond)
	d := h.delivered()
	if len(d) != 1 {
		t.Fatalf("want exactly one notice (notify_on_exit=false stays silent), got %d", len(d))
	}
	n := d[0]
	if n.session != "ses_1" || n.source != SourceSystem || n.meta[MetaKind] != KindProcessExit || n.meta[MetaProcessID] != rec.ID {
		t.Fatalf("unexpected notice routing: %+v", n)
	}
	// Claude Code's <task-notification>: no tool use (no call id), the
	// log as the output file, no output quoted.
	want := "<task-notification>\n<task-id>" + rec.ID + "</task-id>\n<output-file>" + rec.LogPath + "</output-file>\n" +
		"<status>failed</status>\n<summary>Background command \"ci\" failed with exit code 2</summary>\n</task-notification>"
	if n.input != want {
		t.Fatalf("notice:\n%s\nwant:\n%s", n.input, want)
	}
}

func TestLogRingKeepsOffsets(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.LogCapBytes = 4096 })
	// 400 lines of 50 bytes = 20000 bytes through a 4 KiB ring.
	rec := h.start(`i=0; while [ $i -lt 400 ]; do printf 'line-%04d-%s\n' $i 0123456789012345678901234567890123456789; i=$((i+1)); done`, nil)
	done := h.waitStatus(rec.ID, StatusExited)
	if done.OutputBytes != 400*51 {
		t.Fatalf("output bytes = %d, want %d", done.OutputBytes, 400*51)
	}
	st, err := os.Stat(done.LogPath)
	if err != nil || st.Size() > 4096 {
		t.Fatalf("log on disk: %v size=%d (cap 4096)", err, st.Size())
	}
	chunk, eof, err := h.m.Logs(context.Background(), rec.ID, LogsRequest{})
	if err != nil {
		t.Fatal(err)
	}
	if !chunk.Truncated || chunk.Offset == 0 || chunk.End != done.OutputBytes || !eof {
		t.Fatalf("ring read: %+v eof=%v", chunk, eof)
	}
	// Offsets are logical: the line at offset N*51 is line N.
	if chunk.Offset%51 != 0 {
		t.Fatalf("ring did not cut on a line boundary: offset %d", chunk.Offset)
	}
	wantFirst := fmt.Sprintf("line-%04d-", chunk.Offset/51)
	if !strings.HasPrefix(string(chunk.Chunk), wantFirst) || !strings.HasSuffix(string(chunk.Chunk), "line-0399-0123456789012345678901234567890123456789\n") {
		t.Fatalf("ring content does not match its offsets: starts %q", string(chunk.Chunk[:20]))
	}
}

func TestRecoverMarksLostAndKillsOrphans(t *testing.T) {
	if defaultTestConfig != nil {
		t.Skip("processes without a shim; with one they are adopted (shim_test.go)")
	}
	h := newHarness(t, func(c *Config) { c.LeaveOnShutdown = true })
	rec := h.start("echo started; sleep 60", func(s *StartSpec) { s.NotifyOnExit = true; s.Name = "server" })
	mon, err := h.m.StartMonitor(context.Background(), MonitorSpec{SessionID: "ses_1", ProcessID: rec.ID, Description: "watch server"})
	if err != nil {
		t.Fatal(err)
	}
	eventually(t, "first output", func() bool {
		c, _, _ := h.m.Logs(context.Background(), rec.ID, LogsRequest{})
		return strings.Contains(string(c.Chunk), "started")
	})
	// Simulate a daemon stop that leaves the process group running.
	if err := h.m.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !execution.GroupAlive(rec.PGID) {
		t.Fatal("LeaveOnShutdown must not kill the process group")
	}
	if got, _ := h.store.GetProcess(context.Background(), rec.ID); got.Status != StatusRunning {
		t.Fatalf("row after shutdown: %+v", got)
	}

	// A new daemon instance over the same store.
	h.m = h.newManager(nil)
	if err := h.m.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, err := h.m.Get(context.Background(), rec.ID)
	if err != nil || got.Status != StatusLost || got.EndedAt == nil || !strings.Contains(got.Detail, "killed") {
		t.Fatalf("recovered record: %+v %v", got, err)
	}
	if execution.GroupAlive(rec.PGID) {
		t.Fatal("the orphaned process group must be killed on recovery")
	}
	// The log outlives the process and the restart.
	chunk, eof, err := h.m.Logs(context.Background(), rec.ID, LogsRequest{})
	if err != nil || !eof || !strings.Contains(string(chunk.Chunk), "started") {
		t.Fatalf("log after recovery: %q eof=%v err=%v", chunk.Chunk, eof, err)
	}
	gotMon, _ := h.m.GetMonitor(context.Background(), mon.ID)
	if gotMon.State != MonitorFailed || gotMon.EndReason != ReasonLost {
		t.Fatalf("recovered monitor: %+v", gotMon)
	}
	ev := h.store.eventsOf(EventProcessExited)
	if len(ev) != 1 || ev[0].Payload["reason"] != "lost" {
		t.Fatalf("exit events: %v", ev)
	}
	// A restart never starts a model turn: the notice is held durably
	// for the next user-initiated turn.
	for _, d := range h.delivered() {
		if d.meta[MetaKind] != KindMonitorEvent {
			t.Fatalf("recovery started a turn: %+v", d)
		}
	}
	before := len(h.delivered())
	// Recovery is idempotent.
	if err := h.m.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(h.store.eventsOf(EventProcessExited)) != 1 || len(h.delivered()) != before {
		t.Fatal("second recovery must change nothing")
	}
	held, err := h.m.TakeNotices(context.Background(), "ses_1")
	if err != nil || len(held) != 1 || !strings.HasPrefix(held[0], NoticeLost+": ") || !strings.Contains(held[0], rec.ID) || !strings.Contains(held[0], mon.ID) {
		t.Fatalf("held notice: %v %v", held, err)
	}
	if again, _ := h.m.TakeNotices(context.Background(), "ses_1"); len(again) != 0 {
		t.Fatalf("a notice is handed out once: %v", again)
	}
}

func TestRecoverDoesNotKillForeignProcess(t *testing.T) {
	h := newHarness(t, nil)
	// A row whose pid now belongs to somebody else (this test process):
	// the recorded start time does not match, so it must not be signalled.
	rec := Process{
		ID: "prc_foreign", SessionID: "ses_1", Command: "x", Cwd: h.dir, StartedBy: StartedByUser,
		PID: os.Getpid(), PGID: syscall.Getpgrp(), StartTicks: 1, Status: StatusRunning, StartedAt: time.Now(),
	}
	if err := h.store.InsertProcess(context.Background(), &rec); err != nil {
		t.Fatal(err)
	}
	if h.m.isOurOrphan(&rec) {
		t.Fatal("a pid with a different start time must not be treated as ours")
	}
	unverifiable := rec
	unverifiable.StartTicks = 0
	if h.m.isOurOrphan(&unverifiable) {
		t.Fatal("an unverifiable pid must not be treated as ours")
	}
	if err := h.m.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, _ := h.m.Get(context.Background(), rec.ID)
	if got.Status != StatusLost || strings.Contains(got.Detail, "killed") {
		t.Fatalf("record: %+v", got)
	}
}

func TestCloseStopsProcesses(t *testing.T) {
	h := newHarness(t, nil)
	rec := h.start("sleep 60", func(s *StartSpec) { s.NotifyOnExit = true; s.Name = "server" })
	quiet := h.start("sleep 60", nil)
	mon := h.monitor(MonitorSpec{Command: "sleep 60", Description: "watch"})
	if err := h.m.Close(context.Background()); err != nil {
		t.Fatal(err)
	}
	if execution.GroupAlive(rec.PGID) || execution.GroupAlive(quiet.PGID) {
		t.Fatal("the default shutdown policy stops process groups")
	}
	if _, err := h.m.Start(context.Background(), StartSpec{SessionID: "ses_1", Command: "true", Cwd: h.dir}); !errors.Is(err, ErrClosed) {
		t.Fatalf("want ErrClosed after Close, got %v", err)
	}
	// A graceful shutdown records the end with its reason.
	for _, id := range []string{rec.ID, quiet.ID, mon.ProcessID} {
		got, _ := h.store.GetProcess(context.Background(), id)
		if got.Status != StatusKilled || got.Detail != ReasonDaemonShutdown || got.EndedAt == nil {
			t.Fatalf("row after shutdown: %+v", got)
		}
	}
	gotMon, _ := h.store.GetMonitor(context.Background(), mon.ID)
	if gotMon.State != MonitorFailed || gotMon.EndReason != ReasonDaemonShutdown {
		t.Fatalf("monitor after shutdown: %+v", gotMon)
	}
	for _, ev := range h.store.eventsOf(EventProcessExited) {
		if ev.Payload["reason"] != "killed" || ev.Payload["detail"] != ReasonDaemonShutdown {
			t.Fatalf("exit event: %v", ev.Payload)
		}
	}
	// No turn is started; notices wait for the next user turn. The
	// process nobody asked to be notified about holds none.
	if d := h.delivered(); len(d) != 0 {
		t.Fatalf("shutdown started a turn: %+v", d)
	}
	held, _ := h.store.TakeNotices(context.Background(), "ses_1")
	if len(held) != 2 {
		t.Fatalf("held notices: %v", held)
	}
	joined := strings.Join(held, "\n")
	if !strings.Contains(joined, rec.ID) || !strings.Contains(joined, mon.ID) || strings.Contains(joined, quiet.ID) {
		t.Fatalf("held notices: %v", held)
	}
	// Nothing is left for recovery to report.
	h.m = h.newManager(nil)
	if err := h.m.Recover(context.Background()); err != nil {
		t.Fatal(err)
	}
	if held, _ := h.store.TakeNotices(context.Background(), "ses_1"); len(held) != 0 {
		t.Fatalf("recovery after a graceful shutdown held: %v", held)
	}
}

func TestForegroundRunCompletes(t *testing.T) {
	h := newHarness(t, nil)
	var live strings.Builder
	var mu sync.Mutex
	res, err := h.m.RunForeground(context.Background(), ForegroundSpec{
		SessionID: "ses_1", CallID: "call_1", Command: "echo out; echo err >&2; exit 4", Cwd: h.dir,
		OnOutput: func(stream string, p []byte) {
			mu.Lock()
			defer mu.Unlock()
			live.WriteString(stream + ":" + string(p))
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 4 || string(res.Stdout) != "out\n" || string(res.Stderr) != "err\n" || res.Backgrounded != nil || res.TimedOut {
		t.Fatalf("result: %+v", res)
	}
	mu.Lock()
	if !strings.Contains(live.String(), "stdout:out\n") || !strings.Contains(live.String(), "stderr:err\n") {
		t.Fatalf("live output: %q", live.String())
	}
	mu.Unlock()
	// A completed foreground run leaves no record, no events and no log.
	if n := len(h.store.eventsOf(EventProcessStarted)); n != 0 {
		t.Fatalf("%d process.started events for a foreground run", n)
	}
	entries, _ := os.ReadDir(filepath.Join(h.dir, "procs"))
	if len(entries) != 0 {
		t.Fatalf("leftover log files: %v", entries)
	}
	if calls := h.m.ForegroundCalls("ses_1"); len(calls) != 0 {
		t.Fatalf("foreground registry not cleaned: %v", calls)
	}
}

func TestForegroundTimeoutAndCancel(t *testing.T) {
	h := newHarness(t, nil)
	res, err := h.m.RunForeground(context.Background(), ForegroundSpec{
		SessionID: "ses_1", CallID: "call_t", Command: "echo before; sleep 30", Cwd: h.dir, Timeout: 200 * time.Millisecond,
	})
	if err != nil || !res.TimedOut || string(res.Stdout) != "before\n" {
		t.Fatalf("timeout result: %+v %v", res, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		time.Sleep(100 * time.Millisecond)
		cancel()
	}()
	start := time.Now()
	_, err = h.m.RunForeground(ctx, ForegroundSpec{SessionID: "ses_1", CallID: "call_c", Command: "sleep 30", Cwd: h.dir})
	if !errors.Is(err, context.Canceled) || time.Since(start) > 5*time.Second {
		t.Fatalf("cancel: err=%v after %s", err, time.Since(start))
	}
	if _, err := h.m.Background(context.Background(), "ses_1", "call_c"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a finished call cannot be promoted: %v", err)
	}
}

func TestPromoteForegroundToBackground(t *testing.T) {
	h := newHarness(t, nil)
	gate := filepath.Join(h.dir, "gate")
	type out struct {
		res ForegroundResult
		err error
	}
	ch := make(chan out, 1)
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		res, err := h.m.RunForeground(ctx, ForegroundSpec{
			SessionID: "ses_1", TurnID: "trn_x", CallID: "call_1", Cwd: h.dir,
			Command: fmt.Sprintf(`echo first; while [ ! -e %s ]; do sleep 0.02; done; echo second; exit 5`, gate),
		})
		ch <- out{res, err}
	}()
	eventually(t, "the foreground run to be registered with output", func() bool {
		return len(h.m.ForegroundCalls("ses_1")) == 1
	})
	if _, err := h.m.Background(context.Background(), "ses_other", "call_1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another session must not promote the call: %v", err)
	}
	time.Sleep(100 * time.Millisecond) // let "first" arrive
	rec, err := h.m.Background(context.Background(), "ses_1", "call_1")
	if err != nil {
		t.Fatal(err)
	}
	if !rec.Promoted || rec.Status != StatusRunning || rec.CallID != "call_1" || rec.TurnID != "trn_x" || !rec.NotifyOnExit {
		t.Fatalf("promoted record: %+v", rec)
	}
	var got out
	select {
	case got = <-ch:
	case <-time.After(5 * time.Second):
		t.Fatal("the tool call did not return after promotion")
	}
	if got.err != nil || got.res.Backgrounded == nil || got.res.Backgrounded.ID != rec.ID || string(got.res.Stdout) != "first\n" {
		t.Fatalf("foreground result after promotion: %+v %v", got.res, got.err)
	}
	// The tool call's context ending must not touch the promoted process.
	cancel()
	time.Sleep(50 * time.Millisecond)
	if cur, _ := h.m.Get(context.Background(), rec.ID); cur.Status != StatusRunning {
		t.Fatalf("promoted process died with the tool call: %+v", cur)
	}
	// Promotion is idempotent while the call is still registered or not.
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	done := h.waitStatus(rec.ID, StatusExited)
	if *done.ExitCode != 5 {
		t.Fatalf("exit code: %+v", done)
	}
	// The log holds the output from the very beginning of the command.
	chunk, _, _ := h.m.Logs(context.Background(), rec.ID, LogsRequest{})
	if string(chunk.Chunk) != "first\nsecond\n" {
		t.Fatalf("log: %q", chunk.Chunk)
	}
	started := h.store.eventsOf(EventProcessStarted)
	if len(started) != 1 || started[0].Payload["promoted"] != true || started[0].Payload["via"] != "tool.background" {
		t.Fatalf("started event: %v", started)
	}
	// The agent learns about the exit of what it started.
	eventually(t, "the exit notice", func() bool { return len(h.delivered()) == 1 })
	if d := h.delivered()[0]; !strings.Contains(d.input, "<tool-use-id>call_1</tool-use-id>") || !strings.Contains(d.input, "failed with exit code 5</summary>") {
		t.Fatalf("notice: %s", d.input)
	}
}

// A command moved to the background (Ctrl+B) that ends before its call
// returns: the call returns the whole result and no exit notice follows,
// so the model hears of the end once (Claude Code 2.1.336 returns the
// Bash result and marks the task notified). The promotion stays recorded.
func TestPromotedRunThatEndsBeforeTheCallReturnsIsReportedOnce(t *testing.T) {
	h := newHarness(t, nil)
	gate := filepath.Join(h.dir, "gate")
	// The command ends between the promotion and the call's report.
	h.m.promotedHook = func(done <-chan struct{}) {
		_ = os.WriteFile(gate, nil, 0o600)
		<-done
	}
	type out struct {
		res ForegroundResult
		err error
	}
	ch := make(chan out, 1)
	go func() {
		res, err := h.m.RunForeground(context.Background(), ForegroundSpec{
			SessionID: "ses_1", TurnID: "trn_x", CallID: "call_1", Cwd: h.dir,
			Command: fmt.Sprintf(`echo first; while [ ! -e %s ]; do sleep 0.02; done; echo second; exit 5`, gate),
		})
		ch <- out{res, err}
	}()
	eventually(t, "the foreground run", func() bool { return len(h.m.ForegroundCalls("ses_1")) == 1 })
	time.Sleep(100 * time.Millisecond) // let "first" arrive
	rec, err := h.m.Background(context.Background(), "ses_1", "call_1")
	if err != nil {
		t.Fatal(err)
	}
	var got out
	select {
	case got = <-ch:
	case <-time.After(10 * time.Second):
		t.Fatal("the tool call did not return")
	}
	if got.err != nil || got.res.Backgrounded != nil || got.res.ExitCode != 5 || string(got.res.Stdout) != "first\nsecond\n" {
		t.Fatalf("the call must return the whole result: %+v %v", got.res, got.err)
	}
	if done := h.waitStatus(rec.ID, StatusExited); !done.Promoted || *done.ExitCode != 5 {
		t.Fatalf("record: %+v", done)
	}
	time.Sleep(200 * time.Millisecond)
	if d := h.delivered(); len(d) != 0 {
		t.Fatalf("an exit notice followed the result: %+v", d)
	}
}

// The other order: the call returned "moved to the background", so the
// exit notice reports the end, once.
func TestPromotedRunReportedByOneExitNotice(t *testing.T) {
	h := newHarness(t, nil)
	gate := filepath.Join(h.dir, "gate")
	reported := make(chan struct{})
	ch := make(chan ForegroundResult, 1)
	go func() {
		res, _ := h.m.RunForeground(context.Background(), ForegroundSpec{
			SessionID: "ses_1", CallID: "call_1", Cwd: h.dir,
			Command: fmt.Sprintf(`while [ ! -e %s ]; do sleep 0.02; done; echo late`, gate),
		})
		ch <- res
		close(reported)
	}()
	eventually(t, "the foreground run", func() bool { return len(h.m.ForegroundCalls("ses_1")) == 1 })
	rec, err := h.m.Background(context.Background(), "ses_1", "call_1")
	if err != nil {
		t.Fatal(err)
	}
	<-reported
	if res := <-ch; res.Backgrounded == nil || res.Backgrounded.ID != rec.ID {
		t.Fatalf("result: %+v", res)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(rec.ID, StatusExited)
	eventually(t, "the exit notice", func() bool { return len(h.delivered()) == 1 })
	time.Sleep(200 * time.Millisecond)
	if d := h.delivered(); len(d) != 1 || !strings.Contains(d[0].input, "late") {
		t.Fatalf("notices: %+v", d)
	}
}

func TestAutoBackground(t *testing.T) {
	h := newHarness(t, nil)
	started := make(chan string, 1)
	res, err := h.m.RunForeground(context.Background(), ForegroundSpec{
		SessionID: "ses_1", CallID: "call_a", Command: "echo early; sleep 30", Cwd: h.dir,
		Timeout: 10 * time.Second, AutoBackgroundAfter: 150 * time.Millisecond,
		OnStart: func(id string) { started <- id },
	})
	// The command is told its process id when it starts: the id it
	// keeps in the background (OWN-122, tool.output process_id).
	if id := <-started; err == nil && res.Backgrounded != nil && id != res.Backgrounded.ID {
		t.Errorf("OnStart: process %q, in the background %q", id, res.Backgrounded.ID)
	}
	// Stdout holds what was captured before the promotion ("" when the
	// shell was slow to start); the log always has all of it.
	if err != nil || res.Backgrounded == nil || !res.Auto || res.TimedOut || !strings.HasPrefix("early\n", string(res.Stdout)) {
		t.Fatalf("auto background: %+v %v", res, err)
	}
	eventually(t, "the output in the process log", func() bool {
		c, _, err := h.m.Logs(context.Background(), res.Backgrounded.ID, LogsRequest{})
		return err == nil && string(c.Chunk) == "early\n"
	})
	if _, err := h.m.Stop(context.Background(), res.Backgrounded.ID, "KILL", ""); err != nil {
		t.Fatal(err)
	}
	h.waitStatus(res.Backgrounded.ID, StatusKilled)
}

func TestStartRecordFailureLeavesNothing(t *testing.T) {
	h := newHarness(t, nil)
	h.store.failOn = EventProcessStarted
	_, err := h.m.Start(context.Background(), StartSpec{SessionID: "ses_1", Command: "sleep 30", Cwd: h.dir})
	if err == nil {
		t.Fatal("want an error when the record cannot be committed")
	}
	eventually(t, "the unrecorded process to be reaped", func() bool {
		h.m.mu.Lock()
		defer h.m.mu.Unlock()
		return len(h.m.live) == 0
	})
	if all, _ := h.store.ListProcesses(context.Background(), ""); len(all) != 0 {
		t.Fatalf("rows: %v", all)
	}
}

// BG-29: a process that ends on its own after Close looked at it (the
// daemon is closing) has its exit notice held for the next user turn,
// not dropped and not started as a turn.
func TestExitWhileClosingIsHeld(t *testing.T) {
	h := newHarness(t, nil)
	rec := h.start("echo late-exit", func(s *StartSpec) { s.NotifyOnExit = true; s.Name = "late" })
	got := h.waitStatus(rec.ID, StatusExited)
	eventually(t, "the exit notice", func() bool { return len(h.delivered()) == 1 })
	h.m.mu.Lock()
	h.m.closing = true
	h.m.mu.Unlock()
	h.m.notifyExit(*got, ExitNote{})
	if d := h.delivered(); len(d) != 1 {
		t.Fatalf("a closing manager started a turn: %+v", d)
	}
	held, _ := h.store.TakeNotices(context.Background(), "ses_1")
	if len(held) != 1 || !strings.Contains(held[0], rec.ID) || !strings.Contains(held[0], `Background command "late" completed (exit code 0)`) || !strings.HasPrefix(held[0], NoticeShutdown+": ") {
		t.Fatalf("held notices: %v", held)
	}
	h.m.mu.Lock()
	h.m.closing = false
	h.m.mu.Unlock()
}

// TOOL-87: a foreground run with MergeOutput reads stdout and stderr in
// the order they were written; at its timeout the group gets SIGTERM
// (a trap runs), SIGKILL after the grace period for what ignores it,
// and the result reports 143 as Claude Code 2.1.337 does. Direct and
// under the shim.
func TestForegroundMergedOutputAndGracefulTimeout(t *testing.T) {
	for _, shim := range []bool{false, true} {
		t.Run(fmt.Sprintf("shim=%v", shim), func(t *testing.T) {
			var mut func(*Config)
			if shim {
				mut = shimOn
			}
			h := newHarness(t, mut)
			var want strings.Builder
			for i := 1; i <= 30; i++ {
				fmt.Fprintf(&want, "o%d\ne%d\n", i, i)
			}
			var mu sync.Mutex
			streams := map[string]bool{}
			res, err := h.m.RunForeground(context.Background(), ForegroundSpec{
				SessionID: "ses_1", CallID: "call_m", Cwd: h.dir, MergeOutput: true,
				Command:  `i=1; while [ $i -le 30 ]; do echo o$i; echo e$i >&2; i=$((i+1)); done`,
				OnOutput: func(stream string, _ []byte) { mu.Lock(); streams[stream] = true; mu.Unlock() },
			})
			if err != nil || string(res.Stdout) != want.String() || len(res.Stderr) != 0 {
				t.Fatalf("merged output: %q %q %v", res.Stdout, res.Stderr, err)
			}
			mu.Lock()
			if streams["stderr"] {
				t.Errorf("merged output reported a stderr chunk")
			}
			mu.Unlock()

			// A stop that comes before the command has set its trap
			// (the shim and the shell start slowly on a loaded machine)
			// ends it with the SIGTERM, as it would in Claude Code. The
			// command prints its marker once the trap is set, and the
			// output stops at the stop: an attempt whose output lacks the
			// marker is retried.
			ready := func(callID, command string, timeout time.Duration, marker string) (ForegroundResult, time.Duration) {
				t.Helper()
				for attempt := 0; attempt < 5; attempt++ {
					start := time.Now()
					res, err := h.m.RunForeground(context.Background(), ForegroundSpec{
						SessionID: "ses_1", CallID: fmt.Sprintf("%s_%d", callID, attempt), Cwd: h.dir, MergeOutput: true,
						Timeout: timeout, Command: command,
					})
					d := time.Since(start)
					if err != nil || !res.TimedOut || res.ExitCode != 143 {
						t.Fatalf("%s: %+v %v", callID, res, err)
					}
					if strings.Contains(string(res.Stdout), marker) {
						return res, d
					}
					timeout *= 2
				}
				t.Fatalf("%s: the trap was never set before the stop", callID)
				return ForegroundResult{}, 0
			}

			mark := filepath.Join(t.TempDir(), "term")
			res, _ = ready("call_t", `trap 'echo got-term; echo x > `+mark+`; exit 0' TERM; echo begun; sleep 30 & wait`, 300*time.Millisecond, "begun")
			// The output stops at the stop (Claude Code's result is made
			// when the stop begins); the trap ran (SIGTERM).
			if string(res.Stdout) != "begun\n" {
				t.Fatalf("SIGTERM at the timeout: %q", res.Stdout)
			}
			eventually(t, "the SIGTERM trap", func() bool { _, err := os.Stat(mark); return err == nil })

			// SIGTERM ignored: SIGKILL after the grace period.
			_, d := ready("call_k", `trap '' TERM; echo ready; sleep 30`, 200*time.Millisecond, "ready")
			if d < 200*time.Millisecond+ForegroundKillGrace-100*time.Millisecond || d > 20*time.Second {
				t.Fatalf("SIGKILL came after %v: want the timeout plus the grace period", d)
			}
		})
	}
}

// TOOL-87: the stop cuts the output at its instant without losing what
// the command wrote before it, even when that is still in a pipe (or,
// under the shim, in its frames) because the reader is behind.
func TestForegroundStopKeepsOutputStillInThePipe(t *testing.T) {
	for _, shim := range []bool{false, true} {
		t.Run(fmt.Sprintf("shim=%v", shim), func(t *testing.T) {
			var mut func(*Config)
			if shim {
				mut = shimOn
			}
			h := newHarness(t, mut)
			var first sync.Once
			res, err := h.m.RunForeground(context.Background(), ForegroundSpec{
				SessionID: "ses_1", CallID: "call_p", Cwd: h.dir, MergeOutput: true, Timeout: 1500 * time.Millisecond,
				Command: `i=1; while [ $i -le 3000 ]; do echo line$i; i=$((i+1)); done; echo err-end >&2; sleep 30`,
				// The first delivery holds the reader past the stop.
				OnOutput: func(string, []byte) { first.Do(func() { time.Sleep(2500 * time.Millisecond) }) },
			})
			if err != nil || !res.TimedOut {
				t.Fatalf("%+v %v", res, err)
			}
			if out := string(res.Stdout); !strings.Contains(out, "line3000\n") || !strings.HasSuffix(out, "err-end\n") {
				t.Fatalf("output written before the stop lost: %d bytes", len(out))
			}
		})
	}
}

// BG-08: Claude Code's output limit: the log keeps everything up to the
// cap (5 GB by default; a negative cap selects it in tests), ends with
// Claude Code's truncation line, and the command is killed.
func TestHardOutputCapKillsCommand(t *testing.T) {
	if c := (Config{}).withDefaults(); c.LogCapBytes != -DefaultOutputCapBytes || DefaultOutputCapBytes != 5<<30 {
		t.Fatalf("default cap %d", c.LogCapBytes)
	}
	h := newHarness(t, func(c *Config) { c.LogCapBytes = -8192 })
	rec := h.start(`yes 0123456789012345678901234567890123456789`, nil)
	done := h.waitStatus(rec.ID, StatusExited)
	raw, err := os.ReadFile(done.LogPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(string(raw), "\n[output truncated: exceeded 5GB disk cap]\n") || len(raw) != 8192+len("\n[output truncated: exceeded 5GB disk cap]\n") {
		t.Fatalf("log size %d, tail %q", len(raw), raw[max(0, len(raw)-60):])
	}
}

// A job the command leaves running adds nothing to the result, which is
// made when the shell exits (Claude Code 2.1.358, live: oddbg5, oddbg7),
// and the job is neither blocked nor ended when it writes later: its
// output is read and dropped. The job here writes only once the result
// is in, so nothing depends on timing.
func TestForegroundResultEndsWithTheShell(t *testing.T) {
	for _, shim := range []bool{false, true} {
		t.Run(fmt.Sprintf("shim=%v", shim), func(t *testing.T) {
			var mut func(*Config)
			if shim {
				mut = shimOn
			}
			h := newHarness(t, mut)
			res, err := h.m.RunForeground(context.Background(), ForegroundSpec{
				SessionID: "ses_1", CallID: "call_j", Cwd: h.dir, MergeOutput: true, Timeout: time.Minute,
				Command: `( while [ ! -e go ]; do sleep 0.02; done; i=0; while [ $i -lt 10000 ]; do echo late; echo late >&2; i=$((i+1)); done; touch done ) & echo now`,
			})
			if err != nil || res.ExitCode != 0 || res.TimedOut {
				t.Fatalf("%+v %v", res, err)
			}
			if out := string(res.Stdout); out != "now\n" {
				t.Fatalf("result %q, want only what the shell wrote", out)
			}
			if err := os.WriteFile(filepath.Join(h.dir, "go"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			eventually(t, "the job to write its lines and finish", func() bool {
				_, err := os.Stat(filepath.Join(h.dir, "done"))
				return err == nil
			})
		})
	}
}
