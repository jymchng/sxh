package goals

import (
	"context"
	"fmt"
	"math"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
)

// Deferred evaluation and goal check-ins (Claude Code 2.1.336, bundle:
// the goal check-in module — mLl, KLo, z, w, P, T — and the turn-end
// pass of the main query loop; docs/cc-parity/goal-deferral.md).
//
// When a turn ends while the session still has background work running
// (background subagents, background shells, command monitors), the goal
// is NOT evaluated: its evaluation is deferred, because the work will
// report back and the agent cannot finish before it does. A deferral run
// starts at the first deferred turn end. While it lasts:
//
//   - every later turn end with work still running is deferred too; once
//     the run has lasted the check-in interval (30 min, doubling after
//     each check-in up to 4×: 30, 60, 120, 120 … min) the turn end
//     injects a "Goal check-in" continuation (trigger "turn_end");
//   - while the session is idle a timer fires at the same thresholds and
//     injects the check-in as a task notification (trigger
//     "idle_timer"), at most three times in a row: the third says that
//     idle check-ins stop until the user's next message;
//   - the first turn end with no background work left clears the run
//     and evaluates the goal as usual (normally the turn a task
//     notification started when the work reported back). Work that ended
//     without reporting back is caught by the timer: its check-in says
//     the work is no longer running and asks the agent to continue.

// WorkKind labels of background work (Claude Code's sHn).
const (
	WorkSubagent = "subagent"
	WorkShell    = "shell"
	WorkMonitor  = "monitor"
)

// Work is one running piece of a session's background work.
type Work struct {
	ID   string
	Kind string // WorkSubagent, WorkShell or WorkMonitor
	// Text is the subagent's or monitor's description, or a shell's
	// command.
	Text      string
	StartedAt time.Time
}

// Check-in triggers (goal.checkin "trigger").
const (
	CheckinTurnEnd   = "turn_end"
	CheckinIdleTimer = "idle_timer"
)

// Event types of the deferral.
const (
	EventDeferred = "goal.deferred"
	EventCheckin  = "goal.checkin"
)

// KindGoalCheckin is the trigger of a check-in input.
const KindGoalCheckin = "goal_checkin"

// MetaCheckin carries the check-in trigger on its input.
const MetaCheckin = "checkin"

const (
	// DefaultCheckinInterval is Claude Code's check-in interval (Q = 30
	// min, CLAUDE_CODE_GOAL_CHECKIN_MINUTES).
	DefaultCheckinInterval = 30 * time.Minute
	checkinRetry           = time.Minute // b: the timer's floor and busy retry
	checkinBackoffCap      = 2           // j: the interval doubles at most twice
	idleCheckinCap         = 3           // B: idle check-ins before the timer stops
	checkinLineWidth       = 120         // X
	maxTimer               = time.Duration(math.MaxInt32) * time.Millisecond
)

// The cap texts (Claude Code's H and K).
const (
	idleCapSummary = " · idle check-ins paused until your next message"
	idleCapBody    = " sxh won't wake this session for another check-in until the user sends a message, so say clearly where things stand."
)

// deferral is a session's deferral state (Claude Code keeps it on its
// activeGoal). Its counters are stored with the goal (DeferralState) and
// read back when the daemon starts (Restore): a restart keeps the run,
// its check-in count and the idle cap, and arms the idle timer again.
type deferral struct {
	setAt     time.Time // identity of the goal it belongs to
	condition string
	since     time.Time // zero: no deferral run
	checkins  int       // check-ins of the current run
	lastPass  time.Time // last deferred turn end or check-in
	idle      int       // idle check-ins since the user's last message
	stop      func()    // pending idle timer
}

// DeferralState is the part of a goal's deferral state that is stored
// with the goal (Goal.State).
type DeferralState struct {
	// Since is the start of the current deferral period; zero when no
	// run is open (the idle count alone is then kept).
	Since    time.Time `json:"since,omitempty"`
	Checkins int       `json:"checkins,omitempty"`
	// LastPass is the last deferred turn end or check-in.
	LastPass time.Time `json:"last_pass,omitempty"`
	// IdleCheckins counts the idle check-ins since the user's last
	// message (the cap of three).
	IdleCheckins int `json:"idle_checkins,omitempty"`
	// Retries counts the re-prompts of the current streak of
	// unevaluated turns (interruption.go). RetryAt is when the pending
	// re-prompt is due (zero: none is pending) and RetryCause its cause
	// sentence.
	Retries    int       `json:"retries,omitempty"`
	RetryAt    time.Time `json:"retry_at,omitempty"`
	RetryCause string    `json:"retry_cause,omitempty"`
}

// stateStore is the service's store: every Put carries the goal's
// deferral state as the service holds it.
type stateStore struct {
	Store
	s *Service
}

func (st stateStore) Put(ctx context.Context, g *Goal, evs ...Event) error {
	g.State = st.s.stateOf(g)
	return st.Store.Put(ctx, g, evs...)
}

// stateOf is the goal's deferral state to store; nil when there is
// nothing to keep.
func (s *Service) stateOf(g *Goal) *DeferralState {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out DeferralState
	if d := s.deferrals[g.SessionID]; d != nil && d.setAt.Equal(g.SetAt) && d.condition == g.Condition && (!d.since.IsZero() || d.idle != 0) {
		out = DeferralState{Since: d.since, Checkins: d.checkins, LastPass: d.lastPass, IdleCheckins: d.idle}
	}
	if st := s.streaks[g.SessionID]; st != nil && st.setAt.Equal(g.SetAt) {
		out.Retries = st.retries
		if st.stop != nil {
			out.RetryAt, out.RetryCause = st.at, st.cause
		}
	}
	if out.Since.IsZero() && out.IdleCheckins == 0 && out.Retries == 0 && out.RetryAt.IsZero() {
		return nil
	}
	return &out
}

func sameState(a, b *DeferralState) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Since.Equal(b.Since) && a.Checkins == b.Checkins && a.LastPass.Equal(b.LastPass) && a.IdleCheckins == b.IdleCheckins &&
		a.Retries == b.Retries && a.RetryAt.Equal(b.RetryAt) && a.RetryCause == b.RetryCause
}

// saveState stores the goal's deferral state when it differs from what
// g was last read or written with (a pass that changed it and recorded
// nothing else). A goal that is gone is left alone.
func (s *Service) saveState(ctx context.Context, g *Goal) {
	if sameState(g.State, s.stateOf(g)) {
		return
	}
	cur, err := s.deps.Store.Get(ctx, g.SessionID)
	if err != nil || !cur.SetAt.Equal(g.SetAt) || cur.Condition != g.Condition {
		return
	}
	if err := s.deps.Store.Put(ctx, cur); err != nil {
		s.log.Warn("goals: record deferral state", "session", g.SessionID, "err", err)
		return
	}
	g.State = cur.State
}

// Restore takes up a stored goal's deferral state after a daemon start,
// and its streak of re-prompts (the count, and the pending re-prompt):
// the run, its check-ins and the idle cap are as they were, and the
// idle check-in is armed for what is left of its threshold (at least a
// minute ahead; one that came due while the daemon was down fires
// then). A goal with no stored state, or one the service already
// tracks, is left alone.
func (s *Service) Restore(g *Goal) {
	if g == nil || g.State == nil {
		return
	}
	st := g.State
	s.mu.Lock()
	armIdle := false
	if s.deferrals[g.SessionID] == nil && (!st.Since.IsZero() || st.IdleCheckins != 0) {
		s.deferrals[g.SessionID] = &deferral{setAt: g.SetAt, condition: g.Condition,
			since: st.Since, checkins: st.Checkins, lastPass: st.LastPass, idle: st.IdleCheckins}
		armIdle = true
	}
	armRetry := false
	if s.streaks[g.SessionID] == nil && (st.Retries != 0 || !st.RetryAt.IsZero()) {
		s.streaks[g.SessionID] = &streak{setAt: g.SetAt, retries: st.Retries}
		armRetry = !st.RetryAt.IsZero()
	}
	s.mu.Unlock()
	if g.Paused() {
		return
	}
	if armIdle {
		s.armTimer(g)
	}
	if armRetry {
		// The re-prompt fires when it was due; one that came due while
		// the daemon was down fires a minute after the start.
		s.armRepromptAt(g, st.RetryCause, st.RetryAt, max(st.RetryAt.Sub(s.now()), restoreRepromptFloor))
	}
}

// restoreRepromptFloor is the least wait of a re-prompt restored after
// a daemon start.
const restoreRepromptFloor = time.Minute

// Deferred is a goal's deferral state as clients see it (Goal.Deferred,
// filled by Service.Get; not stored).
type Deferred struct {
	// Since is the start of the current deferral period (the run's
	// start, or its last check-in).
	Since        time.Time `json:"since"`
	Checkins     int       `json:"checkins"`
	IdleCheckins int       `json:"idle_checkins"`
	// NextCheckinAt is when the idle timer fires next; nil when none is
	// armed.
	NextCheckinAt *time.Time `json:"next_checkin_at,omitempty"`
}

// checkinInterval is the first check-in threshold of a session (0 =
// check-ins off). CLAUDE_CODE_GOAL_CHECKIN_MINUTES in the session's
// environment (Deps.CheckinMinutes; 0 to 10080 minutes, 0 turns
// check-ins off) wins over goals.checkin_interval, as Claude Code
// 2.1.337 reads it before its own default of 30 minutes.
func (s *Service) checkinInterval(sessionID string) time.Duration {
	if s.deps.CheckinMinutes != nil {
		if m, ok := s.deps.CheckinMinutes(sessionID); ok {
			return time.Duration(m) * time.Minute
		}
	}
	if s.cfg.CheckinInterval < 0 {
		return 0
	}
	return s.cfg.CheckinInterval
}

// threshold is T: the interval doubled per check-in, at most twice.
func threshold(interval time.Duration, checkins int) time.Duration {
	return interval << min(checkins, checkinBackoffCap)
}

func (s *Service) deferralOf(g *Goal) *deferral {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.deferrals[g.SessionID]
	if d == nil || !d.setAt.Equal(g.SetAt) || d.condition != g.Condition {
		if d != nil && d.stop != nil {
			d.stop()
		}
		d = &deferral{setAt: g.SetAt, condition: g.Condition}
		s.deferrals[g.SessionID] = d
	}
	return d
}

// dropDeferral forgets a session's deferral state and its timer (the
// goal was cleared, replaced or achieved).
func (s *Service) dropDeferral(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.deferrals[sessionID]; d != nil {
		if d.stop != nil {
			d.stop()
		}
		delete(s.deferrals, sessionID)
	}
	if st := s.streaks[sessionID]; st != nil {
		if st.stop != nil {
			st.stop()
		}
		delete(s.streaks, sessionID)
	}
}

// deferredOf returns the session goal's deferral state; nil when its
// evaluation is not deferred.
func (s *Service) deferredOf(g *Goal) *Deferred {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.deferrals[g.SessionID]
	if d == nil || d.since.IsZero() || !d.setAt.Equal(g.SetAt) || d.condition != g.Condition {
		return nil
	}
	out := &Deferred{Since: d.since, Checkins: d.checkins, IdleCheckins: d.idle}
	if at, ok := s.nextAt[g.SessionID]; ok {
		out.NextCheckinAt = &at
	}
	return out
}

// stopTimer cancels a pending idle check-in (Claude Code's zLo, run at
// every turn end of the session).
func (s *Service) stopTimer(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.deferrals[sessionID]; d != nil && d.stop != nil {
		d.stop()
		d.stop = nil
	}
	delete(s.nextAt, sessionID)
}

// newRun is P: a deferral run starts at the first deferred pass, and
// again when every running item started after the last pass and that
// pass is older than the interval (the earlier work ended unreported and
// newer work replaced it).
func newRun(d *deferral, work []Work, now time.Time, interval time.Duration) bool {
	if d.since.IsZero() {
		return true
	}
	if d.lastPass.IsZero() || len(work) == 0 {
		return false
	}
	oldest := work[0].StartedAt
	for _, w := range work[1:] {
		if w.StartedAt.Before(oldest) {
			oldest = w.StartedAt
		}
	}
	return oldest.After(d.lastPass) && now.Sub(d.lastPass) > interval
}

// deferTurnEnd is the turn-end pass of a goal whose session still runs
// background work (mLl): no evaluation; a check-in when the run has
// lasted its threshold. Called with the session lock held.
func (s *Service) deferTurnEnd(ctx context.Context, g *Goal, end TurnEnd, work []Work) Outcome {
	now := s.now()
	d := s.deferralOf(g)
	interval := s.checkinInterval(g.SessionID)
	payload := map[string]any{
		"session_id": g.SessionID, "turn_id": end.TurnID, "condition": g.Condition, "work": workPayload(work),
	}
	if interval == 0 || g.Paused() {
		s.putEvents(ctx, g, Event{Type: EventDeferred, Payload: payload})
		return OutcomeDeferred
	}
	s.mu.Lock()
	if newRun(d, work, now, interval) {
		d.since, d.checkins = now, 0
	}
	elapsed := now.Sub(d.since)
	due := elapsed >= threshold(interval, d.checkins)
	if due {
		d.since, d.checkins = now, d.checkins+1
	}
	d.lastPass = now
	since, checkins, idle := d.since, d.checkins, d.idle
	s.mu.Unlock()
	payload["deferred_since"] = since.Format(time.RFC3339Nano)
	if !due {
		s.putEvents(ctx, g, Event{Type: EventDeferred, Payload: payload})
		s.armTimer(g)
		return OutcomeDeferred
	}
	_, body := checkinText(g.Condition, elapsed, work)
	turnID, err := s.deps.Enqueue(ctx, g.SessionID, body, SourceSystem,
		map[string]string{MetaKind: KindGoalCheckin, MetaCheckin: CheckinTurnEnd})
	if err != nil {
		s.log.Warn("goals: check-in not delivered", "session", g.SessionID, "err", err)
	} else {
		g.PendingTurnID = turnID
	}
	s.putEvents(ctx, g, Event{Type: EventDeferred, Payload: payload},
		checkinEvent(g, CheckinTurnEnd, turnID, elapsed, checkins, idle, false, work))
	s.armTimer(g)
	return OutcomeCheckin
}

// endDeferral closes a deferral run at a turn end with no background
// work left; the goal is then evaluated as usual. The idle check-in
// count stays until the user's next message.
func (s *Service) endDeferral(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.deferrals[sessionID]; d != nil {
		d.since, d.checkins, d.lastPass = time.Time{}, 0, time.Time{}
	}
}

// userMessage resets the idle check-in cap (Claude Code's qLo on a
// prompt the user typed).
func (s *Service) userMessage(sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if d := s.deferrals[sessionID]; d != nil {
		d.idle = 0
	}
}

// armTimer is KLo: (re)arm the idle check-in for the current threshold,
// at least a minute ahead; with the idle cap reached it only re-arms.
func (s *Service) armTimer(g *Goal) {
	interval := s.checkinInterval(g.SessionID)
	s.mu.Lock()
	d := s.deferrals[g.SessionID]
	if d == nil || interval == 0 || d.since.IsZero() {
		s.mu.Unlock()
		return
	}
	left := threshold(interval, d.checkins)
	if d.idle < idleCheckinCap {
		left -= s.now().Sub(d.since)
	}
	s.mu.Unlock()
	s.armAfter(g, min(maxTimer, max(checkinRetry, left)))
}

func (s *Service) armAfter(g *Goal, delay time.Duration) {
	s.mu.Lock()
	defer s.mu.Unlock()
	d := s.deferrals[g.SessionID]
	if d == nil {
		return
	}
	if d.stop != nil {
		d.stop()
	}
	sessionID, setAt, cond := g.SessionID, g.SetAt, g.Condition
	d.stop = s.deps.AfterFunc(delay, func() {
		s.deps.Go(func(ctx context.Context) { s.fireCheckin(ctx, sessionID, setAt, cond) })
	})
	s.nextAt[sessionID] = s.now().Add(delay)
}

// FireCheckin runs the session's idle check-in now (tests and
// diagnostics; the timer calls it).
func (s *Service) FireCheckin(ctx context.Context, sessionID string) Outcome {
	g, err := s.deps.Store.Get(ctx, sessionID)
	if err != nil {
		return OutcomeNoGoal
	}
	return s.fireCheckin(ctx, sessionID, g.SetAt, g.Condition)
}

// fireCheckin is z: the idle timer of a deferred goal.
func (s *Service) fireCheckin(ctx context.Context, sessionID string, setAt time.Time, cond string) Outcome {
	defer s.lock(sessionID)()
	s.mu.Lock()
	delete(s.nextAt, sessionID)
	if d := s.deferrals[sessionID]; d != nil {
		d.stop = nil
	}
	s.mu.Unlock()
	g, err := s.deps.Store.Get(ctx, sessionID)
	if err != nil || !g.SetAt.Equal(setAt) || g.Condition != cond || g.Paused() {
		return OutcomeNoGoal
	}
	defer s.saveState(ctx, g)
	interval := s.checkinInterval(g.SessionID)
	s.mu.Lock()
	d := s.deferrals[sessionID]
	if d == nil || d.since.IsZero() || interval == 0 {
		s.mu.Unlock()
		return OutcomeSkipped
	}
	capped := d.idle >= idleCheckinCap
	s.mu.Unlock()
	if capped {
		s.log.Debug("goals: idle check-in cap reached; timer re-armed only", "session", sessionID)
		s.armTimer(g)
		return OutcomeSkipped
	}
	// A turn running or waiting will end with a turn-end pass of its
	// own: try again in a minute.
	if s.deps.SessionBusy != nil && s.deps.SessionBusy(ctx, sessionID) {
		s.armAfter(g, checkinRetry)
		return OutcomeSkipped
	}
	var work []Work
	if s.deps.BackgroundWork != nil {
		if work, err = s.deps.BackgroundWork(ctx, sessionID); err != nil {
			s.log.Warn("goals: background work", "session", sessionID, "err", err)
			s.armAfter(g, checkinRetry)
			return OutcomeSkipped
		}
	}
	now := s.now()
	s.mu.Lock()
	if newRun(d, work, now, interval) {
		d.since, d.checkins, d.lastPass = now, 0, now
		s.mu.Unlock()
		s.armTimer(g)
		return OutcomeSkipped
	}
	elapsed := now.Sub(d.since)
	d.since, d.checkins, d.lastPass, d.idle = now, d.checkins+1, now, d.idle+1
	checkins, idle := d.checkins, d.idle
	s.mu.Unlock()
	capReached := idle >= idleCheckinCap
	summary, body := checkinText(g.Condition, elapsed, work)
	if capReached {
		summary, body = summary+idleCapSummary, body+idleCapBody
	}
	turnID, err := s.deps.Enqueue(ctx, sessionID, CheckinNotification(summary, body), SourceSystem,
		map[string]string{MetaKind: KindGoalCheckin, MetaCheckin: CheckinIdleTimer})
	if err != nil {
		s.log.Warn("goals: idle check-in not delivered", "session", sessionID, "err", err)
	} else {
		g.PendingTurnID = turnID
	}
	s.putEvents(ctx, g, checkinEvent(g, CheckinIdleTimer, turnID, elapsed, checkins, idle, capReached, work))
	s.log.Debug(fmt.Sprintf("[goal] check-in injected (%s) after %ds deferred", CheckinIdleTimer, int(elapsed.Round(time.Second)/time.Second)), "session", sessionID)
	s.armTimer(g)
	return OutcomeCheckin
}

func (s *Service) putEvents(ctx context.Context, g *Goal, evs ...Event) {
	g.UpdatedAt = s.now()
	if err := s.deps.Store.Put(ctx, g, evs...); err != nil {
		s.log.Warn("goals: record deferral", "session", g.SessionID, "err", err)
	}
}

func checkinEvent(g *Goal, trigger, turnID string, elapsed time.Duration, checkins, idle int, capReached bool, work []Work) Event {
	p := map[string]any{
		"session_id": g.SessionID, "condition": g.Condition, "trigger": trigger,
		"deferred_ms": elapsed.Milliseconds(), "checkins": checkins, "idle_checkins": idle,
		"work": workPayload(work),
	}
	if turnID != "" {
		p["turn_id"] = turnID
	}
	if capReached {
		p["idle_cap_reached"] = true
	}
	return Event{Type: EventCheckin, Payload: p}
}

func workPayload(work []Work) []map[string]any {
	out := make([]map[string]any, 0, len(work))
	for _, w := range work {
		out = append(out, map[string]any{"id": w.ID, "kind": w.Kind, "text": w.Text})
	}
	return out
}

// SortWork orders background work by start time (Claude Code lists its
// task registry in launch order).
func SortWork(work []Work) {
	sort.SliceStable(work, func(i, j int) bool { return work[i].StartedAt.Before(work[j].StartedAt) })
}

// checkinText is w: the check-in's summary and body. The body starts
// "Goal check-in: «<condition>» is still active".
func checkinText(condition string, elapsed time.Duration, work []Work) (summary, body string) {
	mins := max(1, int(math.Round(float64(elapsed)/float64(time.Minute))))
	head := "Goal check-in: «" + xmlEscape(sanitize(condition)) + "»"
	if len(work) == 0 {
		return "Goal check-in: background work no longer running",
			fmt.Sprintf("%s is still active. Its evaluation was deferred for %d min while background work ran, and that work is no longer running (it finished or was stopped without reporting back). Continue toward the goal.", head, mins)
	}
	lines := make([]string, 0, len(work))
	for _, w := range work {
		lines = append(lines, xmlEscape(cutChars(fmt.Sprintf("- %s · %s · %s", w.ID, w.Kind, sanitize(w.Text)), checkinLineWidth)))
	}
	return "Goal check-in: background work still running",
		fmt.Sprintf("%s is still active, and evaluation has been deferred for %d min because background work is still running:\n%s\nCheck on their progress (e.g. read their output). If they are progressing, say so briefly and keep waiting; if they are stuck or no longer needed, fix or stop them and continue toward the goal.", head, mins, strings.Join(lines, "\n"))
}

var nestedNotification = regexp.MustCompile(`(?i)<(task-notification\b)`)

// CheckinNotification is the idle check-in input: Claude Code's
// task-notification with only a summary, followed by the body in a
// system reminder (aro → qi, Ti).
func CheckinNotification(summary, body string) string {
	trailing := nestedNotification.ReplaceAllString("\n<system-reminder>\n"+body+"\n</system-reminder>", "&lt;$1")
	return "<task-notification>\n<summary>" + xmlEscape(summary) + "</summary>\n</task-notification>" + trailing
}

func xmlEscape(s string) string {
	return strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(s)
}

// sanitize drops control characters other than line breaks and tabs.
func sanitize(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '\n' || r == '\t' {
			return r
		}
		if r < 0x20 || (r >= 0x7f && r <= 0x9f) {
			return -1
		}
		return r
	}, s)
}

// cutChars is Bc: a text past n characters is cut to n and marked
// "… [+N chars]".
func cutChars(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n]) + fmt.Sprintf("… [+%d chars]", len(r)-n)
}
