package extmodule_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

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

// CwdChanged runs when the shell's directory changes (old_cwd, new_cwd);
// its watchPaths make FileChanged watch those files; FileChanged runs
// on a change with file_path and event, its matcher the base name.
func TestCwdAndFileChangedHooks(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	var ws string
	e := fullEnv(t, map[string]string{"sub/.envrc": "A=1\n"}, func(c *config.Config) {
		c.Hooks.CwdChanged = hookList(log.spec("Cwd", "", `printf '{"hookSpecificOutput":{"hookEventName":"CwdChanged","watchPaths":["%s"]}}' "$(pwd)/watched.txt"`))
		c.Hooks.FileChanged = hookList(log.spec("File", ".envrc|watched.txt", ""))
	})
	ws = e.ws
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "settings": `{"permissions":{"allow":["Bash"]}}`}, nil); err != nil {
		t.Fatal(err)
	}
	cd, _ := json.Marshal(map[string]any{"command": "cd sub"})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "p", Match: "^move$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "b1", Name: "Bash", Args: cd}}},
			{Text: []string{"moved"}},
		}},
	}})
	if tr := e.run(e.c, sid, "move"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	p := log.wait("Cwd", 1)[0]
	if p["hook_event_name"] != "CwdChanged" || p["old_cwd"] != ws || p["new_cwd"] != filepath.Join(ws, "sub") {
		t.Fatalf("CwdChanged payload %v", p)
	}
	// The watcher takes its first look, then sees the changes.
	time.Sleep(1500 * time.Millisecond)
	// Matcher names are relative to the working directory (now sub).
	if err := os.WriteFile(filepath.Join(ws, "sub", ".envrc"), []byte("A=2\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, "sub", "watched.txt"), []byte("new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got := log.wait("File", 2)
	seen := map[string]string{}
	for _, f := range got {
		seen[f["file_path"].(string)] = f["event"].(string)
	}
	if seen[filepath.Join(ws, "sub", ".envrc")] != "change" || seen[filepath.Join(ws, "sub", "watched.txt")] != "add" {
		t.Fatalf("FileChanged payloads %v", got)
	}
	if err := os.Remove(filepath.Join(ws, "sub", "watched.txt")); err != nil {
		t.Fatal(err)
	}
	if u := log.wait("File", 3)[2]; u["event"] != "unlink" || u["file_path"] != filepath.Join(ws, "sub", "watched.txt") {
		t.Fatalf("unlink payload %v", u)
	}
}

// FileChanged as Claude Code's chokidar watcher: a watchPaths directory
// is watched with its tree; a file written in two parts is reported
// once, after its size held (awaitWriteFinish); a removal is "unlink".
func TestFileChangedWatchesTrees(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	e := fullEnv(t, map[string]string{"sub/tree/keep.txt": "x\n"}, func(c *config.Config) {
		c.Hooks.CwdChanged = hookList(log.spec("Cwd", "", `printf '{"hookSpecificOutput":{"hookEventName":"CwdChanged","watchPaths":["%s"]}}' "$(pwd)/tree"`))
		c.Hooks.FileChanged = hookList(log.spec("File", "", ""))
	})
	ws := e.ws
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "settings": `{"permissions":{"allow":["Bash"]}}`}, nil); err != nil {
		t.Fatal(err)
	}
	cd, _ := json.Marshal(map[string]any{"command": "cd sub"})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "p", Match: "^move$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "b1", Name: "Bash", Args: cd}}},
			{Text: []string{"moved"}},
		}},
	}})
	if tr := e.run(e.c, sid, "move"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	log.wait("Cwd", 1)
	time.Sleep(1500 * time.Millisecond)
	tree := filepath.Join(ws, "sub", "tree")
	if err := os.MkdirAll(filepath.Join(tree, "deep"), 0o755); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	f, err := os.Create(filepath.Join(tree, "deep", "b.txt"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = f.WriteString("part one\n")
	time.Sleep(300 * time.Millisecond)
	_, _ = f.WriteString("part two\n")
	f.Close()
	got := log.wait("File", 1)
	if got[0]["event"] != "add" || got[0]["file_path"] != filepath.Join(tree, "deep", "b.txt") {
		t.Fatalf("add payload %v", got[0])
	}
	if err := os.Remove(filepath.Join(tree, "keep.txt")); err != nil {
		t.Fatal(err)
	}
	got = log.wait("File", 2)
	if got[1]["event"] != "unlink" || got[1]["file_path"] != filepath.Join(tree, "keep.txt") {
		t.Fatalf("payloads %v", got)
	}
	time.Sleep(time.Second)
	if n := len(log.read("File")); n != 2 {
		t.Fatalf("%d FileChanged runs, want 2 (one per settled write): %v", n, log.read("File"))
	}
}

// DirectoryAdded runs after /add-dir (source slash_command); its
// systemMessage reaches the model on the next call.
func TestDirectoryAddedHook(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	extra := t.TempDir()
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.DirectoryAdded = hookList(log.spec("Dir", "slash_command", `echo '{"systemMessage":"DIR-NOTE"}'`))
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	if err := e.c.Do(ctx, "session.add_dir", map[string]any{"session_id": sid, "path": extra}, nil); err != nil {
		t.Fatal(err)
	}
	p := log.wait("Dir", 1)[0]
	if p["hook_event_name"] != "DirectoryAdded" || p["source"] != "slash_command" || p["directory"] == "" {
		t.Fatalf("DirectoryAdded payload %v", p)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "n", Match: "^next$", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}}}})
	time.Sleep(200 * time.Millisecond)
	e.run(e.c, sid, "next")
	reqs := e.d.Fake().RequestsFor("n")
	if len(reqs) == 0 || !strings.Contains(reqText(reqs[0]), "DirectoryAdded hook: DIR-NOTE") {
		t.Fatal("the DirectoryAdded systemMessage did not reach the model")
	}
}

// MessageDisplay: a hook's displayContent replaces an assistant
// message on screen only (hook.message_display); the stored message is
// unchanged.
func TestMessageDisplayHook(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.MessageDisplay = hookList(log.spec("Display", "", `echo '{"hookSpecificOutput":{"hookEventName":"MessageDisplay","displayContent":"SHOWN"}}'`))
	})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "m", Match: "^hi$", Steps: []fake.ScriptStep{{Text: []string{"ORIGINAL"}}}}}})
	e.run(e.c, sid, "hi")
	p := log.wait("Display", 1)[0]
	if p["delta"] != "ORIGINAL" || p["final"] != true || p["index"] != float64(0) || p["message_id"] == "" {
		t.Fatalf("MessageDisplay payload %v", p)
	}
	var evs []map[string]any
	waitFor(t, "hook.message_display", func() bool {
		evs = e.events(sid, "hook.message_display")
		return len(evs) > 0
	})
	if evs[0]["display_content"] != "SHOWN" || evs[0]["item_id"] != p["message_id"] {
		t.Fatalf("hook.message_display %v", evs[0])
	}
}

// PreModelSwitch "ask": an interactive session is refused with -32004
// data reason confirm_required (Claude Code's "(run /model to confirm)"
// text); sent again with confirm_model_switch the switch is made and the
// hooks do not run again. A block wins over an ask.
func TestModelSwitchHookAsk(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	askOut := `echo '{"hookSpecificOutput":{"hookEventName":"PreModelSwitch","permissionDecision":"ask","permissionDecisionReason":"costly model"}}'`
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.PreModelSwitch = hookList(log.spec("Ask", "costly|both", askOut), log.spec("Deny", "both", "echo nope >&2; exit 2"))
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "model": "costly"}, nil)
	var re *client.RPCError
	if !errors.As(err, &re) || re.Code != -32004 ||
		re.Message != "Model switch to costly was blocked by a PreModelSwitch hook: costly model (run /model to confirm)" {
		t.Fatalf("ask: %v", err)
	}
	if d, _ := re.Data.(map[string]any); d["reason"] != "confirm_required" || d["message"] != "costly model" || d["model"] != "costly" {
		t.Fatalf("ask data %v", re.Data)
	}
	runs := len(log.read("Ask"))
	if err := e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "model": "costly", "confirm_model_switch": true}, nil); err != nil {
		t.Fatal(err)
	}
	if len(log.read("Ask")) != runs {
		t.Fatal("the hooks ran again for a confirmed switch")
	}
	s, err := e.c.SessionGet(ctx, sid)
	if err != nil || s.Config["model"] != "costly" {
		t.Fatalf("model not switched: %v %v", s.Config, err)
	}
	err = e.c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "model": "both"}, nil)
	if !errors.As(err, &re) || re.Message != "Model switch to both was blocked by a PreModelSwitch hook: nope" {
		t.Fatalf("block over ask: %v", err)
	}
}
