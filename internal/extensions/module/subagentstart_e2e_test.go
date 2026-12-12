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

// SubagentStart hooks run every time a subagent starts running, at its
// spawn and when a message resumes it, as in Claude Code; their context
// stays with the subagent and is not repeated while its history holds
// it. SubagentStop hooks get background_tasks and session_crons, and
// also run when a side question of the session ends.
func TestSubagentStartOnEveryStart(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	startLog, stopLog := filepath.Join(dir, "start.jsonl"), filepath.Join(dir, "stop.jsonl")
	startCmd := `in=$(cat); printf '%s\n' "$in" >> '` + startLog + `'; printf '%s' '{"hookSpecificOutput":{"hookEventName":"SubagentStart","additionalContext":"ctx-xyz-77"}}'`
	stopCmd := `in=$(cat); printf '%s\n' "$in" >> '` + stopLog + `'`
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.SubagentStart = hookList(config.HookSpec{Command: startCmd})
		c.Hooks.SubagentStop = hookList(config.HookSpec{Command: stopCmd})
	})
	sid := e.session(e.c, "admin")
	args, _ := json.Marshal(map[string]any{"description": "count", "prompt": "CHILD count", "run_in_background": true})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^delegate$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Agent", Args: args}}},
			{Text: []string{"parent done"}},
		}},
		{Name: "child", Match: "^CHILD", Steps: []fake.ScriptStep{{Text: []string{"first answer"}}}},
		{Name: "resumed", Match: "again-please", Steps: []fake.ScriptStep{{Text: []string{"second answer"}}}},
		{Name: "side", Match: "side-q-55", Steps: []fake.ScriptStep{{Text: []string{"a side answer"}}}},
		{Name: "notice", Match: "<summary>Agent \"", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}},
	}})
	lines := func(path string) []string {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil
		}
		return strings.Split(strings.TrimSpace(string(raw)), "\n")
	}
	if tr := e.run(e.c, sid, "delegate"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	waitFor(t, "the first run ends", func() bool { return len(e.events(sid, "subagent.completed")) == 1 })
	waitFor(t, "the first SubagentStop", func() bool { return len(lines(stopLog)) == 1 })
	if got := lines(startLog); len(got) != 1 || !strings.Contains(got[0], `"agent_type":"general-purpose"`) {
		t.Fatalf("SubagentStart at the spawn: %v", got)
	}
	first := e.d.Fake().RequestsFor("child")
	if len(first) != 1 || strings.Count(reqText(first[0]), "SubagentStart hook additional context: ctx-xyz-77") != 1 {
		t.Fatalf("the child's first request lacks the hook context: %d", len(first))
	}
	stop := lines(stopLog)[0]
	for _, want := range []string{`"hook_event_name":"SubagentStop"`, `"background_tasks":[`, `"session_crons":[`, `"last_assistant_message":"first answer"`} {
		if !strings.Contains(stop, want) {
			t.Fatalf("SubagentStop input lacks %s: %s", want, stop)
		}
	}

	// A message resumes the subagent: SubagentStart runs again; the
	// context its history still holds is not added a second time.
	child, _ := e.events(sid, "subagent.completed")[0]["child_session_id"].(string)
	if err := e.c.Do(context.Background(), "session.send_message", map[string]any{"to_session_id": child, "text": "again-please", "wake": true}, nil); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if t.Failed() {
			for _, r := range e.d.Fake().Requests() {
				txt := reqText(r)
				if len(txt) > 300 {
					txt = txt[len(txt)-300:]
				}
				t.Logf("request tail: %s", txt)
			}
			t.Logf("start log: %v", lines(startLog))
			t.Logf("child turns: %v %v", e.events(child, "turn.started"), e.events(child, "turn.failed"))
			t.Logf("child msgs: %v %v", e.events(child, "message.received"), e.events(child, "message.failed"))
		}
	}()
	waitFor(t, "the resumed run", func() bool { return len(e.d.Fake().RequestsFor("resumed")) == 1 })
	waitFor(t, "SubagentStart at the resume", func() bool { return len(lines(startLog)) == 2 })
	if n := strings.Count(reqText(e.d.Fake().RequestsFor("resumed")[0]), "SubagentStart hook additional context: ctx-xyz-77"); n != 1 {
		t.Fatalf("the hook context appears %d times in the resumed request, want 1", n)
	}
	waitFor(t, "the second SubagentStop", func() bool { return len(lines(stopLog)) == 2 })

	// A side question is an agent of its own in Claude Code: its end
	// runs the SubagentStop hooks, without an agent type.
	var side struct {
		Answer string `json:"answer"`
	}
	if err := e.c.Do(context.Background(), "session.side_query", map[string]any{"session_id": sid, "question": "side-q-55", "query_id": "q-side-1"}, &side); err != nil || side.Answer != "a side answer" {
		t.Fatalf("side query: %v %+v", err, side)
	}
	waitFor(t, "SubagentStop of the side question", func() bool { return len(lines(stopLog)) == 3 })
	// The input's own agent_type is checked, not the text: its
	// background_tasks may still list the resumed subagent, with its type.
	last := lines(stopLog)[2]
	var in map[string]any
	if err := json.Unmarshal([]byte(last), &in); err != nil {
		t.Fatalf("SubagentStop of the side question: %v: %s", err, last)
	}
	if _, typed := in["agent_type"]; in["agent_id"] != "q-side-1" || in["last_assistant_message"] != "a side answer" || typed {
		t.Fatalf("SubagentStop of the side question: %s", last)
	}
}

// A side question (/btw) ends after its one answer, as in Claude Code,
// where it is a single-turn agent with every tool refused: a SubagentStop
// hook that blocks or adds context changes nothing, and no second model
// request is made.
func TestSideQuestionIgnoresSubagentStopAnswer(t *testing.T) {
	t.Parallel()
	stopLog := filepath.Join(t.TempDir(), "stop.jsonl")
	stopCmd := `cat >> '` + stopLog + `'; echo; printf '%s' '{"decision":"block","reason":"keep going","hookSpecificOutput":{"hookEventName":"SubagentStop","additionalContext":"more please"}}'`
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.SubagentStop = hookList(config.HookSpec{Command: stopCmd})
	})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "side", Match: "side-q-77", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"the side answer"}}}},
	}})
	var side struct {
		Answer string `json:"answer"`
	}
	if err := e.c.Do(context.Background(), "session.side_query", map[string]any{"session_id": sid, "question": "side-q-77", "query_id": "q-side-2"}, &side); err != nil || side.Answer != "the side answer" {
		t.Fatalf("side query: %v %+v", err, side)
	}
	waitFor(t, "SubagentStop of the side question", func() bool {
		raw, _ := os.ReadFile(stopLog)
		return strings.Contains(string(raw), `"agent_id":"q-side-2"`)
	})
	if n := len(e.d.Fake().RequestsFor("side")); n != 1 {
		t.Fatalf("model requests for the side question = %d, want 1", n)
	}
}
