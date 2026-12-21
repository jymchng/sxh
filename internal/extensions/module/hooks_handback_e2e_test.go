package extmodule_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// D353-36 (Claude Code 2.1.353): a SubagentStop hook sees the report of
// a subagent that reports through SubagentHandback as
// last_assistant_message, can block it, and the continued subagent
// reports again: the parent gets the second report.
func TestSubagentStopBlocksAHandback(t *testing.T) {
	dir := t.TempDir()
	logf := filepath.Join(dir, "substop.jsonl")
	cmd := `in=$(cat); printf '%s\n' "$in" >> '` + logf + `'; case "$in" in *'"stop_hook_active":true'*) exit 0;; esac; echo "verify the numbers" >&2; exit 2`
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.SubagentStop = hookList(config.HookSpec{Command: cmd})
		c.Agents.DisableSubagentHandback = false // the test daemon turns it off
	})
	sid := e.session(e.c, "admin")
	args, _ := json.Marshal(map[string]any{"description": "count", "prompt": "CHILD count", "run_in_background": false})
	first, _ := json.Marshal(map[string]any{"message": "first report 41"})
	second, _ := json.Marshal(map[string]any{"message": "verified report 42"})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^delegate$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Agent", Args: args}}},
			{Text: []string{"parent done"}},
		}},
		{Name: "child", Match: "^CHILD count", Steps: []fake.ScriptStep{{Text: []string{"beside the call"}, ToolCalls: []fake.ToolCall{{ID: "h1", Name: "SubagentHandback", Args: first}}}}},
		{Name: "continued", Match: "SubagentStop hook feedback", Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{{ID: "h2", Name: "SubagentHandback", Args: second}}}}},
		{Name: "notice", Match: "<task-notification>", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}},
	}})
	if tr := e.run(e.c, sid, "delegate"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	waitFor(t, "subagent.completed", func() bool { return len(e.events(sid, "subagent.completed")) == 1 })
	if n := len(e.d.Fake().RequestsFor("continued")); n != 1 {
		for _, r := range []string{"parent", "child"} {
			for _, q := range e.d.Fake().RequestsFor(r) {
				var names []string
				for _, td := range q.Tools {
					names = append(names, td.Name)
				}
				t.Logf("%s tools %v", r, names)
				for _, m := range q.Messages {
					t.Logf("  %s: %.300s %+v", m.Role, m.Text(), m.Blocks)
				}
			}
		}
		b, _ := os.ReadFile(logf)
		t.Logf("hook log: %s", b)
		t.Fatalf("continuation requests = %d", n)
	}
	b, _ := os.ReadFile(logf)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 2 || !strings.Contains(lines[0], `"last_assistant_message":"first report 41"`) {
		t.Fatalf("SubagentStop runs: %q", lines)
	}
	// The subagent runs in the background in an interactive session:
	// the parent reads its result in the task notification.
	waitFor(t, "the notification turn", func() bool { return len(e.d.Fake().RequestsFor("notice")) >= 1 })
	got := reqText(e.d.Fake().RequestsFor("notice")[0])
	if !strings.Contains(got, "verified report 42") || strings.Contains(got, "already reported") {
		t.Fatalf("the parent did not get the second report: %.3000s", got[max(0, len(got)-3000):])
	}
}
