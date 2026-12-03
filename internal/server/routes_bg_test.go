package server_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// BG-22: the model creates, lists and deletes recurring schedules with
// cron_create, cron_list and cron_delete (Claude Code's CronCreate,
// CronList and CronDelete), with Claude Code's result wording.
func TestBGCronToolsCreateListDelete(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	e.d.Fake().SetScript(toolScript("cron", "^schedule it", toolCall("call_c1", "cron_create", map[string]any{
		"cron": "*/5 * * * *", "prompt": "check the build",
	})))
	e.submit("schedule it")
	out := e.lastRequest()
	if !strings.Contains(out, "Scheduled recurring job sch_") || !strings.Contains(out, "(Every 5 minutes)") ||
		!strings.Contains(out, "Auto-expires after 30 days. Use cron_delete to cancel sooner.") {
		t.Fatalf("cron_create result:\n%s", out)
	}
	list, err := e.c.ScheduleList(ctx, e.sid, false)
	if err != nil || len(list) != 1 || list[0].CreatedBy != "agent" || list[0].Cron != "*/5 * * * *" {
		t.Fatalf("schedules after cron_create: %+v %v", list, err)
	}
	id := list[0].ID

	e.d.Fake().SetScript(toolScript("list", "^list them", toolCall("call_c2", "cron_list", map[string]any{})))
	e.submit("list them")
	if out := e.lastRequest(); !strings.Contains(out, id+" — Every 5 minutes (recurring), next run ") || !strings.Contains(out, ": check the build") {
		t.Fatalf("cron_list result:\n%s", out)
	}

	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "bad", Match: "^bad cron", Steps: []fake.ScriptStep{
		{ToolCalls: []fake.ToolCall{toolCall("call_c3", "cron_create", map[string]any{"cron": "* * *", "prompt": "x"})}},
		{ToolCalls: []fake.ToolCall{toolCall("call_c4", "cron_delete", map[string]any{"id": "sch_nope"})}},
		{Text: []string{"done"}},
	}}}})
	e.submit("bad cron")
	reqs := e.d.Fake().Requests()
	if out := requestText(reqs[len(reqs)-2]); !strings.Contains(out, "Invalid cron expression '* * *'. Expected 5 fields: M H DoM Mon DoW.") {
		t.Fatalf("invalid cron result:\n%s", out)
	}
	if out := e.lastRequest(); !strings.Contains(out, "No scheduled job with id 'sch_nope'") {
		t.Fatalf("unknown id result:\n%s", out)
	}

	e.d.Fake().SetScript(toolScript("del", "^cancel it", toolCall("call_c5", "cron_delete", map[string]any{"id": id})))
	e.submit("cancel it")
	if out := e.lastRequest(); !strings.Contains(out, "Cancelled job "+id+".") {
		t.Fatalf("cron_delete result:\n%s", out)
	}
	if list, err := e.c.ScheduleList(ctx, e.sid, true); err != nil || len(list) != 0 {
		t.Fatalf("schedules after cron_delete: %+v %v", list, err)
	}

	e.d.Fake().SetScript(toolScript("empty", "^list again", toolCall("call_c6", "cron_list", map[string]any{})))
	e.submit("list again")
	if out := e.lastRequest(); !strings.Contains(out, "No scheduled jobs.") {
		t.Fatalf("empty cron_list result:\n%s", out)
	}
}

// BG-22: a one-shot cron job (recurring false) fires once at the next
// match and ends.
func TestBGCronCreateOneShot(t *testing.T) {
	e := startE1(t, nil)
	e.d.Fake().SetScript(toolScript("once", "^remind", toolCall("call_o1", "cron_create", map[string]any{
		"cron": "30 14 28 2 *", "prompt": "check the deploy", "recurring": false,
	})))
	e.submit("remind me")
	if out := e.lastRequest(); !strings.Contains(out, "Scheduled one-shot task sch_") || !strings.Contains(out, "It will fire once then auto-delete.") {
		t.Fatalf("one-shot result:\n%s", out)
	}
	list, err := e.c.ScheduleList(context.Background(), e.sid, false)
	if err != nil || len(list) != 1 || list[0].MaxRuns != 1 {
		t.Fatalf("one-shot schedule: %+v %v", list, err)
	}
}
