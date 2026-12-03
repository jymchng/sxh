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

// ScheduleTools returns the agent's scheduling tools for one session:
// schedule_wakeup (the self-paced loop) and cron_create, cron_list and
// cron_delete (Claude Code's CronCreate, CronList and CronDelete; BG-22).
func ScheduleTools(svc *scheduler.Service, info SessionInfo) []tools.Tool {
	if svc == nil {
		return nil
	}
	b := cronBase{svc: svc, sessionID: info.SessionID}
	return []tools.Tool{&scheduleWakeup{svc: svc, sessionID: info.SessionID}, &cronCreate{b}, &cronList{b}, &cronDelete{b}}
}

type scheduleWakeup struct {
	svc       *scheduler.Service
	sessionID string
}

// maxWakeupSeconds bounds delay_seconds in the schema; the scheduler
// enforces its configured maximum (schedules.max_wakeup).
const maxWakeupSeconds = 24 * 60 * 60

func (t *scheduleWakeup) Definition() tools.Definition {
	return tools.Definition{
		Name: "schedule_wakeup",
		Description: "Schedule your own next turn: after delay_seconds the prompt comes back to you as an automatic turn in this session. " +
			"Use it to pace a loop yourself (check again later) instead of waiting or polling. One call schedules one wake-up.",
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
