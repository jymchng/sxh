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
// schedule_wakeup (the self-paced loop) and cron_create, cron_list and
// cron_delete (Claude Code's CronCreate, CronList and CronDelete; BG-22).
func ScheduleTools(svc *scheduler.Service, info SessionInfo, opts ScheduleToolOptions) []tools.Tool {
	if svc == nil {
		return nil
	}
	b := cronBase{svc: svc, sessionID: info.SessionID}
	return []tools.Tool{
		&scheduleWakeup{svc: svc, sessionID: info.SessionID, agents: opts.BackgroundAgents},
		&cronCreate{b}, &cronList{b}, &cronDelete{b},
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

// fallbackWakeupSeconds is Claude Code's "long fallback (1200s+)": while
// background subagents run, only a wake-up at least this far out is
// scheduled (a shorter one would only poll them).
const fallbackWakeupSeconds = 1200

func (t *scheduleWakeup) Definition() tools.Definition {
	return tools.Definition{
		Name: "schedule_wakeup",
		Description: "Schedule your own next turn: after delay_seconds the prompt comes back to you as an automatic turn in this session. " +
			"Use it to pace a loop yourself (check again later) instead of waiting or polling. One call schedules one wake-up.\n" +
			// Claude Code 2.1.337's ScheduleWakeup paragraph on background
			// work (docs/cc-parity/background-wakeup.md §6).
			"Do NOT schedule a short-interval wakeup to poll for background work you started \u2014 when harness-tracked work finishes, you are re-invoked automatically, so polling is wasted. " +
			"Instead schedule a long fallback (1200s+) so the loop survives if the work hangs or never notifies. " +
			"The exception is external work the harness cannot track (a CI run, a deploy, a remote queue) \u2014 there, pick a delay matched to how fast that state actually changes.",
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
	if t.agents != nil && a.DelaySeconds < fallbackWakeupSeconds {
		if n := t.agents(ctx, sid); n > 0 {
			return tools.Result{Output: fmt.Sprintf("Not scheduled: %d background subagent(s) you started are still running. "+
				"You will be notified automatically when each one finishes, and that notification starts your next turn. "+
				"A short-interval wakeup would only poll them; schedule a long fallback (1200s+) if the loop must survive work that hangs. "+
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
