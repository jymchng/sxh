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

// TestTeammateIdleHook (AGENT-16, EXT-01; Claude Code 2.1.337, bundle:
// hoi runs the hooks in the teammate's stop phase, nCa words a block):
// with agent teams on, a teammate whose turn completed runs the
// TeammateIdle hooks with teammate_name and team_name. Exit code 2 keeps
// it working, "TeammateIdle hook feedback:\n[<command>]: <stderr>" as
// its next input, and the lead is told it is idle only once it really
// stops; exit code 0 lets it go idle; continue: false lets it go idle
// whatever another hook said.
func TestTeammateIdleHook(t *testing.T) {
	const logLine = `in=$(cat); printf '%s\n' "$in" >> "$LOG"; `
	cases := []struct {
		name      string
		hooks     []string
		runs      int  // hook runs logged
		continued bool // the teammate went on with the hook's message
		result    string
	}{
		{name: "exit 2 keeps it working", runs: 2, continued: true, result: "checked 42",
			hooks: []string{logLine + `if [ -e "$LOG.seen" ]; then exit 0; fi; : > "$LOG.seen"; echo "check the tests" >&2; exit 2`}},
		{name: "exit 0 lets it go idle", runs: 1, result: "first draft 41",
			hooks: []string{logLine + `exit 0`}},
		{name: "continue false ends it", runs: 1, result: "first draft 41",
			hooks: []string{logLine + `echo "never mind" >&2; exit 2`, `echo '{"continue": false, "stopReason": "enough for now"}'`}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			logf := filepath.Join(t.TempDir(), "idle.jsonl")
			var specs []config.HookSpec
			for _, cmd := range tc.hooks {
				specs = append(specs, config.HookSpec{Command: "LOG='" + logf + "'; " + cmd})
			}
			e := fullEnv(t, nil, func(c *config.Config) {
				c.Agents.AgentTeams = true
				c.Hooks.TeammateIdle = hookList(specs...)
			})
			sid := e.session(e.c, "admin")
			args, _ := json.Marshal(map[string]any{"description": "Count", "prompt": "COUNT the things", "name": "mate"})
			e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
				{Name: "lead", Match: "^launch$", Steps: []fake.ScriptStep{
					{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Agent", Args: args}}},
					{Text: []string{"spawned"}},
				}},
				{Name: "mate", Match: `^<teammate-message teammate_id="team-lead" summary="Count">`, Steps: []fake.ScriptStep{{Text: []string{"first draft 41"}}}},
				{Name: "continued", Match: "TeammateIdle hook feedback", Steps: []fake.ScriptStep{{Text: []string{"checked 42"}}}},
				{Name: "peer", Match: "^Another Claude session sent a message:", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"ack"}}}},
			}})
			if tr := e.run(e.c, sid, "launch"); tr.Status != "COMPLETED" {
				t.Fatalf("turn = %+v", tr)
			}
			defer func() {
				if t.Failed() {
					for _, r := range []string{"lead", "mate", "continued", "peer"} {
						t.Logf("%s: %d", r, len(e.d.Fake().RequestsFor(r)))
					}
					for _, ty := range []string{"team.message", "hook.executed", "hook.stop_overridden"} {
						t.Logf("%s: %v", ty, e.events(sid, ty))
					}
				}
			}()
			// The lead is told once, with the result of the turn the
			// teammate really stopped on.
			waitFor(t, "the idle notification", func() bool { return len(e.d.Fake().RequestsFor("peer")) >= 1 })
			peer := reqText(e.d.Fake().RequestsFor("peer")[0])
			if !strings.Contains(peer, `idle_notification`) || !strings.Contains(peer, tc.result) {
				t.Fatalf("the lead's delivery: %s", peer)
			}
			if tc.continued && strings.Contains(peer, "first draft 41") {
				t.Fatalf("the lead was told of the turn the hook blocked: %s", peer)
			}
			if n := len(e.events(sid, "team.message")); n != 1 {
				t.Fatalf("team.message events in the lead's log = %d, want 1", n)
			}
			cont := e.d.Fake().RequestsFor("continued")
			if tc.continued {
				if len(cont) != 1 {
					t.Fatalf("continuation requests = %d", len(cont))
				}
				txt := reqText(cont[0])
				if !strings.Contains(txt, "\\nTeammateIdle hook feedback:\\n[") || !strings.Contains(txt, "]: check the tests") || !strings.Contains(txt, "The text below is the output of a hook") {
					t.Fatalf("continuation input: %s", txt)
				}
			} else if len(cont) != 0 {
				t.Fatalf("the teammate went on: %s", reqText(cont[0]))
			}
			b, _ := os.ReadFile(logf)
			lines := strings.Split(strings.TrimSpace(string(b)), "\n")
			if len(lines) != tc.runs {
				t.Fatalf("TeammateIdle runs: %q", lines)
			}
			for _, l := range lines {
				var in map[string]any
				if err := json.Unmarshal([]byte(l), &in); err != nil {
					t.Fatalf("hook input %q: %v", l, err)
				}
				team, _ := in["team_name"].(string)
				if in["hook_event_name"] != "TeammateIdle" || in["teammate_name"] != "mate" || !strings.HasPrefix(team, "session-") || len(team) != len("session-")+8 {
					t.Fatalf("hook input: %v", in)
				}
			}
			if n := len(e.events(sid, "subagent.started")); n != 1 {
				t.Fatalf("subagent.started = %d (the continuation must not start a new run)", n)
			}
		})
	}
}
