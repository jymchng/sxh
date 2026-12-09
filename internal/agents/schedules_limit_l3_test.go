package agents_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// daemon.schedules.maxPerSession (config schedules.max_per_session)
// caps the live schedules of a session wherever they are created: the
// schedule.create method refuses the next one, and so does CronCreate,
// with Claude Code's "Too many scheduled jobs (max N). Cancel one
// first." (its limit is 50, the default).
func TestSchedulesMaxPerSessionIsEnforced(t *testing.T) {
	h := start(t, func(c *config.Config) { c.Schedules.MaxPerSession = 2 })
	cron, _ := json.Marshal(map[string]any{"cron": "*/30 * * * *", "prompt": "third job", "recurring": true})
	h.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^schedule more$", Steps: []fake.ScriptStep{
			calls(fake.ToolCall{ID: "c1", Name: "CronCreate", Args: cron}), text("done"),
		}},
	}})
	sid := h.session("p", "controller")
	for i := 0; i < 2; i++ {
		if _, err := h.c.ScheduleCreate(h.ctx, sid, "job", client.ScheduleCreateOptions{IntervalMS: 3_600_000}); err != nil {
			t.Fatalf("schedule %d: %v", i+1, err)
		}
	}
	if _, err := h.c.ScheduleCreate(h.ctx, sid, "job", client.ScheduleCreateOptions{IntervalMS: 3_600_000}); err == nil || !strings.Contains(err.Error(), "2 schedules exist") {
		t.Fatalf("third schedule: %v", err)
	}
	h.waitTurn(sid, h.submit(sid, "schedule more"), "COMPLETED")
	if res := allToolResults(h.d.Fake()); !strings.Contains(res, "Too many scheduled jobs (max 2). Cancel one first.") {
		t.Fatalf("CronCreate over the limit: %s", res)
	}
}
