package goals

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"
)

// deferHarness extends the goal harness with background work, a fake
// clock and a captured idle timer.
type deferHarness struct {
	*harness
	mu    sync.Mutex
	now   time.Time
	work  []Work
	busy  bool
	timer time.Duration // last armed delay; 0 = none armed
}

func newDeferHarness(t *testing.T, cfg Config) *deferHarness {
	d := &deferHarness{now: time.Date(2026, 12, 6, 10, 0, 0, 0, time.UTC)}
	d.harness = newHarness(t, cfg)
	d.svc.deps.Now = func() time.Time { d.mu.Lock(); defer d.mu.Unlock(); return d.now }
	d.svc.deps.BackgroundWork = func(context.Context, string) ([]Work, error) {
		d.mu.Lock()
		defer d.mu.Unlock()
		return append([]Work(nil), d.work...), nil
	}
	d.svc.deps.SessionBusy = func(context.Context, string) bool { d.mu.Lock(); defer d.mu.Unlock(); return d.busy }
	d.svc.deps.AfterFunc = func(delay time.Duration, _ func()) func() {
		d.mu.Lock()
		d.timer = delay
		d.mu.Unlock()
		return func() {
			d.mu.Lock()
			d.timer = 0
			d.mu.Unlock()
		}
	}
	return d
}

func (d *deferHarness) advance(by time.Duration) {
	d.mu.Lock()
	d.now = d.now.Add(by)
	d.mu.Unlock()
}

func (d *deferHarness) armed() time.Duration {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.timer
}

func (d *deferHarness) fire() Outcome { return d.svc.FireCheckin(context.Background(), "ses_1") }

// The owner's report: with background agents running, a turn end must
// not evaluate the goal (no "Goal not met yet", no continuation).
func TestGoalDeferredWhileBackgroundWorkRuns(t *testing.T) {
	d := newDeferHarness(t, Config{})
	d.answers = []string{`{"met": true, "reason": "report.md written"}`}
	d.set("report.md exists", 0)
	d.work = []Work{{ID: "ses_child", Kind: WorkSubagent, Text: "Write the report", StartedAt: d.now}}
	if out := d.end("trn_1"); out != OutcomeDeferred {
		t.Fatalf("turn end with a background agent: %s", out)
	}
	if len(d.evalSeen) != 0 || len(d.inputs) != 1 {
		t.Fatalf("a deferred turn end must neither evaluate nor continue: %d evaluations, inputs %q", len(d.evalSeen), d.inputs)
	}
	if got := d.armed(); got != 30*time.Minute {
		t.Fatalf("idle check-in armed after %s, want 30m", got)
	}
	g, _ := d.svc.Get(context.Background(), "ses_1")
	if g.Deferred == nil || !g.Deferred.Since.Equal(d.now) || g.Deferred.NextCheckinAt == nil || g.Evaluations != 0 || g.Iterations != 0 {
		t.Fatalf("goal while deferred: %+v %+v", g, g.Deferred)
	}
	if p := d.store.last(EventDeferred); p == nil || p["turn_id"] != "trn_1" || len(p["work"].([]map[string]any)) != 1 {
		t.Fatalf("goal.deferred: %v", p)
	}
	// The agent reports back: its notification's turn ends with no work
	// left and is evaluated as usual.
	d.advance(5 * time.Minute)
	d.work = nil
	if out := d.end("trn_2"); out != OutcomeAchieved {
		t.Fatalf("turn end after the work reported: %s", out)
	}
	if d.armed() != 0 {
		t.Fatal("the idle timer must stop once the goal is evaluated")
	}
}

func TestGoalIdleCheckinTimingAndTexts(t *testing.T) {
	d := newDeferHarness(t, Config{})
	d.answers = []string{`{"met": false, "reason": "not yet"}`}
	d.set("the build passes", 0)
	started := d.now
	d.work = []Work{
		{ID: "bsyw0ybyb", Kind: WorkShell, Text: "sleep 200; echo DONE > done.txt", StartedAt: started},
		{ID: "mon_1", Kind: WorkMonitor, Text: "Wait until done.txt contains DONE", StartedAt: started.Add(time.Second)},
	}
	if out := d.end("trn_1"); out != OutcomeDeferred {
		t.Fatalf("deferred: %s", out)
	}
	// The timer fires at 30 min while the session is idle.
	d.advance(30 * time.Minute)
	if out := d.fire(); out != OutcomeCheckin {
		t.Fatalf("first idle check-in: %s", out)
	}
	want := "<task-notification>\n<summary>Goal check-in: background work still running</summary>\n</task-notification>\n" +
		"<system-reminder>\nGoal check-in: «the build passes» is still active, and evaluation has been deferred for 30 min because background work is still running:\n" +
		"- bsyw0ybyb · shell · sleep 200; echo DONE &gt; done.txt\n" +
		"- mon_1 · monitor · Wait until done.txt contains DONE\n" +
		"Check on their progress (e.g. read their output). If they are progressing, say so briefly and keep waiting; if they are stuck or no longer needed, fix or stop them and continue toward the goal.\n</system-reminder>"
	if got := d.inputs[len(d.inputs)-1]; got != want {
		t.Fatalf("idle check-in text:\n%s\nwant:\n%s", got, want)
	}
	if k := d.kinds[len(d.kinds)-1]; k != KindGoalCheckin {
		t.Fatalf("check-in trigger %q", k)
	}
	// The next threshold doubles: 60 min after this check-in.
	if got := d.armed(); got != 60*time.Minute {
		t.Fatalf("second check-in armed after %s, want 60m", got)
	}
	// The check-in's own turn ends with the work still running: no
	// evaluation, no inline check-in (only seconds since the last one).
	d.advance(10 * time.Second)
	n := len(d.inputs)
	if out := d.end("trn_2"); out != OutcomeDeferred || len(d.inputs) != n || len(d.evalSeen) != 0 {
		t.Fatalf("check-in turn end: %s, %d inputs, %d evaluations", out, len(d.inputs), len(d.evalSeen))
	}
	if got := d.armed(); got != 60*time.Minute-10*time.Second {
		t.Fatalf("re-armed after %s", got)
	}
	// A busy session postpones the check-in by a minute.
	d.advance(60 * time.Minute)
	d.busy = true
	if out := d.fire(); out != OutcomeSkipped || d.armed() != time.Minute {
		t.Fatalf("busy: %s, armed %s", out, d.armed())
	}
	d.busy = false
	if out := d.fire(); out != OutcomeCheckin || !strings.Contains(d.inputs[len(d.inputs)-1], "deferred for 60 min") {
		t.Fatalf("second check-in: %s %q", out, d.inputs[len(d.inputs)-1])
	}
	if got := d.armed(); got != 120*time.Minute {
		t.Fatalf("third check-in armed after %s, want 120m", got)
	}
	// Third idle check-in: the cap texts; then the timer only re-arms.
	d.advance(120 * time.Minute)
	if out := d.fire(); out != OutcomeCheckin {
		t.Fatalf("third check-in: %s", out)
	}
	last := d.inputs[len(d.inputs)-1]
	if !strings.Contains(last, "<summary>Goal check-in: background work still running · idle check-ins paused until your next message</summary>") ||
		!strings.HasSuffix(last, "continue toward the goal. sxh won't wake this session for another check-in until the user sends a message, so say clearly where things stand.\n</system-reminder>") {
		t.Fatalf("cap check-in: %q", last)
	}
	if p := d.store.last(EventCheckin); p["idle_cap_reached"] != true || p["trigger"] != CheckinIdleTimer || p["idle_checkins"] != 3 {
		t.Fatalf("goal.checkin: %v", p)
	}
	d.advance(120 * time.Minute)
	n = len(d.inputs)
	if out := d.fire(); out != OutcomeSkipped || len(d.inputs) != n {
		t.Fatalf("after the cap: %s", out)
	}
	// The user's next message lifts the cap.
	d.svc.OnTurnEnd(context.Background(), TurnEnd{SessionID: "ses_1", TurnID: "trn_u", ByUser: true})
	if g, _ := d.svc.Get(context.Background(), "ses_1"); g.Deferred == nil || g.Deferred.IdleCheckins != 0 {
		t.Fatalf("after a user message: %+v", g.Deferred)
	}
}

func TestGoalCheckinWorkNoLongerRunning(t *testing.T) {
	d := newDeferHarness(t, Config{})
	d.answers = []string{`{"met": false, "reason": "not yet"}`}
	d.set("x", 0)
	d.work = []Work{{ID: "ses_c", Kind: WorkSubagent, Text: "t", StartedAt: d.now}}
	d.end("trn_1")
	// The work ended without reporting back.
	d.work = nil
	d.advance(31 * time.Minute)
	if out := d.fire(); out != OutcomeCheckin {
		t.Fatalf("check-in: %s", out)
	}
	want := "<task-notification>\n<summary>Goal check-in: background work no longer running</summary>\n</task-notification>\n" +
		"<system-reminder>\nGoal check-in: «x» is still active. Its evaluation was deferred for 31 min while background work ran, and that work is no longer running (it finished or was stopped without reporting back). Continue toward the goal.\n</system-reminder>"
	if got := d.inputs[len(d.inputs)-1]; got != want {
		t.Fatalf("got %q", got)
	}
	// That check-in's turn ends with no work: evaluated as usual.
	if out := d.end("trn_2"); out != OutcomeContinued || len(d.evalSeen) != 1 {
		t.Fatalf("evaluation after the check-in: %s", out)
	}
	if g, _ := d.svc.Get(context.Background(), "ses_1"); g.Deferred != nil {
		t.Fatalf("deferral must end: %+v", g.Deferred)
	}
}

// A turn end past the threshold injects the check-in itself (trigger
// turn_end, the body only).
func TestGoalTurnEndCheckin(t *testing.T) {
	d := newDeferHarness(t, Config{CheckinInterval: 10 * time.Minute})
	d.set("y", 0)
	d.work = []Work{{ID: "p1", Kind: WorkShell, Text: "make test", StartedAt: d.now}}
	d.end("trn_1")
	d.advance(11 * time.Minute)
	if out := d.end("trn_2"); out != OutcomeCheckin {
		t.Fatalf("turn end past the threshold: %s", out)
	}
	want := "Goal check-in: «y» is still active, and evaluation has been deferred for 11 min because background work is still running:\n- p1 · shell · make test\nCheck on their progress"
	if got := d.inputs[len(d.inputs)-1]; !strings.HasPrefix(got, want) {
		t.Fatalf("turn-end check-in: %q", got)
	}
	if p := d.store.last(EventCheckin); p["trigger"] != CheckinTurnEnd || p["checkins"] != 1 {
		t.Fatalf("goal.checkin: %v", p)
	}
	if got := d.armed(); got != 20*time.Minute {
		t.Fatalf("next threshold %s, want 20m", got)
	}
}

func TestCheckinLineIsCut(t *testing.T) {
	_, body := checkinText("c", time.Minute, []Work{{ID: "p", Kind: WorkShell, Text: strings.Repeat("a", 200)}})
	line := strings.Split(body, "\n")[1]
	if !strings.HasSuffix(line, "… [+94 chars]") || !strings.HasPrefix(line, "- p · shell · aaa") {
		t.Fatalf("line: %q", line)
	}
}

// An interrupt keeps the check-ins (Claude Code 2.1.337, live: Esc on a
// check-in's turn, then on a user's turn; the idle check-ins came at
// their times, 2 and 4 min after the one before). An interrupted turn
// is not a turn-end pass: the deferral run and its timer stay as they
// were (BG-32; docs/cc-parity/goal-deferral.md).
func TestGoalCheckinsSurviveAnInterrupt(t *testing.T) {
	d := newDeferHarness(t, Config{CheckinInterval: time.Minute})
	d.answers = []string{`{"met": false, "reason": "not yet"}`}
	d.set("done.txt contains DONE", 0)
	d.work = []Work{{ID: "prc_1", Kind: WorkShell, Text: "sleep 600; echo DONE > done.txt", StartedAt: d.now}}
	if out := d.end("trn_1"); out != OutcomeDeferred {
		t.Fatalf("deferred: %s", out)
	}
	interrupt := func(turnID string) {
		t.Helper()
		out := d.svc.OnTurnEnd(context.Background(), TurnEnd{SessionID: "ses_1", TurnID: turnID, Cancelled: true, Error: "cancelled"})
		if out != OutcomeInterrupted {
			t.Fatalf("interrupted turn %s: %s", turnID, out)
		}
		if d.armed() == 0 {
			t.Fatalf("the interrupt of %s stopped the idle check-in timer", turnID)
		}
		g, err := d.svc.Get(context.Background(), "ses_1")
		if err != nil || g.Deferred == nil || g.Paused() {
			t.Fatalf("goal after the interrupt of %s: %+v %v", turnID, g, err)
		}
	}
	// The first idle check-in; the user interrupts its turn.
	d.advance(time.Minute)
	if out := d.fire(); out != OutcomeCheckin {
		t.Fatalf("first idle check-in: %s", out)
	}
	interrupt("trn_checkin_1")
	// The second comes at its time (2 min after the first).
	d.advance(2 * time.Minute)
	if out := d.fire(); out != OutcomeCheckin {
		t.Fatalf("idle check-in after an interrupted check-in: %s", out)
	}
	if n := strings.Count(strings.Join(d.inputs, "\n"), "<summary>Goal check-in: background work still running</summary>"); n != 2 {
		t.Fatalf("%d idle check-ins, want 2", n)
	}
	// A turn of the user, interrupted, changes nothing either; the work
	// meanwhile ended without a notice, which the next check-in says.
	interrupt("trn_user")
	d.work = nil
	d.advance(4 * time.Minute)
	if out := d.fire(); out != OutcomeCheckin {
		t.Fatalf("idle check-in after an interrupted user turn: %s", out)
	}
	if got := d.inputs[len(d.inputs)-1]; !strings.Contains(got, "<summary>Goal check-in: background work no longer running") ||
		!strings.Contains(got, "that work is no longer running (it finished or was stopped without reporting back). Continue toward the goal.") {
		t.Fatalf("check-in once the work is gone:\n%s", got)
	}
}

// Knowledge 16:17/16:42: CLAUDE_CODE_GOAL_CHECKIN_MINUTES of the
// session's environment is the first check-in threshold and wins over
// goals.checkin_interval; 0 turns check-ins off (Claude Code 2.1.337:
// (env ?? 30) * 60000).
func TestGoalCheckinMinutesFromTheEnvironment(t *testing.T) {
	d := newDeferHarness(t, Config{CheckinInterval: 10 * time.Minute})
	minutes, set := 3, true
	d.svc.deps.CheckinMinutes = func(string) (int, bool) { return minutes, set }
	d.set("y", 0)
	d.work = []Work{{ID: "p1", Kind: WorkShell, Text: "make test", StartedAt: d.now}}
	d.end("trn_1")
	d.advance(4 * time.Minute)
	if out := d.end("trn_2"); out != OutcomeCheckin {
		t.Fatalf("turn end past the 3 minutes of the environment: %s", out)
	}
	if got := d.armed(); got != 6*time.Minute {
		t.Fatalf("next threshold %s, want 6m", got)
	}
	if got := d.svc.checkinInterval("s"); got != 3*time.Minute {
		t.Fatalf("interval = %s", got)
	}
	minutes = 0
	if got := d.svc.checkinInterval("s"); got != 0 {
		t.Fatalf("0 minutes must turn check-ins off, got %s", got)
	}
	set = false
	if got := d.svc.checkinInterval("s"); got != 10*time.Minute {
		t.Fatalf("without the variable the configured interval applies, got %s", got)
	}
}
