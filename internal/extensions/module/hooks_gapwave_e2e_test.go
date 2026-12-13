package extmodule_test

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// hookInputs reads the hook inputs a test's hooks appended to a file, one
// JSON object a line.
func hookInputs(path, event string) []map[string]any {
	b, _ := os.ReadFile(path)
	var out []map[string]any
	for _, l := range strings.Split(string(b), "\n") {
		var m map[string]any
		if json.Unmarshal([]byte(l), &m) == nil && m["hook_event_name"] == event {
			out = append(out, m)
		}
	}
	return out
}

// TestHookInputModelAndSessionStartSources (05-hooks; Claude Code
// 2.1.346, probed): the tool and Stop hooks' input names the model and
// its context window after effort; SessionStart runs with source
// "compact" after a compaction (with model and the session's title),
// "fork" in a forked session and "clear" in the session /clear started;
// a hook's terminalSequence reaches the clients as an event.
func TestHookInputModelAndSessionStartSources(t *testing.T) {
	t.Parallel()
	logf := filepath.Join(t.TempDir(), "hooks.jsonl")
	logCmd := `cat >> '` + logf + `'; echo >> '` + logf + `'`
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.SessionStart = hookList(config.HookSpec{Command: logCmd})
		c.Hooks.PreToolUse = hookList(config.HookSpec{Matcher: "Read", Command: logCmd})
		c.Hooks.PostToolUse = hookList(config.HookSpec{Matcher: "Read", Command: logCmd + `; printf '{"hookSpecificOutput":{"hookEventName":"PostToolUse"},"terminalSequence":"\\u001b]0;built\\u0007"}'`})
		c.Hooks.Stop = hookList(config.HookSpec{Command: logCmd})
		c.Hooks.UserPromptSubmit = hookList(config.HookSpec{Command: `cat >/dev/null; echo '{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","sessionTitle":"Fix the parser"}}'`})
	})
	ctx := context.Background()
	e.write("note.txt", "a note\n")
	readArgs, _ := json.Marshal(map[string]any{"file_path": filepath.Join(e.ws, "note.txt")})
	sid := e.session(e.c, "admin")
	stream, err := e.c.Subscribe(ctx, sid, 0, 1024)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Unsubscribe()
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "tool", Match: "run it", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "b1", Name: "Read", Args: readArgs}}},
			{Text: []string{"done"}},
		}},
		{Name: "any", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"reply"}}}},
	}})
	if tr := e.run(e.c, sid, "run it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	for _, ev := range []string{"PreToolUse", "PostToolUse", "Stop"} {
		in := hookInputs(logf, ev)
		if len(in) == 0 {
			t.Fatalf("no %s input", ev)
		}
		cw, _ := in[0]["context_window"].(map[string]any)
		if m, _ := in[0]["model"].(string); m == "" || cw == nil || cw["context_window_size"] == nil {
			t.Fatalf("%s input lacks model or context_window: %v", ev, in[0])
		}
	}
	starts := hookInputs(logf, "SessionStart")
	if len(starts) != 1 || starts[0]["source"] != "startup" {
		t.Fatalf("SessionStart inputs = %v", starts)
	}
	if m, _ := starts[0]["model"].(string); m == "" {
		t.Fatalf("an interactive startup names no model: %v", starts[0])
	}
	if _, has := starts[0]["session_title"]; has {
		t.Fatalf("session_title without a title: %v", starts[0])
	}
	// The terminal sequence is passed on, re-encoded.
	deadline := time.After(20 * time.Second)
	for found := false; !found; {
		select {
		case env, ok := <-stream.C:
			if !ok {
				t.Fatal("stream closed before hook.terminal_sequence")
			}
			if env.Type != "hook.terminal_sequence" {
				continue
			}
			var p struct{ Sequence, Event string }
			if err := json.Unmarshal(env.Payload, &p); err != nil || p.Sequence != "\x1b]0;built\x07" || p.Event != "PostToolUse" {
				t.Fatalf("hook.terminal_sequence = %s (%v)", env.Payload, err)
			}
			found = true
		case <-deadline:
			t.Fatal("no hook.terminal_sequence event")
		}
	}

	// After a compaction: source "compact", with the model and the title
	// the UserPromptSubmit hook gave the session.
	ct, err := e.c.SessionCompact(ctx, sid, client.CompactOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if tr := e.waitTurn(sid, ct.ID); tr.Status != "COMPLETED" {
		t.Fatalf("compaction = %s (%s)", tr.Status, tr.Error)
	}
	starts = hookInputs(logf, "SessionStart")
	if len(starts) != 2 || starts[1]["source"] != "compact" || starts[1]["session_title"] != "Fix the parser" {
		t.Fatalf("SessionStart after a compaction = %v", starts)
	}
	if m, _ := starts[1]["model"].(string); m == "" {
		t.Fatalf("source compact names no model: %v", starts[1])
	}

	// A fork starts with source "fork".
	fork, err := e.c.SessionFork(ctx, sid, client.ForkOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.SessionAttach(ctx, fork.ID, "admin"); err != nil {
		t.Fatal(err)
	}
	if tr := e.run(e.c, fork.ID, "hello fork"); tr.Status != "COMPLETED" {
		t.Fatalf("fork turn = %s (%s)", tr.Status, tr.Error)
	}
	var forkStart map[string]any
	for _, s := range hookInputs(logf, "SessionStart") {
		if s["session_id"] == fork.ID {
			forkStart = s
		}
	}
	if forkStart == nil || forkStart["source"] != "fork" {
		t.Fatalf("the fork's SessionStart = %v", forkStart)
	}

	// /clear: the new session starts with source "clear".
	var created struct {
		ID string `json:"id"`
	}
	if err := e.c.Do(ctx, "session.create", map[string]any{"name": "ext", "workspace_path": e.ws, "cleared_from": sid}, &created); err != nil {
		t.Fatal(err)
	}
	next := created.ID
	if _, err := e.c.SessionAttach(ctx, next, "admin"); err != nil {
		t.Fatal(err)
	}
	if tr := e.run(e.c, next, "hello again"); tr.Status != "COMPLETED" {
		t.Fatalf("turn after clear = %s (%s)", tr.Status, tr.Error)
	}
	var clearStart map[string]any
	for _, s := range hookInputs(logf, "SessionStart") {
		if s["session_id"] == next {
			clearStart = s
		}
	}
	if clearStart == nil || clearStart["source"] != "clear" {
		t.Fatalf("SessionStart after /clear = %v", clearStart)
	}
}

// TestUserPromptSubmitBlockTexts (05-hooks; Claude Code 2.1.346,
// probed): the error of a blocked prompt is Claude Code's text, for an
// exit code 2, a JSON block (with and without suppressOriginalPrompt)
// and continue:false.
func TestUserPromptSubmitBlockTexts(t *testing.T) {
	t.Parallel()
	const hook = `in=$(cat); case "$in" in ` +
		`*exit-two*) echo "not allowed" >&2; exit 2;; ` +
		`*json-block*) echo '{"decision":"block","reason":"policy says no"}';; ` +
		`*default-block*) echo '{"decision":"block"}';; ` +
		`*quiet-block*) echo '{"decision":"block","reason":"hush","hookSpecificOutput":{"hookEventName":"UserPromptSubmit","suppressOriginalPrompt":true}}';; ` +
		`*stop-it*) echo '{"continue":false,"stopReason":"enough for today"}';; esac`
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.UserPromptSubmit = hookList(config.HookSpec{Command: hook})
	}})
	sid := e.session(e.c, "admin")
	for prompt, want := range map[string]string{
		"please exit-two":      "UserPromptSubmit operation blocked by hook:\n[" + hook + "]: not allowed\n\n\nOriginal prompt: please exit-two", // stderr keeps its line end, as in Claude Code
		"please json-block":    "UserPromptSubmit operation blocked by hook:\npolicy says no\n\nOriginal prompt: please json-block",
		"please default-block": "UserPromptSubmit operation blocked by hook:\nBlocked by hook\n\nOriginal prompt: please default-block",
		"please quiet-block":   "UserPromptSubmit operation blocked by hook:\nhush",
		"please stop-it":       "Operation stopped by hook: enough for today",
	} {
		tr := e.run(e.c, sid, prompt)
		// The application prefixes a blocked turn's error with "blocked: ".
		if tr.Status != "CANCELLED" || tr.Error != "blocked: "+want {
			t.Fatalf("%q: turn = %s, error:\n%q\nwant:\n%q", prompt, tr.Status, tr.Error, want)
		}
	}
	if n := len(e.d.Fake().Requests()); n != 0 {
		t.Fatalf("a blocked prompt reached the model (%d requests)", n)
	}
}

// TestBackgroundHookExitTwoReport (05-hooks, D345-08; Claude Code
// 2.1.346, probed): an async PostToolUse hook that exits with code 2
// blocks nothing; the model reads Claude Code's report with its next
// request. An async hook that exits 0 says nothing to the model.
func TestBackgroundHookExitTwoReport(t *testing.T) {
	t.Parallel()
	done := filepath.Join(t.TempDir(), "done")
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.PostToolUse = hookList(
			config.HookSpec{Matcher: "Read", Async: true, Command: `cat >/dev/null; echo "lint found 3 problems" >&2; touch '` + done + `'; exit 2`},
			config.HookSpec{Matcher: "Read", Async: true, Command: `cat >/dev/null; echo QUIET-STDOUT; exit 0`},
		)
	}})
	e.write("note.txt", "a note\n")
	readArgs, _ := json.Marshal(map[string]any{"file_path": filepath.Join(e.ws, "note.txt")})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "b1", Tool: "Read", Args: readArgs},
		fake.TextStep{Chunks: []string{"done"}},
		fake.TextStep{Chunks: []string{"seen"}},
	)
	if tr := e.run(e.c, sid, "run it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	waitFor(t, "the background hook's end", func() bool { _, err := os.Stat(done); return err == nil })
	const want = "PostToolUse:Read hook ran in the background and exited with code 2, so it didn't block anything. Its stderr: lint found 3 problems"
	var all string
	waitFor(t, "the report in a model request", func() bool {
		if tr := e.run(e.c, sid, "and now?"); tr.Status != "COMPLETED" {
			t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
		}
		reqs := e.d.Fake().Requests()
		all = reqText(reqs[len(reqs)-1])
		e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"seen"}})
		return strings.Contains(all, want)
	})
	if strings.Contains(all, "QUIET-STDOUT") {
		t.Fatalf("the stdout of an async hook that exited 0 reached the model:\n%s", all)
	}
	// The failed background hook has its row, marked async.
	var row map[string]any
	for _, r := range hookRowsOf(t, e, sid) {
		if r["async"] == true {
			row = r
		}
	}
	if row == nil || row["hook_name"] != "PostToolUse:Read" {
		t.Fatalf("no async hook row: %v", hookRowsOf(t, e, sid))
	}
}

// TestCommandTurnRunsOnceUnderSlowPromptHook (D346-17; Claude Code
// 2.1.346: "/plan and /goal no longer run twice when a message
// interrupts UserPromptSubmit"): a command turn whose UserPromptSubmit
// hook is still running when another message arrives reaches the model
// once.
func TestCommandTurnRunsOnceUnderSlowPromptHook(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{trusted: true, files: map[string]string{
		".sxh/commands/x.md": "---\ndescription: Command x\n---\nReply XMARK-ONCE $ARGUMENTS\n",
	}, configure: func(c *config.Config) {
		c.Hooks.UserPromptSubmit = hookList(config.HookSpec{Command: `cat >/dev/null; sleep 1`})
	}})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Fallback: &fake.Rule{Steps: []fake.ScriptStep{{Text: []string{"ok"}}}, Then: "repeat_last"}})
	first := e.invoke(sid, "x", "now", client.SubmitOptions{})
	time.Sleep(200 * time.Millisecond) // the hook is running
	second, err := e.c.TurnSubmitWith(context.Background(), sid, "a message sent meanwhile", client.SubmitOptions{Queue: true})
	if err != nil {
		t.Fatal(err)
	}
	if tr := e.waitTurn(sid, first.ID); tr.Status != "COMPLETED" {
		t.Fatalf("command turn = %s (%s)", tr.Status, tr.Error)
	}
	if tr := e.waitTurn(sid, second.ID); tr.Status != "COMPLETED" {
		t.Fatalf("second turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) != 2 {
		t.Fatalf("model requests = %d, want 2 (the command once, then the message)", len(reqs))
	}
	if n := strings.Count(reqText(reqs[len(reqs)-1]), "Reply XMARK-ONCE now"); n != 1 {
		t.Fatalf("the command's prompt is in the conversation %d times", n)
	}
}

// TestHookScriptPaths (D346-34, for the auto-mode check of edits to
// hook scripts): the daemon lists the script files of a session's
// PreToolUse and PermissionRequest command hooks, and no other event's.
func TestHookScriptPaths(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.PreToolUse = hookList(config.HookSpec{Matcher: "Bash", Command: `bash /opt/guards/pre.sh --strict`})
		c.Hooks.PermissionRequest = hookList(config.HookSpec{Command: `python3 "${CLAUDE_PROJECT_DIR}/.hooks/perm.py"`})
		c.Hooks.Stop = hookList(config.HookSpec{Command: `/opt/guards/stop.sh`})
	}})
	sid := e.session(e.c, "admin")
	got := e.d.App.HookScriptPaths(context.Background(), sid)
	if len(got) != 2 || got[0] != "/opt/guards/pre.sh" || !strings.HasSuffix(got[1], "/.hooks/perm.py") || !filepath.IsAbs(got[1]) {
		// Sorted: /opt/... may come after the workspace path.
		if len(got) != 2 || got[1] != "/opt/guards/pre.sh" || !strings.HasSuffix(got[0], "/.hooks/perm.py") || !filepath.IsAbs(got[0]) {
			t.Fatalf("hook script paths = %v", got)
		}
	}
}
