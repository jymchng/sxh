package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"github.com/sxh-io/sxh/internal/scheduler"
	"github.com/sxh-io/sxh/internal/tools"
)

// ScheduleToolOptions are the optional hooks of the scheduling tools.
type ScheduleToolOptions struct {
	// BackgroundAgents counts the session's running background subagents.
	// While any runs, ScheduleWakeup is refused: each child's completion
	// notification starts the session's next turn by itself, and a
	// wake-up to check on them only adds turns (side-by-side 2026-12-03
	// row 11.3).
	BackgroundAgents func(ctx context.Context, sessionID string) int
	// Disabled reports a session whose scheduled tasks are off (Claude
	// Code's CLAUDE_CODE_DISABLE_CRON): CronCreate is not offered, and
	// CronList and CronDelete only while the session still has jobs.
	Disabled func(ctx context.Context, sessionID string) bool
	// Subagent reports a session that is not a main conversation (a
	// subagent or a teammate): ScheduleWakeup is refused there.
	Subagent func(ctx context.Context, sessionID string) bool
	// Owner is the session whose jobs a session's Cron tools manage: a
	// subagent's are its main conversation's (Claude Code keeps one list
	// for the session; only a teammate has its own).
	Owner func(ctx context.Context, sessionID string) string
}

// ScheduleTools returns the agent's scheduling tools for one session:
// ScheduleWakeup (the self-paced loop) and CronCreate, CronList and
// CronDelete (Claude Code's CronCreate, CronList and CronDelete; BG-22).
func ScheduleTools(svc *scheduler.Service, info SessionInfo, opts ScheduleToolOptions) []tools.Tool {
	if svc == nil {
		return nil
	}
	b := cronBase{svc: svc, sessionID: info.SessionID, disabled: opts.Disabled, owner: opts.Owner}
	wake := &scheduleWakeup{svc: svc, sessionID: info.SessionID, agents: opts.BackgroundAgents, disabled: opts.Disabled, subagent: opts.Subagent}
	if b.off(context.Background(), info.SessionID) {
		// Claude Code's LO() and _Jo(): no CronCreate; the other two
		// stay while there is a job to list or remove.
		if list, err := svc.List(context.Background(), b.session(context.Background()), false); err != nil || len(list) == 0 {
			return []tools.Tool{wake}
		}
		return []tools.Tool{wake, &cronList{b}, &cronDelete{b}}
	}
	return []tools.Tool{wake, &cronCreate{b}, &cronList{b}, &cronDelete{b}}
}

// callSession is the session of the call (the tool's own by default).
func callSession(ctx context.Context, own string) string {
	if cc, ok := tools.CallFrom(ctx); ok && cc.SessionID != "" {
		return cc.SessionID
	}
	return own
}

type scheduleWakeup struct {
	svc       *scheduler.Service
	sessionID string
	agents    func(ctx context.Context, sessionID string) int
	disabled  func(ctx context.Context, sessionID string) bool
	subagent  func(ctx context.Context, sessionID string) bool
}

// wakeupSubagent is Claude Code's refusal of ScheduleWakeup outside the
// main conversation (2.1.347 and later, S347-07).
const wakeupSubagent = "ScheduleWakeup refused: Only the main conversation can schedule a wakeup in this session. Nothing was scheduled. Put the delay and the prompt in your report."

// wakeupOff is Claude Code 2.1.346's result of ScheduleWakeup in a
// session whose scheduled tasks are off (CLAUDE_CODE_DISABLE_CRON): the
// tool stays offered and the call is an error (live probe).
const wakeupOff = "Scheduled tasks are turned off in this session, so no wakeup was scheduled. Reminders and timed check-ins aren't available here."

// minWakeup is the lower bound in use: minWakeupSeconds, lowered only by
// tests of the daemon (SetMinWakeupSecondsForTests).
var minWakeup = func() *atomic.Int64 {
	var v atomic.Int64
	v.Store(minWakeupSeconds)
	// The terminal end-to-end tests run a daemon binary whose wakeups
	// must fire within seconds.
	if n, err := strconv.ParseInt(os.Getenv("SXH_TEST_WAKEUP_MIN_SECONDS"), 10, 64); err == nil && n > 0 {
		v.Store(n)
	}
	return &v
}()

// SetMinWakeupSecondsForTests lowers the wakeup clamp so that a test
// daemon fires a wakeup within seconds. Never called outside tests.
func SetMinWakeupSecondsForTests(sec int64) { minWakeup.Store(sec) }

// Claude Code's bounds of delaySeconds ("The runtime clamps to [60,
// 3600]").
const (
	minWakeupSeconds = 60
	maxWakeupSeconds = 3600
)

// fallbackWakeupSeconds is Claude Code's "long fallback (1200s+)": while
// background subagents run, only a wake-up at least this far out is
// scheduled (a shorter one would only poll them).
const fallbackWakeupSeconds = 1200

func (t *scheduleWakeup) Definition() tools.Definition {
	return tools.Definition{
		Name:        "ScheduleWakeup",
		Description: ClaudeCodeDescription("ScheduleWakeup"),
		InputSchema: ClaudeCodeSchema("ScheduleWakeup"),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: "prompt",
	}
}

// wakeupFallback ends the result of a wakeup that belongs to no loop
// (Claude Code 2.1.354, D354-36).
const wakeupFallback = " If the wakeup is only a fallback for background work, cancel it with `stop: true` when that work finishes, before you report. Keep it if it's also for anything else, such as a reminder the user asked for."

// loopWakeup reports a wakeup that continues a dynamic loop, judged by
// its prompt as Claude Code 2.1.354 does (its outsideLoop; probes
// captures/cc-2.1.354/print/wakeup-texts.txt).
func loopWakeup(prompt string) bool {
	p := strings.TrimSpace(prompt)
	return p == "/loop" || strings.HasPrefix(p, "/loop ") || strings.HasPrefix(p, "/loop\n") || strings.HasPrefix(p, "<<autonomous-loop")
}

// wakeupEnd is the sentence that ends Claude Code's stop results.
const wakeupEnd = "If you armed a Monitor for this loop, TaskStop it now. Then write the loop's outcome for the user as ordinary visible response text \u2014 and end the turn."

func (t *scheduleWakeup) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		DelaySeconds *float64 `json:"delaySeconds"`
		Legacy       *float64 `json:"delay_seconds"` // sxh 0.1.34
		Reason       *string  `json:"reason"`
		Prompt       *string  `json:"prompt"`
		Stop         bool     `json:"stop"`
		Noop         *bool    `json:"noop"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	if a.DelaySeconds == nil {
		a.DelaySeconds = a.Legacy
	}
	sid := t.sessionID
	if cc, ok := tools.CallFrom(ctx); ok && cc.SessionID != "" {
		sid = cc.SessionID
	}
	if sid == "" {
		return tools.Result{Output: "ScheduleWakeup needs a session", IsError: true}, nil
	}
	if t.subagent != nil && t.subagent(ctx, sid) {
		return tools.Result{Output: wakeupSubagent, IsError: true, Data: map[string]any{"reason": "not_main_conversation"}}, nil
	}
	if a.Stop {
		cancelled, err := t.svc.CancelWakeups(ctx, sid)
		if err != nil {
			return tools.Result{Output: "could not stop the loop: " + err.Error(), IsError: true}, nil
		}
		// The camelCase keys are Claude Code's output fields.
		data := map[string]any{"stopped": true, "cancelled_wakeups": len(cancelled),
			"scheduledFor": int64(0), "clampedDelaySeconds": int64(0), "wasClamped": false, "cancelledWakeups": len(cancelled), "outsideLoop": false}
		if len(cancelled) == 0 {
			return tools.Result{Output: "Loop stopped \u2014 any dynamic loop in this session is ended; there was no pending wakeup to cancel. " +
				"If you are running a fixed-interval /loop (a recurring cron), it is NOT stopped by this call \u2014 cancel it with CronDelete. " + wakeupEnd, Data: data}, nil
		}
		outside := true
		for _, sch := range cancelled {
			outside = outside && !loopWakeup(sch.Prompt)
		}
		if data["outsideLoop"] = outside; outside {
			return tools.Result{Output: "Cancelled the pending wakeup.", Data: data}, nil
		}
		return tools.Result{Output: fmt.Sprintf("Loop stopped \u2014 cancelled %d pending wakeup(s); no further dynamic-loop wakeups scheduled. %s", len(cancelled), wakeupEnd), Data: data}, nil
	}
	if a.DelaySeconds == nil || (a.Reason == nil && a.Legacy == nil) {
		return tools.Result{Output: "`delaySeconds` and `reason` are required when `stop` is not true.", IsError: true}, nil
	}
	if a.Prompt == nil || strings.TrimSpace(*a.Prompt) == "" {
		return tools.Result{Output: "`prompt` is required when `stop` is not true.", IsError: true}, nil
	}
	if t.disabled != nil && t.disabled(ctx, sid) {
		return tools.Result{Output: wakeupOff, IsError: true, Data: map[string]any{"reason": "scheduled_tasks_off"}}, nil
	}
	requested := int64(*a.DelaySeconds + 0.5)
	delay := min(max(requested, minWakeup.Load()), maxWakeupSeconds)
	clamped := delay != requested
	if t.agents != nil && delay < fallbackWakeupSeconds {
		if n := t.agents(ctx, sid); n > 0 {
			return tools.Result{Output: fmt.Sprintf("Not scheduled: %d background subagent(s) you started are still running. "+
				"You will be notified automatically when each one finishes, and that notification starts your next turn. "+
				"A short-interval wakeup would only poll them; schedule a long fallback (1200s+) if the loop must survive work that hangs. "+
				"Do not poll them; end your turn now (or continue other work).", n), IsError: true,
				Data: map[string]any{"reason": "background_agents_running", "running": n}}, nil
		}
	}
	// A new wake-up replaces the pending one (one dynamic loop per
	// session).
	if _, err := t.svc.CancelWakeups(ctx, sid); err != nil {
		return tools.Result{Output: "could not schedule the wake-up: " + err.Error(), IsError: true}, nil
	}
	wait := time.Duration(delay) * time.Second
	if minWakeup.Load() == minWakeupSeconds {
		now := time.Now()
		wait = wakeupAt(now, wait).Sub(now) + time.Millisecond // not a moment before it
	}
	sch, err := t.svc.Wakeup(ctx, sid, wait, *a.Prompt)
	if err != nil {
		return tools.Result{Output: "could not schedule the wake-up: " + err.Error(), IsError: true}, nil
	}
	at := time.Now().Add(time.Duration(delay) * time.Second)
	if sch.NextRunAt != nil {
		at = sch.NextRunAt.Truncate(time.Second)
	}
	note := ""
	if clamped {
		note = fmt.Sprintf(" (clamped to %ds from your requested value)", delay)
	}
	in := int64(time.Until(at).Round(time.Second) / time.Second)
	if in < 0 {
		in = 0
	}
	data := map[string]any{"schedule_id": sch.ID, "next_run_at": at.UTC().Format(time.RFC3339), "clamped_delay_seconds": delay, "was_clamped": clamped,
		// Claude Code's output fields: when it fires (Unix milliseconds),
		// the delay in use, and whether the requested one was changed.
		"scheduledFor": at.UnixMilli(), "clampedDelaySeconds": delay, "wasClamped": clamped,
		"outsideLoop": !loopWakeup(*a.Prompt)}
	if a.Reason != nil {
		data["reason"] = *a.Reason
	}
	if a.Noop != nil {
		data["noop"] = *a.Noop
	}
	fallback := ""
	if !loopWakeup(*a.Prompt) {
		fallback = wakeupFallback
	}
	return tools.Result{
		Output: fmt.Sprintf("Next wakeup scheduled for %s (in %ds)%s. If you owe the user a status update this tick, write it now as ordinary response text; "+
			"then end the turn \u2014 the harness re-invokes you when the wakeup fires or a task-notification arrives.%s", at.Local().Format("15:04:05"), in, note, fallback),
		Data: data,
	}, nil
}

// wakeupAt is when a wake-up asked for in delay fires: at a whole
// minute, the next one, but early enough to find the prompt cache warm
// (5 minutes for a short delay, an hour for any) when that still leaves
// a minute (Claude Code 2.1.354, live; bundle 2.1.337 `P`: jla,
// cacheLeadMs 15000).
func wakeupAt(now time.Time, delay time.Duration) time.Time {
	const lead = 15 * time.Second
	at := now.Add(delay).Truncate(time.Minute)
	if at.Before(now.Add(delay)) {
		at = at.Add(time.Minute)
	}
	limit := now.Add(time.Hour - lead)
	if delay <= 5*time.Minute {
		limit = now.Add(5*time.Minute - lead)
	}
	for at.After(limit) && !at.Add(-time.Minute).Before(now.Add(minWakeupSeconds*time.Second)) {
		at = at.Add(-time.Minute)
	}
	return at
}
