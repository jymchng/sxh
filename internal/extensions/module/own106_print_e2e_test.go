package extmodule_test

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// OWN-106: a workflow agent a SubagentStop hook keeps going returns the
// text of its last turn (Claude Code 2.1.354, captures
// cc-2.1.354/print/workflow-agent-stop-hook.txt); one that gave its
// structured output is over, whatever the hook says.
func TestWorkflowAgentContinuedByStopHook(t *testing.T) {
	for _, c := range []struct{ name, opts, want string }{
		{"text", "{label:'x'}", "second words"},
		{"schema", "{label:'x', schema:{type:'object',properties:{a:{type:'string'}},required:['a']}}", `{"a":"x"}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			e := fullEnv(t, nil, func(cfg *config.Config) {
				cfg.Hooks.SubagentStop = hookList(config.HookSpec{Command: `case "$(cat)" in *'"stop_hook_active":true'*) exit 0;; esac; echo "go on" >&2; exit 2`})
			})
			sid := e.session(e.c, "admin")
			args, _ := json.Marshal(map[string]any{"script": "export const meta = {name: 'w', description: 'probe wf'}\nconst r = await agent('CHILD task', " + c.opts + ")\nreturn r"})
			child := fake.ScriptStep{Text: []string{"first words"}}
			if c.name == "schema" {
				child = fake.ScriptStep{ToolCalls: []fake.ToolCall{{ID: "s1", Name: "StructuredOutput", Args: []byte(`{"a":"x"}`)}}}
			}
			e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
				{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{{ID: "w1", Name: "Workflow", Args: args}}}, {Text: []string{"launched"}}}},
				{Name: "continued", Match: "SubagentStop hook feedback", Steps: []fake.ScriptStep{{Text: []string{"second words"}}}},
				{Name: "child", Match: "(?s)computed task.*CHILD", Steps: []fake.ScriptStep{child}},
				{Name: "notice", Match: "task-notification", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}},
			}})
			e.run(e.c, sid, "go")
			waitFor(t, "the notification turn", func() bool { return len(e.d.Fake().RequestsFor("notice")) > 0 })
			got := reqText(e.d.Fake().RequestsFor("notice")[0])
			quoted, _ := json.Marshal(c.want)
			if !strings.Contains(got, strings.Trim(string(quoted), `"`)) {
				t.Errorf("the workflow's result lacks %s: %s", c.want, got)
			}
			if n := len(e.d.Fake().RequestsFor("continued")); (n == 1) != (c.name == "text") {
				t.Errorf("%d continuations", n)
			}
		})
	}
}

// OWN-106: what a UserPromptSubmit hook leaves of the prompt it stops or
// blocks (Claude Code 2.1.354, captures
// cc-2.1.354/print/prompt-hook.txt).
func TestPromptHookLeaves(t *testing.T) {
	t.Parallel()
	const hook = `case "$(cat)" in *stop-it*) echo '{"continue":false,"stopReason":"cmd stop"}';; *block-it*) echo '{"decision":"block","reason":"cmd block"}';; esac`
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.UserPromptSubmit = hookList(config.HookSpec{Command: hook})
	}})
	sid := e.session(e.c, "admin")
	type content struct {
		Text string `json:"text"`
		Kind string `json:"kind"`
		Hook *struct {
			Kind      string `json:"kind"`
			Reason    string `json:"reason"`
			ReasonAt  int    `json:"reason_at"`
			ReasonEnd int    `json:"reason_end"`
			PromptAt  int    `json:"prompt_at"`
			Kept      bool   `json:"kept"`
		} `json:"prompt_hook"`
	}
	last := func() (out content) {
		var page struct {
			Items []struct {
				Type    string          `json:"type"`
				Content json.RawMessage `json:"content"`
			} `json:"items"`
		}
		if err := e.c.Do(context.Background(), "conversation.list", map[string]any{"session_id": sid, "limit": 100}, &page); err != nil {
			t.Fatal(err)
		}
		for _, it := range page.Items {
			var c content
			if it.Type == "system" && json.Unmarshal(it.Content, &c) == nil && c.Hook != nil {
				out = c
			}
		}
		return out
	}
	if tr := e.run(e.c, sid, "stop-it now"); tr.Metadata["prompt_hook"] != "stopped" {
		t.Fatalf("metadata %v", tr.Metadata)
	}
	if c := last(); c.Text != "Operation stopped by hook: cmd stop" || c.Kind != "prompt_hook" || c.Hook.Reason != "cmd stop" || c.Hook.ReasonAt != 27 || !c.Hook.Kept {
		t.Errorf("stopped: %+v %+v", c, c.Hook)
	}
	if tr := e.run(e.c, sid, "block-it"); tr.Metadata["prompt_hook"] != "blocked" {
		t.Fatalf("metadata %v", tr.Metadata)
	}
	if c := last(); c.Hook.Reason != "cmd block" || c.Hook.ReasonAt != 44 || c.Hook.ReasonEnd != 53 || c.Hook.PromptAt != 72 || c.Hook.Kept {
		t.Errorf("blocked: %+v %+v", c, c.Hook)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	e.run(e.c, sid, "a third prompt")
	got := reqText(e.d.Fake().Requests()[0])
	if !strings.Contains(got, "stop-it now") || !strings.Contains(got, "The text below is the output of a hook, not a message from the user.\\nOperation stopped by hook: cmd stop") || strings.Contains(got, "block-it") {
		t.Errorf("the next request: %s", got)
	}
}
