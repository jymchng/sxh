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

// TestPreToolUseHookDecisions: Claude Code 2.1.337's PreToolUse answers.
// "allow" skips the prompt of a call that would ask; "ask" shows a
// prompt for a call that would run, worded "Hook PreToolUse:Read
// requires confirmation for this tool:\n<reason> [settings]";
// updatedInput replaces the input, and one that does not fit the tool is
// refused with Claude Code's text. The input carries permission_mode and
// prompt_id. A deny is listed in Recently blocked (PERM-14).
func TestPreToolUseHookDecisions(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logf := filepath.Join(dir, "pre.jsonl")
	script := `in=$(cat); printf '%s\n' "$in" >> '` + logf + `'; case "$in" in ` +
		`*'touch made-by-allow'*) echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow"}}';; ` +
		`*'echo original'*) echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"echo REWRITTEN"}}}';; ` +
		`*'echo badrewrite'*) echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":5}}}';; ` +
		`*'echo denied'*) echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"no denied echoes"}}';; ` +
		`*'"file_path"'*|*'"path"'*) echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"check it"}}';; ` +
		`esac`
	e := newEnv(t, envOpts{
		files: map[string]string{"notes.txt": "NOTES-CONTENT"},
		configure: func(c *config.Config) {
			c.Hooks.PreToolUse = hookList(config.HookSpec{Matcher: "Bash|Read", Command: script})
		},
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")

	// allow: the write runs without a prompt.
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "a1", Tool: "Bash", Args: json.RawMessage(`{"command":"touch made-by-allow"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	if tr := e.run(e.c, sid, "make it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if _, err := os.Stat(e.path("made-by-allow")); err != nil {
		t.Fatalf("the allowed call did not run: %v", err)
	}
	if evs := e.events(sid, "permission.requested"); len(evs) != 0 {
		t.Fatalf("an allowed call asked: %v", evs)
	}

	// updatedInput replaces the input; a rewrite that does not fit the
	// tool is refused.
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "u1", Tool: "Bash", Args: json.RawMessage(`{"command":"echo original"}`)},
		fake.ToolCallStep{CallID: "u2", Tool: "Bash", Args: json.RawMessage(`{"command":"echo badrewrite"}`)},
		fake.ToolCallStep{CallID: "u3", Tool: "Bash", Args: json.RawMessage(`{"command":"echo denied"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	if tr := e.run(e.c, sid, "rewrite"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	all := ""
	for _, r := range e.d.Fake().Requests() {
		all += reqText(r)
	}
	if !strings.Contains(all, "REWRITTEN") {
		t.Fatalf("the rewritten command did not run: %s", all)
	}
	if !strings.Contains(all, "PreToolUse:Bash hook returned updatedInput that failed schema validation: ") ||
		!strings.Contains(all, "The tool input from the model was valid; the hook's rewrite of it was not.") {
		t.Fatalf("bad rewrite not refused: %s", all)
	}
	if !strings.Contains(all, "no denied echoes") {
		t.Fatalf("deny reason missing: %s", all)
	}
	blocked, err := e.c.PermissionBlocked(ctx, sid, 10)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, b := range blocked {
		found = found || b.Source == "hook" && b.HookEvent == "PreToolUse" && b.Tool == "Bash" && b.Reason == "no denied echoes"
	}
	if !found {
		t.Fatalf("the hook's denial is not in Recently blocked: %+v", blocked)
	}

	// ask: a read that would run asks, with the hook's reason.
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "r1", Tool: "Read", Args: json.RawMessage(`{"file_path":"` + e.path("notes.txt") + `"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	tr := e.submit(sid, "read")
	ap := pendingApproval(t, e, sid)
	if ap.Tool != "Read" || !strings.HasPrefix(ap.Reason, "Hook PreToolUse:Read requires confirmation for this tool:\ncheck it [settings]") {
		t.Fatalf("approval = %+v", ap)
	}
	if _, err := e.c.PermissionDecide(ctx, ap.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	if tr := e.waitTurn(sid, tr.ID); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}

	b, _ := os.ReadFile(logf)
	first := strings.SplitN(string(b), "\n", 2)[0]
	var in map[string]any
	if err := json.Unmarshal([]byte(first), &in); err != nil {
		t.Fatal(err)
	}
	if in["permission_mode"] != "default" || in["prompt_id"] == nil || in["hook_event_name"] != "PreToolUse" {
		t.Fatalf("hook input = %s", first)
	}
}

// TestNotificationHookTexts: Claude Code's notification texts. A prompt
// still open after the delay notifies "Claude needs your permission"
// (permission_prompt, no permission_mode in the input); a session idle
// after its turn notifies "Claude is waiting for your input"
// (idle_prompt).
func TestNotificationHookTexts(t *testing.T) {
	t.Parallel()
	logf := filepath.Join(t.TempDir(), "notify.jsonl")
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.Notification = hookList(config.HookSpec{Command: `cat >> '` + logf + `'; echo >> '` + logf + `'`})
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "n1", Tool: "Bash", Args: json.RawMessage(`{"command":"touch notified-file"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	tr := e.submit(sid, "run it")
	ap := pendingApproval(t, e, sid)
	read := func() []map[string]any {
		b, _ := os.ReadFile(logf)
		var out []map[string]any
		for _, l := range strings.Split(string(b), "\n") {
			var m map[string]any
			if json.Unmarshal([]byte(l), &m) == nil {
				out = append(out, m)
			}
		}
		return out
	}
	waitFor(t, "permission notification", func() bool { return len(read()) > 0 })
	n := read()[0]
	if n["message"] != "Claude needs your permission" || n["notification_type"] != "permission_prompt" || n["permission_mode"] != nil {
		t.Fatalf("notification = %v", n)
	}
	if _, err := e.c.PermissionDecide(ctx, ap.ID, true, ""); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(sid, tr.ID)
	waitFor(t, "idle notification", func() bool { return len(read()) > 1 })
	if n := read()[1]; n["message"] != "Claude is waiting for your input" || n["notification_type"] != "idle_prompt" {
		t.Fatalf("idle notification = %v", n)
	}
}
