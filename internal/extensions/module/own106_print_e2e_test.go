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
			if err := e.c.Do(context.Background(), "session.configure", map[string]any{"session_id": sid, "permission_mode": "bypassPermissions"}, nil); err != nil {
				t.Fatal(err)
			}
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

// D354-39 and the tools of an agent's list: StructuredOutput stays with
// an agent whose tools list does not name it, and Grep is offered to one
// that names it without Bash (Claude Code 2.1.354, captures
// cc-2.1.354/print/agent-tools.txt).
func TestMainAgentToolsList(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, nil, nil)
	for tools, want := range map[string]string{`["Read","Grep"]`: "Read Grep StructuredOutput", `["Read","Grep","Bash"]`: "Read Bash StructuredOutput"} {
		sid := e.session(e.c, "admin")
		if err := e.c.Do(context.Background(), "session.configure", map[string]any{"session_id": sid, "settings": `{"agent":"narrow"}`,
			"agents": `{"narrow":{"description":"d","prompt":"p","tools":` + tools + `}}`, "json_schema": `{"type":"object","properties":{"a":{"type":"string"}}}`}, nil); err != nil {
			t.Fatal(err)
		}
		e.d.Fake().SetSteps(fake.ToolCallStep{CallID: "1", Tool: "StructuredOutput", Args: []byte(`{"a":"x"}`)})
		e.run(e.c, sid, "say hi")
		reqs := e.d.Fake().Requests()
		var names []string
		for _, d := range reqs[len(reqs)-1].Tools {
			if !strings.HasPrefix(d.Name, "mcp__") {
				names = append(names, d.Name)
			}
		}
		if got := strings.Join(names, " "); got != want {
			t.Errorf("%s: %s, want %s", tools, got, want)
		}
	}
}

// OWN-106: the tools of foreground and background subagents and the
// texts of calls to tools they do not have (Claude Code 2.1.354,
// captures cc-2.1.354/print/unavailable-tools.txt).
func TestSubagentToolsAndUnavailableTexts(t *testing.T) {
	t.Parallel()
	for _, background := range []bool{false, true} {
		e := fullEnv(t, nil, nil)
		sid := e.session(e.c, "admin")
		args, _ := json.Marshal(map[string]any{"description": "child", "prompt": "CHILD task", "subagent_type": "general-purpose", "run_in_background": background})
		e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
			{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{{ID: "a1", Name: "Agent", Args: args}}}, {Text: []string{"launched"}}}},
			{Name: "child", Match: "CHILD task", Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{
				{ID: "c1", Name: "AskUserQuestion", Args: []byte(`{}`)}, {ID: "c2", Name: "Workflow", Args: []byte(`{}`)}}}, {Text: []string{"child done"}}}},
			{Name: "notice", Match: "task-notification", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"noted"}}}},
		}})
		e.run(e.c, sid, "go")
		waitFor(t, "the child's second request", func() bool { return len(e.d.Fake().RequestsFor("child")) > 1 })
		reqs := e.d.Fake().RequestsFor("child")
		offered := map[string]bool{}
		for _, d := range reqs[0].Tools {
			offered[d.Name] = true
		}
		parent := map[string]bool{}
		for _, d := range e.d.Fake().RequestsFor("parent")[0].Tools {
			parent[d.Name] = true
		}
		if offered["ListAgents"] != (parent["ListAgents"] && !background) || offered["ReportFindings"] != (parent["ReportFindings"] && !background) || !offered["Bash"] || offered["Workflow"] || offered["AskUserQuestion"] {
			t.Errorf("background %v: tools %v", background, offered)
		}
		got := reqText(reqs[1])
		for _, name := range []string{"AskUserQuestion", "Workflow"} {
			want := "Error: No such tool available: " + name + ". " + name + " is not available inside subagents. Complete the task with the tools provided and return findings to the orchestrator."
			if !strings.Contains(got, want) {
				t.Errorf("background %v: no %q in %s", background, want, got)
			}
		}
	}
}
