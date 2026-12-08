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
	"github.com/sxh-io/sxh/pkg/client"
)

// EXT-HOOKS-35: PostToolUseFailure and PostToolBatch (Claude Code
// 2.1.337): a failed call's hook gets the error and its context reaches
// the model after the result; the batch hook runs once with every call
// and its context reaches the model once.
func TestToolFailureAndBatchHooks(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.PostToolUseFailure = hookList(log.spec("Failure", "Read", `echo '{"hookSpecificOutput":{"hookEventName":"PostToolUseFailure","additionalContext":"FAILURE-NOTE"}}'`))
		c.Hooks.PostToolUse = hookList(log.spec("Post", "", ""))
		c.Hooks.PostToolBatch = hookList(log.spec("Batch", "", `echo '{"hookSpecificOutput":{"hookEventName":"PostToolBatch","additionalContext":"BATCH-NOTE"}}'`))
	})
	sid := e.session(e.c, "admin")
	missing, _ := json.Marshal(map[string]any{"file_path": filepath.Join(e.ws, "missing.txt")})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^read it$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "r1", Name: "Read", Args: missing}}},
			{Text: []string{"done"}},
		}},
	}})
	if tr := e.run(e.c, sid, "read it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	f := log.wait("Failure", 1)[0]
	if f["hook_event_name"] != "PostToolUseFailure" || f["tool_name"] != "Read" || f["tool_use_id"] != "r1" ||
		f["is_interrupt"] != false || !strings.Contains(f["error"].(string), "does not exist") {
		t.Fatalf("PostToolUseFailure payload %v", f)
	}
	if got := log.read("Post"); len(got) != 0 {
		t.Fatalf("PostToolUse ran for a failed call: %v", got)
	}
	b := log.wait("Batch", 1)[0]
	calls, _ := b["tool_calls"].([]any)
	if b["hook_event_name"] != "PostToolBatch" || len(calls) != 1 || calls[0].(map[string]any)["tool_use_id"] != "r1" {
		t.Fatalf("PostToolBatch payload %v", b)
	}
	reqs := e.d.Fake().RequestsFor("parent")
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	text := reqText(reqs[1])
	if !strings.Contains(text, "PostToolUseFailure:Read hook additional context: FAILURE-NOTE") ||
		!strings.Contains(text, "PostToolBatch hook additional context: BATCH-NOTE") {
		t.Fatalf("second request lacks the hook contexts:\n%s", text)
	}
}

// A PostToolBatch hook that exits 2 stops the loop: no further model
// request; the turn ends.
func TestPostToolBatchStops(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.PostToolBatch = hookList(config.HookSpec{Command: "echo enough >&2; exit 2"})
	})
	sid := e.session(e.c, "admin")
	in, _ := json.Marshal(map[string]any{"file_path": filepath.Join(e.ws, "missing.txt")})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^go$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "r1", Name: "Read", Args: in}}},
			{Text: []string{"never"}},
		}},
	}})
	if tr := e.run(e.c, sid, "go"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if n := len(e.d.Fake().RequestsFor("parent")); n != 1 {
		t.Fatalf("model requests after a stopping PostToolBatch hook = %d, want 1", n)
	}
}

// UserPromptExpansion runs for a user-typed command with Claude Code's
// payload; exit 2 stops the turn with its text.
func TestUserPromptExpansionHook(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	e := fullEnv(t, map[string]string{
		".sxh/commands/x.md": "---\ndescription: Command x\n---\nReply XMARK $ARGUMENTS\n",
	}, func(c *config.Config) {
		c.Hooks.UserPromptExpansion = hookList(log.spec("Expansion", "x", "echo nope >&2; exit 2"))
	})
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	tr := e.invoke(sid, "x", "hello", client.SubmitOptions{})
	got := e.waitTurn(sid, tr.ID)
	if got.Status != "CANCELLED" || !strings.Contains(got.Error, "UserPromptExpansion operation blocked by hook:\nnope") || !strings.Contains(got.Error, "Original prompt: /x hello") {
		t.Fatalf("turn = %+v", got)
	}
	p := log.wait("Expansion", 1)[0]
	if p["expansion_type"] != "slash_command" || p["command_name"] != "x" || p["command_args"] != "hello" || p["prompt"] != "/x hello" {
		t.Fatalf("UserPromptExpansion payload %v", p)
	}
}

// PreModelSwitch refuses a model change with Claude Code's text;
// PostModelSwitch runs after an accepted one.
func TestModelSwitchHooks(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.PreModelSwitch = hookList(log.spec("Pre", "blocked-model", "echo too costly >&2; exit 2"), log.spec("PreAll", "", ""))
		c.Hooks.PostModelSwitch = hookList(log.spec("Post", "", ""))
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "model": "blocked-model"}, nil)
	if err == nil || !strings.Contains(err.Error(), "Model switch to blocked-model was blocked by a PreModelSwitch hook: too costly") {
		t.Fatalf("blocked switch: %v", err)
	}
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "model": "other-model"}, nil); err != nil {
		t.Fatal(err)
	}
	post := log.wait("Post", 1)[0]
	if post["to_model"] != "other-model" || post["from_model"] == "" || post["source"] != "command" {
		t.Fatalf("PostModelSwitch payload %v", post)
	}
}

// PreSkillShellCommand blocks a command's inline shell command: the
// text says so and the command does not run.
func TestPreSkillShellCommandHook(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	e := fullEnv(t, map[string]string{
		".sxh/commands/sh.md": "---\ndescription: Shell\n---\nDate: !`touch ran-marker`\n",
	}, func(c *config.Config) {
		c.Hooks.PreSkillShellCommand = hookList(log.spec("PreSkill", "Bash", "echo not here >&2; exit 2"))
	})
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	r, err := e.c.CommandsRenderWith(ctx, sid, "sh", "", client.RenderOptions{Invocation: true, RunShell: true})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.Prompt, "[not run: blocked by hook: not here]") {
		t.Fatalf("prompt %q", r.Prompt)
	}
	if _, err := os.Stat(filepath.Join(e.ws, "ran-marker")); err == nil {
		t.Fatal("the blocked command ran")
	}
	p := log.wait("PreSkill", 1)[0]
	in, _ := p["tool_input"].(map[string]any)
	if p["tool_name"] != "Bash" || in["command"] != "touch ran-marker" || p["command_name"] != "sh" || p["invoked_by"] != "user" {
		t.Fatalf("PreSkillShellCommand payload %v", p)
	}
}

// Interrupt runs (and Stop does not) when the user stops a turn.
func TestInterruptHook(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.Interrupt = hookList(log.spec("Interrupt", "user", ""))
		c.Hooks.Stop = hookList(log.spec("Stop", "", ""))
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "held", Match: "^wait$", Steps: []fake.ScriptStep{{Text: []string{"..."}, Hold: "held"}}},
	}})
	tr, err := e.c.TurnSubmitWith(ctx, sid, "wait", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := e.d.Fake().WaitHeld(ctx, "held"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnCancel(ctx, sid, tr.ID); err != nil {
		t.Fatal(err)
	}
	p := log.wait("Interrupt", 1)[0]
	if p["source"] != "user" || p["reason"] != "stop" || p["hook_event_name"] != "Interrupt" {
		t.Fatalf("Interrupt payload %v", p)
	}
	if got := log.read("Stop"); len(got) != 0 {
		t.Fatalf("Stop ran on an interrupt: %v", got)
	}
}
