package builtin

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/scheduler"
	"github.com/sxh-io/sxh/internal/tools"
)

// CronCreate, CronList and CronDelete (BG-22): Claude Code's
// CronCreate, CronList and CronDelete over the daemon scheduler, with
// Claude Code's result wording. As in Claude Code a job is session-only
// unless durable is true: Claude Code keeps it in its process, sxh in
// the daemon, and it ends when the daemon restarts. A durable job
// survives restarts (Claude Code: .claude/scheduled_tasks.json; sxh: the
// daemon's store).

type cronBase struct {
	svc       *scheduler.Service
	sessionID string
	disabled  func(ctx context.Context, sessionID string) bool
	owner     func(ctx context.Context, sessionID string) string
}

// off reports scheduled tasks turned off in the session.
func (b cronBase) off(ctx context.Context, sessionID string) bool {
	return b.disabled != nil && b.disabled(ctx, sessionID)
}

// cronOff is Claude Code's line above the list of a session whose
// scheduled tasks are off.
const cronOff = "Scheduled tasks are turned off in this session, so these jobs will not run here. CronDelete can remove them.\n"

// newCronID is Claude Code's job id: the first 8 characters of a random
// UUID (8 hexadecimal characters). The job's jitter comes from it.
func newCronID() string {
	var b [4]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// session is the session whose jobs the call manages.
func (b cronBase) session(ctx context.Context) string {
	sid := callSession(ctx, b.sessionID)
	if b.owner != nil && sid != "" {
		return b.owner(ctx, sid)
	}
	return sid
}

// cronNextRun is the text of a next run time, in the daemon's zone.
func cronNextRun(t *time.Time) string {
	if t == nil {
		return ""
	}
	// To the nearest minute, as Claude Code (WFn).
	return t.Local().Add(30 * time.Second).Truncate(time.Minute).Format("Jan 2 3:04pm")
}

// Where a job lives (Claude Code: "Persisted to
// .claude/scheduled_tasks.json" and "Session-only (not written to disk,
// dies when Claude exits)").
const (
	cronDurable     = "Persisted by sxh-daemon (survives restarts)"
	cronSessionOnly = "Session-only (not kept across a restart, dies when sxh-daemon exits)"
)

type cronCreate struct{ cronBase }

// expiryDays puts the configured expiry (schedules.recurring_expiry) in
// place of Claude Code's 30 days.
func expiryDays(s string, days int) string {
	if days == 30 || days <= 0 {
		return s
	}
	return strings.ReplaceAll(s, "30 days", fmt.Sprintf("%d days", days))
}

func (t *cronCreate) Definition() tools.Definition {
	days := int(t.svc.Expiry() / (24 * time.Hour))
	return tools.Definition{
		Name:        "CronCreate",
		Description: expiryDays(ClaudeCodeDescription("CronCreate"), days),
		InputSchema: json.RawMessage(expiryDays(string(ClaudeCodeSchema("CronCreate")), days)),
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
		Durable   *bool  `json:"durable"`
	}
	if err := arg(input, &a); err != nil {
		return tools.Result{}, err
	}
	sid := t.session(ctx)
	recurring := a.Recurring == nil || *a.Recurring
	expr := strings.Join(strings.Fields(a.Cron), " ")
	invalid := tools.Result{Output: tools.ToolUseError(fmt.Sprintf("Invalid cron expression '%s'. Expected 5 fields: M H DoM Mon DoW.", a.Cron)), IsError: true}
	never := tools.Result{Output: tools.ToolUseError(fmt.Sprintf("Cron expression '%s' does not match any calendar date in the next year.", expr)), IsError: true}
	switch {
	case sid == "":
		return tools.Result{Output: "CronCreate needs a session", IsError: true}, nil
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
	durable := a.Durable != nil && *a.Durable
	// An empty prompt is taken (Claude Code 2.1.358, live: auto-tui-cron):
	// the job is scheduled and listed with nothing after its colon, and
	// its run sends "(no content)".
	spec := scheduler.CreateSpec{SessionID: sid, Prompt: a.Prompt, Cron: expr, CreatedBy: scheduler.CreatedByAgent, EmptyPrompt: true}
	cronKept := cronSessionOnly
	if durable {
		spec.CreatedBy, cronKept = scheduler.CreatedByAgentDurable, cronDurable
	}
	if !recurring {
		spec.MaxRuns = 1
	}
	var sch *scheduler.Schedule
	for range 4 { // a taken id is drawn again
		spec.ID = newCronID()
		if sch, err = t.svc.Create(ctx, spec); !errors.Is(err, scheduler.ErrConflict) {
			break
		}
	}
	switch {
	case errors.Is(err, scheduler.ErrLimit):
		return tools.Result{Output: fmt.Sprintf("Too many scheduled jobs (max %d). Cancel one first.", t.svc.MaxPerSession()), IsError: true}, nil
	case err != nil:
		return tools.Result{Output: "could not schedule the job: " + strings.TrimPrefix(err.Error(), scheduler.ErrInvalid.Error()+": "), IsError: true}, nil
	}
	human := scheduler.HumanSchedule(sch)
	next := ""
	if n := cronNextRun(sch.NextRunAt); n != "" {
		next = " Next run: " + n + "."
	}
	// The camelCase keys are Claude Code's output fields.
	data := map[string]any{"id": sch.ID, "cron": sch.Cron, "human_schedule": human, "humanSchedule": human, "recurring": recurring, "durable": durable}
	if sch.NextRunAt != nil {
		data["next_run_at"] = sch.NextRunAt.Format(time.RFC3339)
		data["nextFireAt"] = sch.NextRunAt.UnixMilli()
	}
	if sch.ExpiresAt != nil && recurring {
		data["expires_at"] = sch.ExpiresAt.Format(time.RFC3339)
		data["maxAgeMs"] = t.svc.Expiry().Milliseconds()
	}
	var out string
	if recurring {
		days := int(t.svc.Expiry() / (24 * time.Hour))
		out = fmt.Sprintf("Scheduled recurring job %s (%s).%s %s. Auto-expires after %d days. Use CronDelete to cancel sooner.", sch.ID, human, next, cronKept, days)
	} else {
		out = fmt.Sprintf("Scheduled one-shot task %s (%s).%s %s. It will fire once then auto-delete.", sch.ID, human, next, cronKept)
		out += t.otherOneShots(ctx, sid, sch.ID)
	}
	return tools.Result{Output: out, Data: data}, nil
}

// otherOneShots is what Claude Code 2.1.358 adds to the answer for a new
// one-shot task while other session-only one-shot tasks wait (live,
// probe auto-cron-more): their ids, schedules and prompts (the first
// 200 characters) in the order they were made, so that the model
// cancels the ones the new task replaces. A recurring job's answer has
// none, and durable tasks are not named.
func (t *cronCreate) otherOneShots(ctx context.Context, sessionID, newID string) string {
	list, err := t.svc.List(ctx, sessionID, false)
	if err != nil {
		return ""
	}
	var lines []string
	for _, sch := range list {
		if sch.ID == newID || !sch.SessionOnly() || sch.Cron == "" || sch.MaxRuns != 1 || sch.Ended() {
			continue
		}
		prompt := strings.Join(strings.Fields(sch.Prompt), " ")
		if r := []rune(prompt); len(r) > 200 {
			prompt = string(r[:200])
		}
		lines = append(lines, sch.ID+" — "+scheduler.HumanSchedule(sch)+": "+prompt)
	}
	if len(lines) == 0 {
		return ""
	}
	return "\nOther session-only one-shot tasks that have yet to fire:\n" + strings.Join(lines, "\n") +
		"\nIf the new task or a newer instruction makes one of these out of date, cancel it with CronDelete. Keep reminders that a person asked for, and checks on other work."
}

type cronList struct{ cronBase }

func (t *cronList) Definition() tools.Definition {
	return tools.Definition{
		Name:        "CronList",
		Description: ClaudeCodeDescription("CronList"),
		InputSchema: ClaudeCodeSchema("CronList"),
		Effects:     []tools.Effect{tools.EffectRead},
	}
}

func (t *cronList) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	sid := t.session(ctx)
	if sid == "" {
		return tools.Result{Output: "CronList needs a session", IsError: true}, nil
	}
	list, err := t.svc.List(ctx, sid, false)
	if err != nil {
		return tools.Result{Output: "could not list the jobs: " + err.Error(), IsError: true}, nil
	}
	lines := []string{}
	jobs := []map[string]any{}
	off := t.off(ctx, sid)
	// Claude Code 2.1.358 lists the durable jobs first, then the
	// session-only ones, each group in the order they were made (live,
	// tests/parity/told/auto-cron).
	slices.SortStableFunc(list, func(a, b *scheduler.Schedule) int {
		switch {
		case a.SessionOnly() == b.SessionOnly():
			return 0
		case b.SessionOnly():
			return -1
		}
		return 1
	})
	for _, sch := range list {
		human := scheduler.HumanSchedule(sch)
		recurring := sch.Kind != scheduler.KindOnce && sch.MaxRuns != 1
		line := sch.ID + " — " + human
		if recurring {
			line += " (recurring)"
		} else {
			line += " (one-shot)"
		}
		if sch.SessionOnly() {
			line += " [session-only]"
		}
		if !sch.Enabled {
			line += " [paused]"
		} else if n := cronNextRun(sch.NextRunAt); n != "" && !off {
			line += ", next run " + n
		}
		lines = append(lines, line+": "+oneLinePrompt(sch.Prompt, 80))
		job := map[string]any{"id": sch.ID, "human_schedule": human, "humanSchedule": human, "recurring": recurring, "prompt": sch.Prompt, "enabled": sch.Enabled, "durable": !sch.SessionOnly()}
		if sch.NextRunAt != nil && !off {
			job["next_run_at"] = sch.NextRunAt.Format(time.RFC3339)
			job["nextFireAt"] = sch.NextRunAt.UnixMilli()
		}
		jobs = append(jobs, job)
	}
	if len(lines) == 0 {
		return tools.Result{Output: "No scheduled jobs.", Data: map[string]any{"jobs": jobs}}, nil
	}
	head := ""
	if off {
		head = cronOff
	}
	return tools.Result{Output: head + strings.Join(lines, "\n"), Data: map[string]any{"jobs": jobs}}, nil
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
		Name:        "CronDelete",
		Description: ClaudeCodeDescription("CronDelete"),
		InputSchema: ClaudeCodeSchema("CronDelete"),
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
		return tools.Result{Output: tools.ToolUseError(fmt.Sprintf("No scheduled job with id '%s'", a.ID)), IsError: true}, nil
	}
	if _, err := t.svc.Delete(ctx, sch.ID); err != nil {
		return tools.Result{Output: "could not cancel the job: " + err.Error(), IsError: true}, nil
	}
	return tools.Result{Output: fmt.Sprintf("Cancelled job %s.", sch.ID), Data: map[string]any{"id": sch.ID}}, nil
}
