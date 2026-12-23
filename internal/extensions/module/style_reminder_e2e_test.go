package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// The Proactive and Concise styles have a reminder text of their own,
// Proactive another one while a background command runs; subagents get
// none, nor does the request a task notification starts in a terminal
// session (Claude Code 2.1.354, live, zsys and zpr).
func TestStyleReminderTexts(t *testing.T) {
	t.Parallel()
	const plain, waiting = "Execute autonomously, minimize", "Execute autonomously and"
	reminder := regexp.MustCompile(`output style is active\. (\w+ \w+,? \w+)`)
	last := func(r providers.Request) string {
		var b strings.Builder
		for _, x := range r.Messages[len(r.Messages)-1].Blocks {
			if tb, ok := x.(providers.TextBlock); ok {
				b.WriteString(tb.Text)
			}
		}
		if m := reminder.FindStringSubmatch(b.String()); m != nil {
			return m[1]
		}
		return ""
	}
	e := fullEnv(t, nil, func(c *config.Config) { c.Permissions.AllowBypass = true })
	// The command ends once the test makes this file, after the turn.
	end := filepath.Join(t.TempDir(), "end")
	command, err := json.Marshal(map[string]any{"command": "until [ -e '" + end + "' ]; do sleep 0.1; done", "description": "d", "run_in_background": true})
	if err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "notice", Match: "<task-notification>", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}},
		{Name: "sub", Match: "zpsub", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"sub done"}}}},
		{Name: "agent", Match: "start one", Then: "repeat_last", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{Name: "Agent", Args: json.RawMessage(`{"description":"d","prompt":"zpsub do","subagent_type":"general-purpose"}`)}}},
			{Text: []string{"ok"}},
		}},
		{Name: "main", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{Name: "Bash", Args: command}}},
			{Text: []string{"ok"}},
		}},
	}})
	sid := e.session(e.c, "admin")
	if err := e.c.Do(context.Background(), "session.configure", map[string]any{"session_id": sid, "permission_mode": "bypassPermissions", "output_style": "Proactive"}, nil); err != nil {
		t.Fatal(err)
	}
	if tr := e.run(e.c, sid, "go"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if err := os.WriteFile(end, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the turn of the notification", func() bool { return len(e.d.Fake().RequestsFor("notice")) > 0 })
	var got []string
	for _, r := range append(e.d.Fake().RequestsFor("main"), e.d.Fake().RequestsFor("notice")...) {
		got = append(got, last(r))
	}
	if want := []string{plain, waiting, ""}; strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("reminders %q, want %q", got, want)
	}
	waitFor(t, "the end of that turn", func() bool {
		ts, err := e.c.TurnList(context.Background(), sid, 10)
		return err == nil && len(ts) == 2 && ts[1].Status == "COMPLETED" && ts[0].Status == "COMPLETED"
	})
	if tr := e.run(e.c, sid, "start one"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	waitFor(t, "the subagent", func() bool { return len(e.d.Fake().RequestsFor("sub")) > 0 })
	if got := last(e.d.Fake().RequestsFor("sub")[0]); got != "" {
		t.Errorf("a subagent is reminded: %q", got)
	}
}
