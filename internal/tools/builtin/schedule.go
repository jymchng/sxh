package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/scheduler"
	"github.com/sxh-io/sxh/internal/tools"
)

// ScheduleToolOptions are the optional hooks of the scheduling tools.
type ScheduleToolOptions struct {
	// BackgroundAgents counts the session's running background subagents.
	// While any runs, schedule_wakeup is refused: each child's completion
	// notification starts the session's next turn by itself, and a
	// wake-up to check on them only adds turns (side-by-side 2026-12-03
	// row 11.3).
	BackgroundAgents func(ctx context.Context, sessionID string) int
}

// ScheduleTools returns the agent's scheduling tools for one session:
// schedule_wakeup (the self-paced loop) and the recurring-schedule tools
// schedule_create, schedule_list and schedule_delete (Claude Code's
// CronCreate, CronList and CronDelete; BG-22).
func ScheduleTools(svc *scheduler.Service, info SessionInfo, opts ScheduleToolOptions) []tools.Tool {
	if svc == nil {
		return nil
	}
	return []tools.Tool{
		&scheduleWakeup{svc: svc, sessionID: info.SessionID, agents: opts.BackgroundAgents},
		&scheduleCreate{svc: svc, sessionID: info.SessionID},
		&scheduleList{svc: svc, sessionID: info.SessionID},
		&scheduleDelete{svc: svc, sessionID: info.SessionID},
	}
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
}

// maxWakeupSeconds bounds delay_seconds in the schema; the scheduler
// enforces its configured maximum (schedules.max_wakeup).
const maxWakeupSeconds = 24 * 60 * 60

func (t *scheduleWakeup) Definition() tools.Definition {
	return tools.Definition{
		Name: "schedule_wakeup",
		Description: "Schedule your own next turn: after delay_seconds the prompt comes back to you as an automatic turn in this session. " +
			"Use it to pace a loop yourself (check again later) instead of waiting or polling. One call schedules one wake-up. " +
			"Do not use it to wait for subagents you started: their completion notifications start your next turn by themselves.",
		InputSchema: schema(fmt.Sprintf(`{"delay_seconds":{"type":"integer","minimum":1,"maximum":%d},"prompt":{"type":"string","description":"What to do when you wake up."}}`, maxWakeupSeconds)),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: "prompt",
	}
}

func (t *scheduleWakeup) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		DelaySeconds int64  `json:"delay_seconds"`
		Prompt       string `json:"prompt"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	sid := t.sessionID
	if cc, ok := tools.CallFrom(ctx); ok && cc.SessionID != "" {
		sid = cc.SessionID
	}
	switch {
	case sid == "":
		return tools.Result{Output: "schedule_wakeup needs a session", IsError: true}, nil
	case a.DelaySeconds < 1 || a.DelaySeconds > maxWakeupSeconds:
		return tools.Result{Output: fmt.Sprintf("delay_seconds must be between 1 and %d", maxWakeupSeconds), IsError: true}, nil
	case strings.TrimSpace(a.Prompt) == "":
		return tools.Result{Output: "prompt is required", IsError: true}, nil
	}
	if t.agents != nil {
		if n := t.agents(ctx, sid); n > 0 {
			return tools.Result{Output: fmt.Sprintf("Not scheduled: %d background subagent(s) you started are still running. "+
				"You will be notified automatically when each one finishes, and that notification starts your next turn. "+
				"Do not poll them; end your turn now (or continue other work).", n), IsError: true,
				Data: map[string]any{"reason": "background_agents_running", "running": n}}, nil
		}
	}
	sch, err := t.svc.Wakeup(ctx, sid, time.Duration(a.DelaySeconds)*time.Second, a.Prompt)
	if err != nil {
		return tools.Result{Output: "could not schedule the wake-up: " + err.Error(), IsError: true}, nil
	}
	due := ""
	if sch.NextRunAt != nil {
		due = sch.NextRunAt.Format(time.RFC3339)
	}
	return tools.Result{
		Output: fmt.Sprintf("Wake-up %s scheduled for %s (in %s). End your turn now; the prompt will come back to you then.", sch.ID, due, time.Duration(a.DelaySeconds)*time.Second),
		Data:   map[string]any{"schedule_id": sch.ID, "next_run_at": due},
	}, nil
}

// ---- recurring schedules (BG-22) ----

type scheduleCreate struct {
	svc       *scheduler.Service
	sessionID string
}

func (t *scheduleCreate) Definition() tools.Definition {
	return tools.Definition{
		Name: "schedule_create",
		Description: "Schedule a prompt to run in this session on a recurring schedule, as /loop does: give a 5-field cron expression " +
			"(minute hour day-of-month month day-of-week, daemon local time) or interval_seconds. Each run comes back to you as an automatic turn. " +
			"Set run_now to also run it once right away. Recurring schedules expire after 30 days unless deleted earlier. " +
			"Use it only when the user asks for something to happen repeatedly; for a single later check use schedule_wakeup, " +
			"and never to wait for subagents you started (their notifications start your next turn by themselves).",
		InputSchema: schema(`{"prompt":{"type":"string","description":"What to do on each run."},` +
			`"cron":{"type":"string","description":"5-field cron expression, e.g. */5 * * * *"},` +
			`"interval_seconds":{"type":"integer","minimum":1,"description":"Run every N seconds (instead of cron)."},` +
			`"run_now":{"type":"boolean","description":"Also run it once now."}}`),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: "prompt",
	}
}

func (t *scheduleCreate) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Prompt          string `json:"prompt"`
		Cron            string `json:"cron"`
		IntervalSeconds int64  `json:"interval_seconds"`
		RunNow          bool   `json:"run_now"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	sid := callSession(ctx, t.sessionID)
	if sid == "" {
		return tools.Result{Output: "schedule_create needs a session", IsError: true}, nil
	}
	if (a.Cron == "") == (a.IntervalSeconds == 0) {
		return tools.Result{Output: "give exactly one of cron and interval_seconds", IsError: true}, nil
	}
	sch, err := t.svc.Create(ctx, scheduler.CreateSpec{
		SessionID: sid, Prompt: a.Prompt, Cron: a.Cron, IntervalMS: a.IntervalSeconds * 1000,
		RunNow: a.RunNow, CreatedBy: scheduler.CreatedByAgent,
	})
	if err != nil {
		return tools.Result{Output: "could not create the schedule: " + err.Error(), IsError: true}, nil
	}
	next, expires := stamp(sch.NextRunAt), stamp(sch.ExpiresAt)
	out := fmt.Sprintf("Scheduled %s (%s, next run %s, expires %s).", sch.ID, timing(sch), nonEmptyStr(next, "none"), nonEmptyStr(expires, "never"))
	if a.RunNow {
		out += " It also runs once now, as a separate turn after this one."
	}
	return tools.Result{Output: out, Data: map[string]any{"schedule_id": sch.ID, "next_run_at": next, "expires_at": expires}}, nil
}

type scheduleList struct {
	svc       *scheduler.Service
	sessionID string
}

func (t *scheduleList) Definition() tools.Definition {
	return tools.Definition{
		Name:        "schedule_list",
		Description: "List this session's live schedules (recurring schedules, /loop jobs and pending wake-ups) with their ids, timing and next run.",
		InputSchema: schema(`{}`),
		Effects:     []tools.Effect{tools.EffectRead},
	}
}

func (t *scheduleList) Execute(ctx context.Context, _ json.RawMessage) (tools.Result, error) {
	sid := callSession(ctx, t.sessionID)
	list, err := t.svc.List(ctx, sid, false)
	if err != nil {
		return tools.Result{Output: "could not list schedules: " + err.Error(), IsError: true}, nil
	}
	if len(list) == 0 {
		return tools.Result{Output: "No schedules in this session.", Data: map[string]any{"schedules": []any{}}}, nil
	}
	var b strings.Builder
	rows := make([]map[string]any, 0, len(list))
	for _, sch := range list {
		state := "active"
		if !sch.Enabled {
			state = "paused"
		}
		fmt.Fprintf(&b, "%s  %s  %s  next %s  by %s  runs %d  %q\n", sch.ID, timing(sch), state,
			nonEmptyStr(stamp(sch.NextRunAt), "none"), sch.CreatedBy, sch.RunCount, truncateRunes(sch.Prompt, 80))
		rows = append(rows, map[string]any{"schedule_id": sch.ID, "kind": sch.Kind, "cron": sch.Cron, "interval_ms": sch.IntervalMS,
			"enabled": sch.Enabled, "next_run_at": stamp(sch.NextRunAt), "created_by": sch.CreatedBy, "run_count": sch.RunCount})
	}
	return tools.Result{Output: strings.TrimRight(b.String(), "\n"), Data: map[string]any{"schedules": rows}}, nil
}

type scheduleDelete struct {
	svc       *scheduler.Service
	sessionID string
}

func (t *scheduleDelete) Definition() tools.Definition {
	return tools.Definition{
		Name:        "schedule_delete",
		Description: "Cancel one of this session's schedules (a recurring schedule, a /loop job or a pending wake-up) by its id.",
		InputSchema: schema(`{"schedule_id":{"type":"string"}}`),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: "schedule_id",
	}
}

func (t *scheduleDelete) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		ID string `json:"schedule_id"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	sid := callSession(ctx, t.sessionID)
	sch, err := t.svc.Get(ctx, a.ID)
	if err != nil || sch.SessionID != sid {
		// Another session's schedule is reported as unknown.
		return tools.Result{Output: fmt.Sprintf("No schedule %q in this session.", a.ID), IsError: true}, nil
	}
	if _, err := t.svc.Delete(ctx, sch.ID); err != nil {
		return tools.Result{Output: "could not cancel the schedule: " + err.Error(), IsError: true}, nil
	}
	return tools.Result{Output: "Cancelled " + sch.ID, Data: map[string]any{"schedule_id": sch.ID}}, nil
}

// timing describes when a schedule runs.
func timing(sch *scheduler.Schedule) string {
	switch {
	case sch.Cron != "":
		return "cron " + sch.Cron
	case sch.IntervalMS > 0:
		return "every " + (time.Duration(sch.IntervalMS) * time.Millisecond).String()
	}
	return "once"
}

func stamp(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.UTC().Format(time.RFC3339)
}

func nonEmptyStr(s, def string) string {
	if s == "" {
		return def
	}
	return s
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}
