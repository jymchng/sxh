package server_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// BG-19: the monitor tool's ws source: text frames become monitor
// turns, the socket's close ends the monitor.
func TestBGMonitorWebSocketSource(t *testing.T) {
	up := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer c.Close()
		_ = c.WriteMessage(websocket.TextMessage, []byte("deploy 42 finished"))
		time.Sleep(300 * time.Millisecond)
		_ = c.WriteMessage(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, "done"))
		_, _, _ = c.ReadMessage()
	}))
	defer srv.Close()
	e := startE1(t, func(c *config.Config) {
		c.Monitors.WSAllowPrivate = true
		c.Permissions.Rules = append(c.Permissions.Rules, config.RuleConfig{Tools: []string{"Monitor"}, Effect: "allow"})
	})
	e.d.Fake().SetScript(toolScript("ws", "^watch the socket", toolCall("call_ws", "Monitor", map[string]any{
		"description": "deploy events", "ws": map[string]any{"url": "ws" + strings.TrimPrefix(srv.URL, "http")},
	})))
	e.submit("watch the socket")
	m := e.waitMonitor("ended")
	if m.EndReason != "stream_ended" || !strings.HasPrefix(m.Command, "websocket ws://") {
		t.Fatalf("monitor: %+v", m)
	}
	e.waitIdle()
	var all []string
	for _, tr := range e.turnsFrom("monitor") {
		all = append(all, tr.Input)
	}
	if s := strings.Join(all, "\n"); !strings.Contains(s, "deploy 42 finished") || !strings.Contains(s, "WebSocket closed: 1000") {
		t.Fatalf("monitor turns:\n%s", s)
	}
}

// BG-19: a WebSocket to a private address is refused by default.
func TestBGMonitorWebSocketPrivateDenied(t *testing.T) {
	e := startE1(t, func(c *config.Config) {
		c.Permissions.Rules = append(c.Permissions.Rules, config.RuleConfig{Tools: []string{"Monitor"}, Effect: "allow"})
	})
	e.d.Fake().SetScript(toolScript("ws", "^watch local", toolCall("call_ws", "Monitor", map[string]any{
		"description": "local", "ws": map[string]any{"url": "ws://127.0.0.1:9/events"},
	})))
	e.submit("watch local")
	if out := e.lastRequest(); !strings.Contains(out, "which is in a private, link-local, or cloud-metadata range") {
		t.Fatalf("tool result:\n%s", out)
	}
	if len(e.monitors()) != 0 {
		t.Fatal("a monitor was created")
	}
}

// BG-22: the model creates, lists and deletes recurring schedules with
// CronCreate, CronList and CronDelete (Claude Code's CronCreate,
// CronList and CronDelete), with Claude Code's result wording.
func TestBGCronToolsCreateListDelete(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	e.d.Fake().SetScript(toolScript("cron", "^schedule it", toolCall("call_c1", "CronCreate", map[string]any{
		"cron": "*/5 * * * *", "prompt": "check the build",
	})))
	e.submit("schedule it")
	out := e.lastRequest()
	// Claude Code's job id: 8 hexadecimal characters.
	if !regexp.MustCompile(`Scheduled recurring job [0-9a-f]{8} \(Every 5 minutes\)\. Next run: `).MatchString(out) ||
		!strings.Contains(out, " Session-only (not kept across a restart, dies when sxh-daemon exits). ") ||
		!strings.Contains(out, "Auto-expires after 30 days. Use CronDelete to cancel sooner.") {
		t.Fatalf("CronCreate result:\n%s", out)
	}
	list, err := e.c.ScheduleList(ctx, e.sid, false)
	if err != nil || len(list) != 1 || list[0].CreatedBy != "agent" || list[0].Cron != "*/5 * * * *" {
		t.Fatalf("schedules after CronCreate: %+v %v", list, err)
	}
	id := list[0].ID

	e.d.Fake().SetScript(toolScript("list", "^list them", toolCall("call_c2", "CronList", map[string]any{})))
	e.submit("list them")
	if out := e.lastRequest(); !strings.Contains(out, id+" — Every 5 minutes (recurring) [session-only], next run ") || !strings.Contains(out, ": check the build") {
		t.Fatalf("CronList result:\n%s", out)
	}

	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "bad", Match: "^bad cron", Steps: []fake.ScriptStep{
		{ToolCalls: []fake.ToolCall{toolCall("call_c3", "CronCreate", map[string]any{"cron": "* * *", "prompt": "x"})}},
		{ToolCalls: []fake.ToolCall{toolCall("call_c4", "CronDelete", map[string]any{"id": "sch_nope"})}},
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

	e.d.Fake().SetScript(toolScript("del", "^cancel it", toolCall("call_c5", "CronDelete", map[string]any{"id": id})))
	e.submit("cancel it")
	if out := e.lastRequest(); !strings.Contains(out, "Cancelled job "+id+".") {
		t.Fatalf("CronDelete result:\n%s", out)
	}
	if list, err := e.c.ScheduleList(ctx, e.sid, true); err != nil || len(list) != 0 {
		t.Fatalf("schedules after CronDelete: %+v %v", list, err)
	}

	e.d.Fake().SetScript(toolScript("empty", "^list again", toolCall("call_c6", "CronList", map[string]any{})))
	e.submit("list again")
	if out := e.lastRequest(); !strings.Contains(out, "No scheduled jobs.") {
		t.Fatalf("empty CronList result:\n%s", out)
	}
}

// BG-22: a one-shot cron job (recurring false) fires once at the next
// match and ends.
func TestBGCronCreateOneShot(t *testing.T) {
	e := startE1(t, nil)
	e.d.Fake().SetScript(toolScript("once", "^remind", toolCall("call_o1", "CronCreate", map[string]any{
		"cron": "30 14 28 2 *", "prompt": "check the deploy", "recurring": false,
	})))
	e.submit("remind me")
	if out := e.lastRequest(); !regexp.MustCompile(`Scheduled one-shot task [0-9a-f]{8} \(`).MatchString(out) || !strings.Contains(out, "It will fire once then auto-delete.") {
		t.Fatalf("one-shot result:\n%s", out)
	}
	list, err := e.c.ScheduleList(context.Background(), e.sid, false)
	if err != nil || len(list) != 1 || list[0].MaxRuns != 1 {
		t.Fatalf("one-shot schedule: %+v %v", list, err)
	}
}

// Claude Code's CronCreate durable: true keeps the job across restarts;
// without it the job is session-only.
func TestBGCronCreateDurable(t *testing.T) {
	e := startE1(t, nil)
	e.d.Fake().SetScript(toolScript("cron", "^keep it", toolCall("call_d1", "CronCreate", map[string]any{
		"cron": "0 9 * * *", "prompt": "daily report", "durable": true,
	})))
	e.submit("keep it")
	if out := e.lastRequest(); !strings.Contains(out, " Persisted by sxh-daemon (survives restarts). Auto-expires after 30 days.") {
		t.Fatalf("CronCreate result:\n%s", out)
	}
	list, err := e.c.ScheduleList(context.Background(), e.sid, false)
	if err != nil || len(list) != 1 || list[0].CreatedBy != "agent_durable" {
		t.Fatalf("schedules: %+v %v", list, err)
	}
}
