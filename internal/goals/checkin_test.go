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
	d.answers = []string{`{"ok": true, "reason": "report.md written"}`}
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
	d.answers = []string{`{"ok": false, "reason": "not yet"}`}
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
	d.answers = []string{`{"ok": false, "reason": "not yet"}`}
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

// D354-49: an interrupt that stops a running turn also stops the pending
// check-in (Claude Code 2.1.354, live: none came in the minutes after Esc
// on the check-in's turn, where 2.1.353's came a minute later); the next
// turn that ends with the work still running arms it anew. The deferral
// run itself goes on.
func TestGoalInterruptStopsTheCheckin(t *testing.T) {
	d := newDeferHarness(t, Config{CheckinInterval: time.Minute})
	d.answers = []string{`{"ok": false, "reason": "not yet"}`}
	d.set("done.txt contains DONE", 0)
	d.work = []Work{{ID: "prc_1", Kind: WorkShell, Text: "sleep 600; echo DONE > done.txt", StartedAt: d.now}}
	if out := d.end("trn_1"); out != OutcomeDeferred || d.armed() == 0 {
		t.Fatalf("deferred: %s, timer %s", out, d.armed())
	}
	d.advance(time.Minute)
	if out := d.fire(); out != OutcomeCheckin {
		t.Fatalf("first idle check-in: %s", out)
	}
	if out := d.svc.OnTurnEnd(context.Background(), TurnEnd{SessionID: "ses_1", TurnID: "trn_checkin_1", Cancelled: true, Error: "cancelled"}); out != OutcomeInterrupted {
		t.Fatal(out)
	}
	if n := d.armed(); n != 0 {
		t.Fatalf("a timer of %s after the interrupt", n)
	}
	g, err := d.svc.Get(context.Background(), "ses_1")
	if err != nil || g.Deferred == nil || g.Deferred.NextCheckinAt != nil || g.Paused() {
		t.Fatalf("goal after the interrupt: %+v %v", g, err)
	}
	if out := d.end("trn_user"); out != OutcomeDeferred || d.armed() == 0 {
		t.Fatalf("the next turn's end: %s, timer %s", out, d.armed())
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

// restarted is a second service over d's stored goals, at d's clock and
// background work: the daemon after a restart.
func (d *deferHarness) restarted(t *testing.T, restore bool) *deferHarness {
	t.Helper()
	n := newDeferHarness(t, Config{})
	n.answers, n.now, n.work = d.answers, d.now, d.work
	d.store.mu.Lock()
	for id, g := range d.store.goals {
		n.store.goals[id] = g
	}
	d.store.mu.Unlock()
	if restore {
		for id := range n.store.goals {
			g, err := n.store.Get(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			n.svc.Restore(g)
		}
	}
	return n
}

// OWN-120: a goal's deferral and check-in state is stored with the goal
// and taken up again when the daemon starts: the run, the check-ins
// made (the doubling threshold) and the idle check-ins since the user's
// last message (the cap of three) are as they were, and the idle timer
// is armed for what is left. Before, a restart forgot them and no idle
// check-in came until the next turn ended.
func TestGoalDeferralSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	d := newDeferHarness(t, Config{})
	d.answers = []string{`{"ok": false, "reason": "not yet"}`}
	d.set("the build passes", 0)
	d.work = []Work{{ID: "sh_1", Kind: WorkShell, Text: "make", StartedAt: d.now}}
	if out := d.end("trn_1"); out != OutcomeDeferred {
		t.Fatalf("deferred: %s", out)
	}
	since := d.now
	stored, _ := d.store.Get(ctx, "ses_1")
	if st := stored.State; st == nil || !st.Since.Equal(since) || st.Checkins != 0 || !st.LastPass.Equal(since) || st.IdleCheckins != 0 {
		t.Fatalf("stored state after the deferred turn end: %+v", st)
	}
	d.advance(30 * time.Minute)
	if out := d.fire(); out != OutcomeCheckin {
		t.Fatalf("first idle check-in: %s", out)
	}
	stored, _ = d.store.Get(ctx, "ses_1")
	if st := stored.State; st == nil || !st.Since.Equal(d.now) || st.Checkins != 1 || st.IdleCheckins != 1 {
		t.Fatalf("stored state after the check-in: %+v", st)
	}
	d.advance(10 * time.Minute)

	// A daemon that forgets: no run, no timer, no check-in.
	lost := d.restarted(t, false)
	if g, _ := lost.svc.Get(ctx, "ses_1"); g.Deferred != nil || lost.armed() != 0 {
		t.Fatalf("without the stored state: deferred %+v, timer %s", g.Deferred, lost.armed())
	}
	if out := lost.fire(); out != OutcomeSkipped {
		t.Fatalf("check-in without the stored state: %s", out)
	}

	// The restarted daemon: the second check-in is due 60 min after the
	// first, 50 min from now.
	r := d.restarted(t, true)
	if got := r.armed(); got != 50*time.Minute {
		t.Fatalf("armed after the restart: %s, want 50m", got)
	}
	g, err := r.svc.Get(ctx, "ses_1")
	if err != nil || g.Deferred == nil || g.Deferred.Checkins != 1 || g.Deferred.IdleCheckins != 1 || g.Deferred.NextCheckinAt == nil ||
		!g.Deferred.NextCheckinAt.Equal(r.now.Add(50*time.Minute)) {
		t.Fatalf("goal after the restart: %+v, %v", g.Deferred, err)
	}
	r.advance(50 * time.Minute)
	if out := r.fire(); out != OutcomeCheckin {
		t.Fatalf("second idle check-in: %s", out)
	}
	if got := r.inputs[len(r.inputs)-1]; !strings.Contains(got, "evaluation has been deferred for 60 min because background work is still running") {
		t.Fatalf("second check-in text:\n%s", got)
	}
	if got := r.armed(); got != 120*time.Minute {
		t.Fatalf("third check-in armed after %s, want 120m", got)
	}

	// A check-in that came due while the daemon was down fires a minute
	// after it starts; the idle cap is kept across restarts.
	r.advance(5 * time.Hour)
	r2 := r.restarted(t, true)
	if got := r2.armed(); got != time.Minute {
		t.Fatalf("overdue check-in armed after %s, want 1m", got)
	}
	if out := r2.fire(); out != OutcomeCheckin {
		t.Fatalf("third idle check-in: %s", out)
	}
	if got := r2.inputs[len(r2.inputs)-1]; !strings.Contains(got, "idle check-ins paused until your next message") {
		t.Fatalf("third check-in does not name the cap:\n%s", got)
	}
	r2.advance(3 * time.Hour)
	r3 := r2.restarted(t, true)
	if out := r3.fire(); out != OutcomeSkipped || len(r3.inputs) != 0 {
		t.Fatalf("a capped goal checked in after a restart: %s", out)
	}

	// The user's message resets the cap, and that is stored; the run's
	// end is stored too (nothing is left to restore).
	if out := r3.svc.OnTurnEnd(ctx, TurnEnd{SessionID: "ses_1", TurnID: "trn_u", FinalText: "done", ByUser: true}); out != OutcomeDeferred && out != OutcomeCheckin {
		t.Fatalf("the user's turn end: %s", out)
	}
	stored, _ = r3.store.Get(ctx, "ses_1")
	if st := stored.State; st == nil || st.IdleCheckins != 0 || st.Since.IsZero() {
		t.Fatalf("stored state after the user's message: %+v", st)
	}
	r3.work = nil
	if out := r3.end("trn_9"); out != OutcomeContinued {
		t.Fatalf("the turn end with no work left: %s", out)
	}
	stored, _ = r3.store.Get(ctx, "ses_1")
	if stored.State != nil {
		t.Fatalf("stored state after the run: %+v", stored.State)
	}
	if r4 := r3.restarted(t, true); r4.armed() != 0 {
		t.Fatalf("a timer was armed for a goal with no deferral: %s", r4.armed())
	}
}

// A paused goal keeps its state across a restart but arms no check-in.
func TestGoalDeferralRestorePaused(t *testing.T) {
	d := newDeferHarness(t, Config{})
	d.set("the build passes", 0)
	d.work = []Work{{ID: "sh_1", Kind: WorkShell, Text: "make", StartedAt: d.now}}
	if out := d.end("trn_1"); out != OutcomeDeferred {
		t.Fatalf("deferred: %s", out)
	}
	if _, err := d.svc.Pause(context.Background(), "ses_1", "waiting on a review"); err != nil {
		t.Fatal(err)
	}
	r := d.restarted(t, true)
	g, err := r.svc.Get(context.Background(), "ses_1")
	if err != nil || g.Deferred == nil || g.PausedBy != PausedModel || r.armed() != 0 {
		t.Fatalf("paused goal after the restart: %+v, %v, timer %s", g, err, r.armed())
	}
}

// OWN-120: the streak of re-prompts after unevaluated turns is stored
// with the goal: after a restart the pending re-prompt fires when it
// was due, and the count goes on (the third failure after two retries
// is the last one, the fourth pauses the goal).
func TestGoalRepromptStreakSurvivesRestart(t *testing.T) {
	ctx := context.Background()
	d := newDeferHarness(t, Config{})
	d.svc.deps.Rand = func() float64 { return 0 }
	d.set("ship it", 0)
	if out := d.fail("trn_1", CodeOverloaded); out != OutcomeRetry {
		t.Fatalf("first failure: %s", out)
	}
	stored, _ := d.store.Get(ctx, "ses_1")
	if st := stored.State; st == nil || st.Retries != 1 || !st.RetryAt.Equal(d.now.Add(time.Minute)) || st.RetryCause == "" {
		t.Fatalf("stored streak: %+v", st)
	}
	d.advance(20 * time.Second)
	r := d.restarted(t, true)
	r.svc.deps.Rand = func() float64 { return 0 }
	if got := r.armed(); got != time.Minute {
		t.Fatalf("re-prompt armed after the restart: %s", got)
	}
	if out := r.svc.FireReprompt(ctx, "ses_1", stored.State.RetryCause); out != OutcomeCheckin {
		t.Fatalf("restored re-prompt: %s", out)
	}
	stored, _ = r.store.Get(ctx, "ses_1")
	if st := stored.State; st == nil || st.Retries != 1 || !st.RetryAt.IsZero() {
		t.Fatalf("stored streak after the re-prompt: %+v", st)
	}
	// The count goes on: 5 min, then 15 min, then the pause.
	if out := r.fail("trn_2", CodeOverloaded); out != OutcomeRetry || r.armed() != 5*time.Minute {
		t.Fatalf("second failure: %s, armed %s", out, r.armed())
	}
	r2 := r.restarted(t, true)
	r2.svc.deps.Rand = func() float64 { return 0 }
	r2.svc.FireReprompt(ctx, "ses_1", "x")
	if out := r2.fail("trn_3", CodeOverloaded); out != OutcomeRetry || r2.armed() != 15*time.Minute {
		t.Fatalf("third failure: %s, armed %s", out, r2.armed())
	}
	r3 := r2.restarted(t, true)
	r3.svc.FireReprompt(ctx, "ses_1", "x")
	if out := r3.fail("trn_4", CodeOverloaded); out != OutcomePaused {
		t.Fatalf("fourth failure: %s, want the pause", out)
	}
	// An evaluated turn ends the streak, and nothing of it stays stored.
	n := newDeferHarness(t, Config{})
	n.answers = []string{`{"ok": false, "reason": "not yet"}`}
	n.set("ship it", 0)
	n.fail("trn_1", CodeOverloaded)
	n.svc.FireReprompt(ctx, "ses_1", "x")
	n.end("trn_2")
	if stored, _ := n.store.Get(ctx, "ses_1"); stored.State != nil {
		t.Fatalf("state after an evaluated turn: %+v", stored.State)
	}
}
