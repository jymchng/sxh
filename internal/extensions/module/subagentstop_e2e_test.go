package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// TestSubagentStopHookBlockContinues (EXT-01): a SubagentStop hook that
// exits 2 makes the subagent go on: "SubagentStop hook feedback:\n
// [<command>]: <stderr>" is the child's next input, the second run of
// the hook gets stop_hook_active: true, and the parent receives the
// result of the continued turn, once (foreground tool result, or the
// task notification of a background child).
func TestSubagentStopHookBlockContinues(t *testing.T) {
	for _, background := range []bool{false, true} {
		name := "foreground"
		if background {
			name = "background"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			logf := filepath.Join(dir, "substop.jsonl")
			cmd := `in=$(cat); printf '%s\n' "$in" >> '` + logf + `'; case "$in" in *'"stop_hook_active":true'*) exit 0;; esac; echo "verify the numbers" >&2; exit 2`
			e := fullEnv(t, nil, func(c *config.Config) {
				c.Hooks.SubagentStop = hookList(config.HookSpec{Command: cmd})
			})
			sid := e.session(e.c, "admin")
			// Driven as by -p, where run_in_background: false runs the
			// subagent in the foreground.
			if err := e.c.Do(context.Background(), "session.configure", map[string]any{"session_id": sid, "entrypoint": "sdk-cli"}, nil); err != nil {
				t.Fatal(err)
			}
			args, _ := json.Marshal(map[string]any{"description": "count", "prompt": "CHILD count", "run_in_background": background})
			e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
				{Name: "parent", Match: "^delegate$", Steps: []fake.ScriptStep{
					{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Agent", Args: args}}},
					{Text: []string{"parent done"}},
				}},
				{Name: "child", Match: "^CHILD", Steps: []fake.ScriptStep{{Text: []string{"first draft 41"}}}},
				{Name: "continued", Match: "SubagentStop hook feedback", Steps: []fake.ScriptStep{{Text: []string{"verified 42"}}}},
				{Name: "notice", Match: "<summary>Agent \"", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}},
			}})
			if tr := e.run(e.c, sid, "delegate"); tr.Status != "COMPLETED" {
				t.Fatalf("turn = %+v", tr)
			}
			defer func() {
				if t.Failed() {
					for _, r := range []string{"parent", "child", "continued", "notice"} {
						t.Logf("%s: %d", r, len(e.d.Fake().RequestsFor(r)))
					}
					for _, ty := range []string{"subagent.started", "subagent.completed", "hook.executed", "hook.stop_overridden"} {
						t.Logf("%s: %v", ty, e.events(sid, ty))
					}
				}
			}()
			waitFor(t, "subagent.completed", func() bool { return len(e.events(sid, "subagent.completed")) == 1 })
			cont := e.d.Fake().RequestsFor("continued")
			if len(cont) != 1 {
				t.Fatalf("continuation requests = %d", len(cont))
			}
			if txt := reqText(cont[0]); !strings.Contains(txt, "SubagentStop hook feedback:\\n[") || !strings.Contains(txt, "verify the numbers") {
				t.Fatalf("continuation input: %s", txt)
			}
			done := e.events(sid, "subagent.completed")[0]
			if p, _ := done["result_preview"].(string); !strings.Contains(p, "verified 42") {
				t.Fatalf("subagent.completed = %v", done)
			}
			var got string
			if background {
				waitFor(t, "the notification turn", func() bool { return len(e.d.Fake().RequestsFor("notice")) == 1 })
				got = reqText(e.d.Fake().RequestsFor("notice")[0])
			} else {
				got = reqText(e.d.Fake().RequestsFor("parent")[1])
			}
			if !strings.Contains(got, "verified 42") {
				t.Fatalf("the parent did not get the continued result: %s", got)
			}
			b, _ := os.ReadFile(logf)
			lines := strings.Split(strings.TrimSpace(string(b)), "\n")
			if len(lines) != 2 || !strings.Contains(lines[0], `"stop_hook_active":false`) || !strings.Contains(lines[1], `"stop_hook_active":true`) {
				t.Fatalf("SubagentStop runs: %q", lines)
			}
			if n := len(e.events(sid, "subagent.started")); n != 1 {
				t.Fatalf("subagent.started = %d (the continuation must not start a new run)", n)
			}
		})
	}
}
