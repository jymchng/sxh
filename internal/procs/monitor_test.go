package procs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/execution"
)

func (h *harness) monitor(spec MonitorSpec) *Monitor {
	h.t.Helper()
	if spec.SessionID == "" {
		spec.SessionID = "ses_1"
	}
	if spec.Command != "" && spec.Cwd == "" {
		spec.Cwd = h.dir
	}
	if spec.Description == "" {
		spec.Description = "test monitor"
	}
	mon, err := h.m.StartMonitor(context.Background(), spec)
	if err != nil {
		h.t.Fatalf("start monitor: %v", err)
	}
	return mon
}

func (h *harness) waitMonitor(id string, want MonitorState) *Monitor {
	h.t.Helper()
	var rec *Monitor
	eventually(h.t, fmt.Sprintf("monitor %s to be %s", id, want), func() bool {
		var err error
		rec, err = h.store.GetMonitor(context.Background(), id)
		return err == nil && rec.State == want
	})
	return rec
}

func TestMonitorBatchesLinesIntoInputs(t *testing.T) {
	// The window must cover a loaded machine's delay between the last line
	// and the exit being noticed, or the last batch leaves on its own before
	// the end notice (seen at load 40 with 150ms). The gate, not the window,
	// separates the two bursts.
	h := newHarness(t, func(c *Config) { c.MonitorWindow = 2 * time.Second })
	gate := filepath.Join(h.dir, "gate")
	// Two bursts separated by more than the batching window, then a clean
	// end. stderr is logged but never delivered.
	mon := h.monitor(MonitorSpec{
		Description: "deploy log",
		Command:     fmt.Sprintf(`echo a1; echo a2; echo noise >&2; echo a3; while [ ! -e %s ]; do sleep 0.02; done; echo b1; echo b2`, gate),
	})
	if mon.State != MonitorActive || mon.ProcessID == "" || mon.Command == "" {
		t.Fatalf("monitor record: %+v", mon)
	}
	eventually(t, "the first batch", func() bool { return len(h.delivered()) == 1 })
	first := h.delivered()[0]
	if first.source != SourceMonitor || first.meta[MetaKind] != KindMonitorEvent || first.meta[MetaMonitorID] != mon.ID || first.meta[MetaProcessID] != mon.ProcessID {
		t.Fatalf("routing: %+v", first)
	}
	if !strings.Contains(first.input, "<summary>Monitor event: \"deploy log\"</summary>\n<event>a1\na2\na3</event>") || strings.Contains(first.input, "noise") {
		t.Fatalf("first batch (one input for the whole burst, stdout only):\n%s", first.input)
	}
	if !strings.Contains(first.input, mon.ID) || !strings.Contains(first.input, `"deploy log"`) {
		t.Fatalf("the input must name the monitor:\n%s", first.input)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	done := h.waitMonitor(mon.ID, MonitorEnded)
	if done.EndReason != ReasonStreamEnded || done.FiredCount != 2 || done.LineCount != 5 || done.EndedAt == nil {
		t.Fatalf("ended record: %+v", done)
	}
	d := h.delivered()
	if len(d) != 2 {
		t.Fatalf("want 2 inputs (the last batch travels with the end notice), got %d", len(d))
	}
	last := d[1]
	if last.meta[MetaKind] != KindMonitorEnded || !strings.Contains(last.input, "<summary>Monitor \"deploy log\" stream ended</summary>\n<event>b1\nb2</event>") || !strings.Contains(last.input, "<status>completed</status>") {
		t.Fatalf("final input:\n%s", last.input)
	}

	evs := h.store.eventsOf(EventMonitorEvent)
	if len(evs) != 2 || fmt.Sprint(evs[0].Payload["lines"]) != "[a1 a2 a3]" || evs[0].Payload["truncated"] != 0 {
		t.Fatalf("monitor.event payloads: %v", evs)
	}
	if n := len(h.store.eventsOf(EventMonitorStarted)); n != 1 {
		t.Fatalf("%d monitor.started", n)
	}
	ended := h.store.eventsOf(EventMonitorEnded)
	if len(ended) != 1 || ended[0].Payload["reason"] != ReasonStreamEnded || ended[0].Payload["exit_code"] != 0 {
		t.Fatalf("monitor.ended: %v", ended)
	}
	// stderr is still in the process log.
	chunk, _, _ := h.m.Logs(context.Background(), mon.ProcessID, LogsRequest{})
	if !strings.Contains(string(chunk.Chunk), "noise") {
		t.Fatalf("stderr missing from the log: %q", chunk.Chunk)
	}
	// The monitor's own process does not also send an exit notice.
	for _, in := range d {
		if in.meta[MetaKind] == KindProcessExit {
			t.Fatalf("duplicate exit notice: %+v", in)
		}
	}
}

func TestMonitorFilterSpendsNoTurnWhenSilent(t *testing.T) {
	h := newHarness(t, nil)
	gate := filepath.Join(h.dir, "gate")
	mon := h.monitor(MonitorSpec{
		Pattern: `^ERROR\b`,
		Command: fmt.Sprintf(`for i in 1 2 3 4 5; do echo "info $i"; done; while [ ! -e %s ]; do sleep 0.02; done; echo "ERROR disk full"; echo "info 6"; sleep 30`, gate),
	})
	eventually(t, "the unfiltered output to reach the log", func() bool {
		c, _, _ := h.m.Logs(context.Background(), mon.ProcessID, LogsRequest{})
		return strings.Contains(string(c.Chunk), "info 5")
	})
	time.Sleep(200 * time.Millisecond) // several batching windows
	if d := h.delivered(); len(d) != 0 {
		t.Fatalf("non-matching lines must not start a turn: %+v", d)
	}
	if n := len(h.store.eventsOf(EventMonitorEvent)); n != 0 {
		t.Fatalf("%d monitor.event without a match", n)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the matching line", func() bool { return len(h.delivered()) == 1 })
	in := h.delivered()[0].input
	if !strings.Contains(in, "<event>ERROR disk full</event>") || strings.Contains(in, "info") {
		t.Fatalf("filtered input:\n%s", in)
	}
	live, _ := h.m.GetMonitor(context.Background(), mon.ID)
	if live.LineCount != 1 || live.FiredCount != 1 || live.Pattern != `^ERROR\b` {
		t.Fatalf("counters: %+v", live)
	}

	// stopped by user: no turn, the owned command is stopped.
	stopped, err := h.m.StopMonitor(context.Background(), mon.ID, "")
	if err != nil || stopped.State != MonitorStopped || stopped.EndReason != ReasonStopped {
		t.Fatalf("stop: %+v %v", stopped, err)
	}
	h.waitStatus(mon.ProcessID, StatusKilled)
	time.Sleep(100 * time.Millisecond)
	if d := h.delivered(); len(d) != 1 {
		t.Fatalf("stopping a monitor must not start a turn: %+v", d)
	}
	ended := h.store.eventsOf(EventMonitorEnded)
	if len(ended) != 1 || ended[0].Payload["reason"] != ReasonStopped {
		t.Fatalf("monitor.ended: %v", ended)
	}
	// Idempotent.
	again, err := h.m.StopMonitor(context.Background(), mon.ID, "")
	if err != nil || again.State != MonitorStopped {
		t.Fatalf("second stop: %+v %v", again, err)
	}
}

func TestMonitorCapsLinesAndShowsCount(t *testing.T) {
	h := newHarness(t, func(c *Config) {
		c.MonitorMaxLines = 5
		c.MonitorMaxLineBytes = 20
		c.MonitorWindow = 300 * time.Millisecond
	})
	mon := h.monitor(MonitorSpec{Command: `i=0; while [ $i -lt 12 ]; do echo "row $i"; i=$((i+1)); done; echo 0123456789012345678901234567890; sleep 30`})
	eventually(t, "the batch", func() bool { return len(h.delivered()) == 1 })
	in := h.delivered()[0].input
	if !strings.Contains(in, "<event>row 0\nrow 1\nrow 2\nrow 3\nrow 4\n...(truncated)</event>") || strings.Contains(in, "row 5") {
		t.Fatalf("capped input:\n%s", in)
	}
	// Claude Code 2.1.358 names no file for what was cut; the log keeps
	// every line (below).
	ev := h.store.eventsOf(EventMonitorEvent)
	if len(ev) != 1 || ev[0].Payload["truncated"] != 8 || len(ev[0].Payload["lines"].([]string)) != 5 {
		t.Fatalf("event: %v", ev)
	}
	// Nothing is lost: the log has every line.
	chunk, _, _ := h.m.Logs(context.Background(), mon.ProcessID, LogsRequest{})
	if !strings.Contains(string(chunk.Chunk), "row 11\n0123456789012345678901234567890\n") {
		t.Fatalf("log: %q", chunk.Chunk)
	}
	_, _ = h.m.StopMonitor(context.Background(), mon.ID, "")
}

func TestMonitorLongLineIsTruncated(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.MonitorMaxLineBytes = 10 })
	h.monitor(MonitorSpec{Command: `echo abcdefghijklmnopqrstuvwxyz`})
	eventually(t, "the input", func() bool { return len(h.delivered()) >= 1 })
	if in := h.delivered()[0].input; !strings.Contains(in, "abcdefghij...(truncated)") || strings.Contains(in, "klm") {
		t.Fatalf("input:\n%s", in)
	}
}

func TestMonitorDeadlineExpires(t *testing.T) {
	h := newHarness(t, nil)
	mon := h.monitor(MonitorSpec{Command: "sleep 30", Deadline: 200 * time.Millisecond})
	if mon.DeadlineAt == nil {
		t.Fatalf("deadline not recorded: %+v", mon)
	}
	done := h.waitMonitor(mon.ID, MonitorExpired)
	if done.EndReason != ReasonExpired || done.FiredCount != 0 {
		t.Fatalf("expired record: %+v", done)
	}
	// The owned command is stopped, and the agent gets an expiry notice.
	h.waitStatus(mon.ProcessID, StatusKilled)
	eventually(t, "the expiry notice", func() bool { return len(h.delivered()) == 1 })
	d := h.delivered()[0]
	if d.meta[MetaKind] != KindMonitorEnded || !strings.Contains(d.input, "<event>[Monitor expired after 0s with no events delivered. Re-arm it if you still need the watch \u2014 and widen the filter if silence was unexpected.]</event>") {
		t.Fatalf("expiry notice: %+v", d)
	}
	time.Sleep(100 * time.Millisecond)
	if n := len(h.delivered()); n != 1 {
		t.Fatalf("%d inputs after expiry, want 1", n)
	}
	if ended := h.store.eventsOf(EventMonitorEnded); len(ended) != 1 || ended[0].Payload["reason"] != ReasonExpired {
		t.Fatalf("monitor.ended: %v", ended)
	}
}

func TestMonitorDeadlineDefaultAndClamp(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.MonitorMaxDeadline = 10 * time.Minute })
	def := h.monitor(MonitorSpec{Command: "sleep 30"})
	if got := def.DeadlineAt.Sub(def.CreatedAt); got != 5*time.Minute {
		t.Fatalf("default deadline = %s, want 5m", got)
	}
	long := h.monitor(MonitorSpec{Command: "sleep 30", Deadline: time.Hour})
	if got := long.DeadlineAt.Sub(long.CreatedAt); got != 10*time.Minute {
		t.Fatalf("clamped deadline = %s, want 10m", got)
	}
	h.m.StopSession(context.Background(), "ses_1", "")

	// Both limits can be switched off in the configuration.
	h2 := newHarness(t, func(c *Config) { c.MonitorDefaultDeadline, c.MonitorMaxDeadline = -1, -1 })
	unbounded := h2.monitor(MonitorSpec{Command: "sleep 30"})
	far := h2.monitor(MonitorSpec{Command: "sleep 30", Deadline: 48 * time.Hour})
	if unbounded.DeadlineAt != nil || far.DeadlineAt.Sub(far.CreatedAt) != 48*time.Hour {
		t.Fatalf("unlimited config: %v %v", unbounded.DeadlineAt, far.DeadlineAt)
	}
	h2.m.StopSession(context.Background(), "ses_1", "")
}

func TestNotices(t *testing.T) {
	h := newHarness(t, nil)
	ctx := context.Background()
	h.m.AddNotice(ctx, "ses_1", NoticeStopped, "a")
	h.m.AddNotice(ctx, "ses_1", NoticeStopped, "b")
	h.m.AddNotice(ctx, "ses_2", NoticeStopped, "c")
	h.m.AddNotice(ctx, "", NoticeStopped, "ignored")
	if got, _ := h.m.TakeNotices(ctx, "ses_1"); fmt.Sprint(got) != "[stopped: a stopped: b]" {
		t.Fatalf("notices: %v", got)
	}
	if got, _ := h.m.TakeNotices(ctx, "ses_1"); len(got) != 0 {
		t.Fatalf("notices are handed out once: %v", got)
	}
	if got, _ := h.m.TakeNotices(ctx, "ses_2"); fmt.Sprint(got) != "[stopped: c]" {
		t.Fatalf("notices: %v", got)
	}
}

func TestMonitorScriptFailed(t *testing.T) {
	// A batching window longer than the test: the stdout line can only
	// travel with the end notice, however slowly the command runs (with
	// a short window a loaded machine may deliver it as its own batch
	// first).
	h := newHarness(t, func(c *Config) { c.MonitorWindow = time.Hour })
	mon := h.monitor(MonitorSpec{Command: "echo partial; echo boom >&2; exit 7"})
	done := h.waitMonitor(mon.ID, MonitorFailed)
	if done.EndReason != ReasonScriptFailed {
		t.Fatalf("record: %+v", done)
	}
	eventually(t, "the failure notice", func() bool { return len(h.delivered()) > 0 })
	if d := h.delivered(); len(d) != 1 || d[0].meta[MetaKind] != KindMonitorEnded {
		t.Fatalf("want one end input, got %+v", d)
	}
	in := h.delivered()[0].input
	if !strings.Contains(in, "partial") || !strings.Contains(in, "<status>failed</status>\n<summary>Monitor \"test monitor\" script failed (exit 7)</summary>\n<event>partial</event>") || !strings.Contains(in, "<output-file>") {
		t.Fatalf("failure input:\n%s", in)
	}
	// Only stdout feeds the monitor; stderr is kept in the log (BG-14).
	if strings.Contains(in, "boom") {
		t.Fatalf("a stderr line reached the agent:\n%s", in)
	}
	if chunk, _, err := h.m.Logs(context.Background(), done.ProcessID, LogsRequest{}); err != nil || !strings.Contains(string(chunk.Chunk), "boom") {
		t.Fatalf("stderr missing from the log: %q %v", chunk.Chunk, err)
	}
	if ended := h.store.eventsOf(EventMonitorEnded); len(ended) != 1 || ended[0].Payload["exit_code"] != 7 {
		t.Fatalf("monitor.ended: %v", ended)
	}
}

func TestMonitorOnExistingProcess(t *testing.T) {
	h := newHarness(t, nil)
	gate := filepath.Join(h.dir, "gate")
	rec := h.start(fmt.Sprintf(`echo before; while [ ! -e %s ]; do sleep 0.02; done; echo after; sleep 30`, gate), nil)
	eventually(t, "early output", func() bool {
		c, _, _ := h.m.Logs(context.Background(), rec.ID, LogsRequest{})
		return strings.Contains(string(c.Chunk), "before")
	})
	ctx := context.Background()
	if _, err := h.m.StartMonitor(ctx, MonitorSpec{SessionID: "ses_other", ProcessID: rec.ID, Description: "x"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("another session must not watch the process: %v", err)
	}
	mon := h.monitor(MonitorSpec{ProcessID: rec.ID})
	if mon.Command != "" || mon.ProcessID != rec.ID {
		t.Fatalf("record: %+v", mon)
	}
	if got := h.m.MonitorsOfProcess(rec.ID); len(got) != 1 || got[0].ID != mon.ID {
		t.Fatalf("MonitorsOfProcess: %+v", got)
	}
	if err := os.WriteFile(gate, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the line written after attaching", func() bool { return len(h.delivered()) == 1 })
	if in := h.delivered()[0].input; !strings.Contains(in, "<event>after</event>") || strings.Contains(in, "before") {
		t.Fatalf("input:\n%s", in)
	}
	// Stopping the monitor leaves a process it does not own alone.
	if _, err := h.m.StopMonitor(ctx, mon.ID, ""); err != nil {
		t.Fatal(err)
	}
	time.Sleep(100 * time.Millisecond)
	if cur, _ := h.m.Get(ctx, rec.ID); cur.Status != StatusRunning || !execution.GroupAlive(rec.PGID) {
		t.Fatalf("watched process must keep running: %+v", cur)
	}
	// Stopping the process ends a second monitor as stopped, silently.
	mon2 := h.monitor(MonitorSpec{ProcessID: rec.ID})
	if _, err := h.m.Stop(ctx, rec.ID, "", ""); err != nil {
		t.Fatal(err)
	}
	if done := h.waitMonitor(mon2.ID, MonitorStopped); done.EndReason != ReasonStopped {
		t.Fatalf("record: %+v", done)
	}
	if _, err := h.m.StartMonitor(ctx, MonitorSpec{SessionID: "ses_1", ProcessID: rec.ID, Description: "late"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("an ended process cannot be monitored: %v", err)
	}
	if n := len(h.delivered()); n != 1 {
		t.Fatalf("%d inputs, want 1", n)
	}
}

func TestMonitorBackPressureWhileQueued(t *testing.T) {
	h := newHarness(t, nil)
	g1, g2 := filepath.Join(h.dir, "g1"), filepath.Join(h.dir, "g2")
	mon := h.monitor(MonitorSpec{Command: fmt.Sprintf(
		`echo one; while [ ! -e %s ]; do sleep 0.02; done; echo two; while [ ! -e %s ]; do sleep 0.02; done; echo three; sleep 30`, g1, g2)})
	eventually(t, "the first input", func() bool { return len(h.delivered()) == 1 })
	// The first delivery is still waiting in the session queue: further
	// batches must accumulate instead of queueing more turns.
	h.mu.Lock()
	h.queued[h.inputs[0].turnID] = true
	h.mu.Unlock()
	lines := func() int64 {
		cur, err := h.m.GetMonitor(context.Background(), mon.ID)
		if err != nil {
			t.Fatal(err)
		}
		return cur.LineCount
	}
	deferred := func() int {
		h.mu.Lock()
		defer h.mu.Unlock()
		return h.deferred
	}
	_ = os.WriteFile(g1, nil, 0o600)
	eventually(t, "the monitor to read two", func() bool { return lines() == 2 })
	_ = os.WriteFile(g2, nil, 0o600)
	eventually(t, "the monitor to read three", func() bool { return lines() == 3 })
	// With both lines pending, a batching window must close and hold the
	// batch back (no second input) because the first is still queued.
	held := deferred()
	eventually(t, "a flush deferred by back-pressure", func() bool { return deferred() > held })
	if n := len(h.delivered()); n != 1 {
		t.Fatalf("%d inputs while the previous one is still queued, want 1", n)
	}
	h.mu.Lock()
	h.queued = map[string]bool{}
	h.mu.Unlock()
	eventually(t, "the coalesced input", func() bool { return len(h.delivered()) == 2 })
	if in := h.delivered()[1].input; !strings.Contains(in, "<event>two\nthree</event>") {
		t.Fatalf("coalesced input:\n%s", in)
	}
	_, _ = h.m.StopMonitor(context.Background(), mon.ID, "")
}

func TestMonitorEndsWhenDeliveryImpossible(t *testing.T) {
	h := newHarness(t, nil)
	h.mu.Lock()
	h.enqErr = errors.New("session is archived")
	h.mu.Unlock()
	mon := h.monitor(MonitorSpec{Command: "echo hello; sleep 30"})
	done := h.waitMonitor(mon.ID, MonitorFailed)
	if done.EndReason != ReasonFailed || !strings.Contains(done.EndDetail, "archived") {
		t.Fatalf("record: %+v", done)
	}
	h.waitStatus(mon.ProcessID, StatusKilled)
}

func TestMonitorValidation(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.MaxMonitorsPerSession = 1 })
	ctx := context.Background()
	for name, spec := range map[string]MonitorSpec{
		"no session":     {Command: "true", Cwd: h.dir, Description: "d"},
		"no description": {SessionID: "s", Command: "true", Cwd: h.dir},
		"both":           {SessionID: "s", Command: "true", ProcessID: "prc_x", Cwd: h.dir, Description: "d"},
		"neither":        {SessionID: "s", Description: "d"},
		"bad pattern":    {SessionID: "s", Command: "true", Cwd: h.dir, Description: "d", Pattern: "("},
		"bad deadline":   {SessionID: "s", Command: "true", Cwd: h.dir, Description: "d", Deadline: -1},
		"bad cwd":        {SessionID: "s", Command: "true", Cwd: "rel", Description: "d"},
	} {
		if _, err := h.m.StartMonitor(ctx, spec); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
	if _, err := h.m.StartMonitor(ctx, MonitorSpec{SessionID: "s", ProcessID: "prc_missing", Description: "d"}); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing process: %v", err)
	}
	mon := h.monitor(MonitorSpec{Command: "sleep 30"})
	if _, err := h.m.StartMonitor(ctx, MonitorSpec{SessionID: "ses_1", Command: "true", Cwd: h.dir, Description: "d"}); !errors.Is(err, ErrLimit) {
		t.Errorf("want ErrLimit, got %v", err)
	}
	list, err := h.m.ListMonitors(ctx, "ses_1")
	if err != nil || len(list) != 1 || list[0].ID != mon.ID || list[0].State != MonitorActive {
		t.Fatalf("list: %+v %v", list, err)
	}
	if _, err := h.m.GetMonitor(ctx, "mon_missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
	// Nothing invalid left a process or an event behind.
	if n := len(h.store.eventsOf(EventProcessStarted)); n != 1 {
		t.Fatalf("%d processes started, want 1", n)
	}
	h.m.StopSession(ctx, "ses_1", "session archived")
	h.waitMonitor(mon.ID, MonitorStopped)
	h.waitStatus(mon.ProcessID, StatusKilled)
}

// A monitor whose last lines go out with its end is active in the
// records until that notice is queued: an agent that ends its turn
// meanwhile waits for it (OWN-112).
func TestMonitorActiveUntilItsLastNotice(t *testing.T) {
	h := newHarness(t, nil)
	states := make(chan MonitorState, 4)
	h.onEnqueue = func(meta map[string]string) {
		rec, err := h.store.GetMonitor(context.Background(), meta[MetaMonitorID])
		if err == nil {
			states <- rec.State
		}
	}
	mon := h.monitor(MonitorSpec{Command: "echo a"})
	h.waitMonitor(mon.ID, MonitorEnded)
	if got := <-states; got != MonitorActive {
		t.Fatalf("the monitor was %q before its notice was queued", got)
	}
}

// Claude Code 2.1.358 (live, tests/parity/told/auto-monitor): an event
// is cut at 3,000 characters, a line at 500.
func TestMonitorEventCutAsClaudeCode(t *testing.T) {
	var lines []string
	for i := 1; i <= 400; i++ {
		lines = append(lines, fmt.Sprintf("line %d", i))
	}
	text := eventText(Monitor{}, lines, 0, "")
	if len(text) != 3015 || !strings.HasSuffix(text, "line 345\nlin\n...(truncated)") {
		t.Fatalf("%d bytes, ends %q", len(text), text[len(text)-40:])
	}
	if got := eventText(Monitor{}, []string{"a", "b"}, 0, ""); got != "a\nb" {
		t.Fatalf("short event: %q", got)
	}
	if c := (Config{}).withDefaults(); c.MonitorMaxLineBytes != 500 {
		t.Fatalf("line cap %d", c.MonitorMaxLineBytes)
	}
}

// A monitor's events name the call that started it, and its end the
// output file and the summary (feature monitor_end_summary): what sxh -p
// writes as task_started and task_notification (Claude Code 2.1.358,
// live, parity run oddend/mon).
func TestMonitorEventsForClients(t *testing.T) {
	h := newHarness(t, nil)
	mon := h.monitor(MonitorSpec{Description: "deploy log", Command: "echo a", CallID: "call_7"})
	h.waitMonitor(mon.ID, MonitorEnded)
	started, ended := h.store.eventsOf(EventMonitorStarted), h.store.eventsOf(EventMonitorEnded)
	if len(started) != 1 || started[0].Payload["call_id"] != "call_7" {
		t.Errorf("started: %+v", started)
	}
	if len(ended) != 1 || ended[0].Payload["call_id"] != "call_7" || ended[0].Payload["summary"] != `Monitor "deploy log" stream ended` {
		t.Fatalf("ended: %+v", ended)
	}
	if f, _ := ended[0].Payload["output_file"].(string); f == "" {
		t.Error("the end names no output file")
	}
}

// TestMonitorDescriptionAsGiven: Claude Code 2.1.358 (live) keeps a
// monitor's description as the call gave it: outer spaces, line breaks,
// a blank one and 602 characters.
func TestMonitorDescriptionAsGiven(t *testing.T) {
	h := newHarness(t, nil)
	for _, d := range []string{"  Watch  padded ", "   ", "a\n b\t", " " + strings.Repeat("d", 600) + " "} {
		if mon := h.monitor(MonitorSpec{Description: d, Command: "true"}); mon.Description != d {
			t.Errorf("description %q, want %q", mon.Description, d)
		}
	}
}
