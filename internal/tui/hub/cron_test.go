package hub

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// TestRowsCronTools: the cron tools render as CronCreate / CronList /
// CronDelete with Claude Code's result rows (BG-22, REND-16).
func TestRowsCronTools(t *testing.T) {
	f := newFx(t)
	f.turn("t1", nil, state.TurnRunning)
	f.item("u", "t1", state.ItemUser, map[string]any{"text": "every minute, say looped"})
	f.item("c1", "t1", state.ItemToolCall, map[string]any{"call_id": "k1", "name": "cron_create", "arguments": map[string]any{"cron": "*/1 * * * *", "prompt": "reply with the single word looped"}})
	f.item("r1", "t1", state.ItemToolResult, map[string]any{"call_id": "k1", "output": map[string]any{"output": "Scheduled recurring job sch_1 (Every minute)."},
		"data": map[string]any{"id": "sch_1", "human_schedule": "Every minute", "recurring": true}})
	f.item("c2", "t1", state.ItemToolCall, map[string]any{"call_id": "k2", "name": "cron_list", "arguments": map[string]any{}})
	f.item("r2", "t1", state.ItemToolResult, map[string]any{"call_id": "k2", "output": map[string]any{"output": "sch_1 — Every minute (recurring): looped"},
		"data": map[string]any{"jobs": []any{map[string]any{"id": "sch_1", "human_schedule": "Every minute", "recurring": true, "prompt": "looped"}}}})
	f.item("c3", "t1", state.ItemToolCall, map[string]any{"call_id": "k3", "name": "cron_delete", "arguments": map[string]any{"id": "sch_1"}})
	f.item("r3", "t1", state.ItemToolResult, map[string]any{"call_id": "k3", "output": map[string]any{"output": "Cancelled job sch_1."}, "data": map[string]any{"id": "sch_1"}})
	out := f.render(100, false)
	for _, want := range []string{
		"CronCreate(*/1 * * * *: reply with the single word looped)", "Scheduled sch_1 (Every minute)",
		"CronList", "sch_1 Every minute (recurring): looped",
		"CronDelete(sch_1)", "Cancelled sch_1",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q:\n%s", want, out)
		}
	}
}
