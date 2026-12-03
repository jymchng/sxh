package builtin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/schedtext"
	"github.com/sxh-io/sxh/internal/scheduler"
	"github.com/sxh-io/sxh/internal/tools"
)

// cron_create, cron_list and cron_delete (BG-22): Claude Code's
// CronCreate, CronList and CronDelete over the daemon scheduler, with
// Claude Code's result wording. Jobs are daemon-persisted (CC keeps
// session-only jobs in its process), so the results say so.

type cronBase struct {
	svc       *scheduler.Service
	sessionID string
}

func (b cronBase) session(ctx context.Context) string { return callSession(ctx, b.sessionID) }

// cronNextRun is the text of a next run time, in the daemon's zone.
func cronNextRun(t *time.Time) string {
	if t == nil {
		return ""
	}
	return t.Local().Format("Jan 2 3:04pm")
}

// cronKept says where a job lives (CC: "Session-only (not written to
// disk, dies when Claude exits)").
const cronKept = "Kept by sxh-daemon (survives restarts; fires while this session can take turns)"

type cronCreate struct{ cronBase }

func (t *cronCreate) Definition() tools.Definition {
	days := int(t.svc.Expiry() / (24 * time.Hour))
	return tools.Definition{
		Name: "cron_create",
		Description: "Schedule a prompt to be enqueued at a future time. Use for both recurring schedules and one-shot reminders. " +
			"Uses standard 5-field cron in the user's local timezone: minute hour day-of-month month day-of-week. \"0 9 * * *\" means 9am local.\n" +
			"One-shot tasks (recurring: false): for \"remind me at X\" or \"at <time>, do Y\" requests, fire once then auto-delete. Pin minute/hour/day-of-month/month to specific values.\n" +
			"Recurring jobs (recurring: true, the default): for \"every N minutes\" / \"every hour\" / \"weekdays at 9am\" requests, e.g. \"*/5 * * * *\".\n" +
			"When you are about to agree to do something at a set time or at fixed intervals, use this tool and not a promise in your reply, which nothing would carry out; to catch a change as it happens, use monitor. Never use it to wait for subagents you started: their completion notifications start your next turn by themselves.\n" +
			fmt.Sprintf("Jobs are kept by sxh-daemon (they survive restarts) and fire only while the session can take turns. Recurring jobs auto-expire after %d days; tell the user about the limit when scheduling one. Returns a job ID you can pass to cron_delete.", days),
		InputSchema: schema(`{"cron":{"type":"string","description":"Standard 5-field cron expression in local time: \"M H DoM Mon DoW\" (e.g. \"*/5 * * * *\" = every 5 minutes, \"30 14 28 2 *\" = Feb 28 at 2:30pm local once)."},"prompt":{"type":"string","description":"The prompt to enqueue at each fire time."},"recurring":{"type":"boolean","description":"true (default) = fire on every cron match until deleted or auto-expired. false = fire once at the next match, then auto-delete. Use false for \"remind me at X\" one-shot requests with pinned minute/hour/dom/month."}}`),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: "cron",
	}
}

// Summary is the approval line: "<cron>: <prompt>" (CC's classifier
// input and tool-use line).
func (t *cronCreate) Summary(input json.RawMessage) string {
	var a struct {
		Cron   string `json:"cron"`
		Prompt string `json:"prompt"`
	}
	_ = json.Unmarshal(input, &a)
	return a.Cron + ": " + a.Prompt
}

func (t *cronCreate) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Cron      string `json:"cron"`
		Prompt    string `json:"prompt"`
		Recurring *bool  `json:"recurring"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	sid := t.session(ctx)
	recurring := a.Recurring == nil || *a.Recurring
	expr := strings.Join(strings.Fields(a.Cron), " ")
	invalid := tools.Result{Output: fmt.Sprintf("Invalid cron expression '%s'. Expected 5 fields: M H DoM Mon DoW.", a.Cron), IsError: true}
	never := tools.Result{Output: fmt.Sprintf("Cron expression '%s' does not match any calendar date in the next year.", expr), IsError: true}
	switch {
	case sid == "":
		return tools.Result{Output: "cron_create needs a session", IsError: true}, nil
	case strings.TrimSpace(a.Prompt) == "":
		return tools.Result{Output: "prompt is required", IsError: true}, nil
	case len(strings.Fields(expr)) != 5:
		return invalid, nil
	}
	c, err := scheduler.ParseCron(expr)
	if err != nil {
		if strings.Contains(err.Error(), "never matches") {
			return never, nil
		}
		return invalid, nil
	}
	now := time.Now()
	if next := c.Next(now.Local()); next.IsZero() || next.Sub(now) > 366*24*time.Hour {
		return never, nil
	}
	spec := scheduler.CreateSpec{SessionID: sid, Prompt: a.Prompt, Cron: expr, CreatedBy: scheduler.CreatedByAgent}
	if !recurring {
		spec.MaxRuns = 1
	}
	sch, err := t.svc.Create(ctx, spec)
	switch {
	case errors.Is(err, scheduler.ErrLimit):
		return tools.Result{Output: fmt.Sprintf("Too many scheduled jobs (max %d). Cancel one first.", t.svc.MaxPerSession()), IsError: true}, nil
	case err != nil:
		return tools.Result{Output: "could not schedule the job: " + strings.TrimPrefix(err.Error(), scheduler.ErrInvalid.Error()+": "), IsError: true}, nil
	}
	human := schedtext.HumanCron(sch.Cron)
	next := ""
	if n := cronNextRun(sch.NextRunAt); n != "" {
		next = " Next run: " + n + "."
	}
	data := map[string]any{"id": sch.ID, "cron": sch.Cron, "human_schedule": human, "recurring": recurring, "durable": true}
	if sch.NextRunAt != nil {
		data["next_run_at"] = sch.NextRunAt.Format(time.RFC3339)
	}
	if sch.ExpiresAt != nil && recurring {
		data["expires_at"] = sch.ExpiresAt.Format(time.RFC3339)
	}
	var out string
	if recurring {
		days := int(t.svc.Expiry() / (24 * time.Hour))
		out = fmt.Sprintf("Scheduled recurring job %s (%s).%s %s. Auto-expires after %d days. Use cron_delete to cancel sooner.", sch.ID, human, next, cronKept, days)
	} else {
		out = fmt.Sprintf("Scheduled one-shot task %s (%s).%s %s. It will fire once then auto-delete.", sch.ID, human, next, cronKept)
	}
	return tools.Result{Output: out, Data: data}, nil
}

type cronList struct{ cronBase }

func (t *cronList) Definition() tools.Definition {
	return tools.Definition{
		Name:        "cron_list",
		Description: "List all cron jobs scheduled via cron_create (and /loop) in this session.",
		InputSchema: schema(`{}`),
		Effects:     []tools.Effect{tools.EffectRead},
	}
}

func (t *cronList) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	sid := t.session(ctx)
	if sid == "" {
		return tools.Result{Output: "cron_list needs a session", IsError: true}, nil
	}
	list, err := t.svc.List(ctx, sid, false)
	if err != nil {
		return tools.Result{Output: "could not list the jobs: " + err.Error(), IsError: true}, nil
	}
	lines := []string{}
	jobs := []map[string]any{}
	for _, sch := range list {
		human := scheduler.HumanSchedule(sch)
		recurring := sch.Kind != scheduler.KindOnce && sch.MaxRuns != 1
		line := sch.ID + " — " + human
		if recurring {
			line += " (recurring)"
		} else {
			line += " (one-shot)"
		}
		if !sch.Enabled {
			line += " [paused]"
		} else if n := cronNextRun(sch.NextRunAt); n != "" {
			line += ", next run " + n
		}
		lines = append(lines, line+": "+oneLinePrompt(sch.Prompt, 80))
		job := map[string]any{"id": sch.ID, "human_schedule": human, "recurring": recurring, "prompt": sch.Prompt, "enabled": sch.Enabled}
		if sch.NextRunAt != nil {
			job["next_run_at"] = sch.NextRunAt.Format(time.RFC3339)
		}
		jobs = append(jobs, job)
	}
	if len(lines) == 0 {
		return tools.Result{Output: "No scheduled jobs.", Data: map[string]any{"jobs": jobs}}, nil
	}
	return tools.Result{Output: strings.Join(lines, "\n"), Data: map[string]any{"jobs": jobs}}, nil
}

func oneLinePrompt(s string, max int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > max {
		return string(r[:max-1]) + "…"
	}
	return s
}

type cronDelete struct{ cronBase }

func (t *cronDelete) Definition() tools.Definition {
	return tools.Definition{
		Name:        "cron_delete",
		Description: "Cancel a cron job previously scheduled with cron_create (or a /loop) in this session. When you are about to stop a job that cron_create scheduled, use it.",
		InputSchema: schema(`{"id":{"type":"string","description":"Job ID returned by cron_create."}}`),
		Effects:     []tools.Effect{tools.EffectAgent},
		ResourceKey: "id",
	}
}

func (t *cronDelete) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		ID string `json:"id"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	sid := t.session(ctx)
	sch, err := t.svc.Get(ctx, a.ID)
	if err != nil || sch.SessionID != sid || sch.Ended() {
		return tools.Result{Output: fmt.Sprintf("No scheduled job with id '%s'", a.ID), IsError: true}, nil
	}
	if _, err := t.svc.Delete(ctx, sch.ID); err != nil {
		return tools.Result{Output: "could not cancel the job: " + err.Error(), IsError: true}, nil
	}
	return tools.Result{Output: fmt.Sprintf("Cancelled job %s.", sch.ID), Data: map[string]any{"id": sch.ID}}, nil
}
