package extmodule_test

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// TestStopHookBlockContinues (EXT-01): a Stop hook that exits 2 keeps
// the agent working: its feedback ("Stop hook feedback:\n[<command>]:
// <stderr>") is the session's next input, and that turn's Stop hook gets
// stop_hook_active: true, so a hook that checks it lets the turn end.
func TestStopHookBlockContinues(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logf := filepath.Join(dir, "stop.jsonl")
	cmd := `in=$(cat); printf '%s\n' "$in" >> '` + logf + `'; case "$in" in *'"stop_hook_active":true'*) exit 0;; esac; echo "run the tests first" >&2; exit 2`
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.Stop = hookList(config.HookSpec{Command: cmd})
	}})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"first answer"}}, fake.TextStep{Chunks: []string{"tests run, all green"}})
	if tr := e.run(e.c, sid, "do it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	waitFor(t, "the continuation turn", func() bool { return len(e.events(sid, "turn.completed")) >= 2 })
	reqs := e.d.Fake().Requests()
	if len(reqs) != 2 {
		t.Fatalf("model calls = %d", len(reqs))
	}
	// JSON-escaped newlines in the request text.
	want := "It carries no message, answer or approval from the user.\\nStop hook feedback:\\n["
	if txt := reqText(reqs[1]); !strings.Contains(txt, want) || !strings.Contains(txt, "run the tests first") {
		t.Fatalf("second request lacks the feedback: %s", txt)
	}
	var lines []string
	waitFor(t, "two Stop hook runs", func() bool {
		b, _ := os.ReadFile(logf)
		lines = strings.Split(strings.TrimSpace(string(b)), "\n")
		return len(lines) >= 2
	})
	if !strings.Contains(lines[0], `"stop_hook_active":false`) || !strings.Contains(lines[1], `"stop_hook_active":true`) {
		t.Fatalf("stop_hook_active: %q", lines)
	}
	if len(e.events(sid, "turn.completed")) != 2 {
		t.Fatal("the chain must end when the hook lets the turn end")
	}
	if blocked := e.events(sid, "hook.executed"); len(blocked) == 0 || blocked[0]["blocked"] != true {
		t.Fatalf("hook.executed = %v", blocked)
	}
	// OWN-122: the feedback as Claude Code's stream shows it, for the
	// clients that follow the continuation.
	cont := e.events(sid, "hook.stop_continues")
	if len(cont) != 1 {
		t.Fatalf("hook.stop_continues = %v", cont)
	}
	fb, _ := cont[0]["feedback"].([]any)
	if len(fb) != 1 || !strings.HasPrefix(fmt.Sprint(fb[0]), "Stop hook feedback:\n[") || !strings.HasSuffix(fmt.Sprint(fb[0]), "]: run the tests first\n") || cont[0]["turn_id"] == "" {
		t.Fatalf("feedback = %q", cont)
	}
}

// TestStopHookBlockCap: a Stop hook that always blocks is overridden
// after the cap (CLAUDE_CODE_STOP_HOOK_BLOCK_CAP; SXH_ wins) with Claude
// Code's warning in a durable hook.stop_overridden event.
func TestStopHookBlockCap(t *testing.T) {
	t.Setenv("SXH_STOP_HOOK_BLOCK_CAP", "2")
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.Stop = hookList(config.HookSpec{Command: `cat >/dev/null; echo never done >&2; exit 2`})
	}})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "any", Match: ".*", Then: "repeat_last",
		Steps: []fake.ScriptStep{{Text: []string{"done?"}}}}}})
	e.run(e.c, sid, "go")
	var over []map[string]any
	waitFor(t, "hook.stop_overridden", func() bool {
		over = e.events(sid, "hook.stop_overridden")
		return len(over) == 1
	})
	msg, _ := over[0]["message"].(string)
	if !strings.HasPrefix(msg, "A hook blocked the turn from ending 3 consecutive times") || !strings.Contains(msg, "stop_hook_active") {
		t.Fatalf("message = %q", msg)
	}
	if fb, _ := over[0]["feedback"].([]any); len(fb) != 1 || !strings.HasPrefix(fmt.Sprint(fb[0]), "Stop hook feedback:\n[") {
		t.Fatalf("the last feedback: %v", over[0])
	}
	if n := len(e.events(sid, "hook.stop_continues")); n != 2 {
		t.Fatalf("hook.stop_continues = %d", n)
	}
	// The user turn and 2 continuations; nothing after the override.
	waitFor(t, "three turns", func() bool { return len(e.events(sid, "turn.completed")) == 3 })
	if n := len(e.d.Fake().Requests()); n != 3 {
		t.Fatalf("model calls = %d", n)
	}
}

// A turn that ran a command starts the count of blocks anew (Claude Code
// 2.1.354: 300 such blocks, none overridden).
func TestStopHookBlockCapCountsQuietTurns(t *testing.T) {
	t.Setenv("SXH_STOP_HOOK_BLOCK_CAP", "2")
	n := filepath.Join(t.TempDir(), "n")
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.Stop = hookList(config.HookSpec{Command: `cat >/dev/null; echo x >> '` + n + `'; echo "pass $(grep -c x '` + n + `')." >&2; exit 2`})
	}})
	sid := e.session(e.c, "admin")
	call := fake.ScriptStep{ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Bash", Args: json.RawMessage(`{"command":"echo a"}`)}}}
	text := fake.ScriptStep{Text: []string{"done?"}}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "calls", Match: `pass [23]\.`, Steps: []fake.ScriptStep{call, text}},
		{Name: "any", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{text}},
	}})
	e.run(e.c, sid, "go")
	var over []map[string]any
	waitFor(t, "hook.stop_overridden", func() bool {
		over = e.events(sid, "hook.stop_overridden")
		return len(over) == 1
	})
	// text, text, call+text, call+text (the count is 1), text (2), text
	// (3: overridden).
	// The override is told before its turn is recorded as completed.
	waitFor(t, "six turns", func() bool { return len(e.events(sid, "turn.completed")) >= 6 })
	if n := len(e.events(sid, "turn.completed")); n != 6 || over[0]["blocks"] != float64(3) {
		t.Fatalf("%d turns, %v", n, over[0])
	}
}

// TestPermissionRequestHookAnswers (EXT-01): a PermissionRequest hook
// (matcher: the tool name) answers the prompt: allow runs the tool,
// exit 2 denies it with the hook's message; a Notification hook does
// not run for a prompt a hook answered.
func TestPermissionRequestHookAnswers(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	logf := filepath.Join(dir, "perm.jsonl")
	allow := `in=$(cat); printf '%s\n' "$in" >> '` + logf + `'; case "$in" in *'"command":"env echo allowed"'*) echo '{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}';; *) echo "not on my watch" >&2; exit 2;; esac`
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.PermissionRequest = hookList(config.HookSpec{Matcher: "Bash", Command: allow})
		c.Hooks.Notification = hookList(config.HookSpec{Matcher: "permission_prompt", Command: `cat > /dev/null`})
	}})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "a1", Tool: "Bash", Args: json.RawMessage(`{"command":"env echo allowed"}`)},
		fake.ToolCallStep{CallID: "a2", Tool: "Bash", Args: json.RawMessage(`{"command":"env echo refused"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	if tr := e.run(e.c, sid, "run both"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	approved, denied := e.events(sid, "permission.approved"), e.events(sid, "permission.denied")
	if len(approved) != 1 || approved[0]["resolved_by"] != "hook:PermissionRequest" {
		t.Fatalf("approved = %v", approved)
	}
	if len(denied) != 1 || !strings.Contains(fmt.Sprint(denied[0]["note"]), "not on my watch") {
		t.Fatalf("denied = %v", denied)
	}
	reqs := e.d.Fake().Requests()
	last := reqText(reqs[len(reqs)-1])
	if !strings.Contains(last, "allowed") {
		t.Fatalf("the allowed command did not run: %s", last)
	}
	b, _ := os.ReadFile(logf)
	if !strings.Contains(string(b), `"hook_event_name":"PermissionRequest"`) || !strings.Contains(string(b), `"tool_name":"Bash"`) {
		t.Fatalf("hook input = %s", b)
	}
	for _, ev := range e.events(sid, "hook.executed") {
		if ev["event"] == "Notification" {
			t.Fatalf("a Notification hook ran for a prompt a hook answered: %v", ev)
		}
	}
}

// TestConfigChangeSkillsSource (EXT-01): adding or editing a SKILL.md
// runs ConfigChange hooks with source "skills" (the matcher subject) and
// the skill file, in the sessions of the workspace.
func TestConfigChangeSkillsSource(t *testing.T) {
	t.Parallel()
	logf := filepath.Join(t.TempDir(), "cc.jsonl")
	e := newEnv(t, envOpts{
		files: map[string]string{"~/skills/old/SKILL.md": "---\nname: old\ndescription: old skill\n---\nbody\n"},
		configure: func(c *config.Config) {
			c.Hooks.ConfigChange = hookList(config.HookSpec{Matcher: "skills", Command: `printf '%s\n' "$(cat)" >> '` + logf + `'`})
		},
	})
	sid := e.session(e.c, "admin")
	if _, err := e.c.SkillsList(context.Background(), sid); err != nil {
		t.Fatal(err)
	}
	// The watcher reports only changes made after its first look at the
	// folder, which can come late on a loaded machine (CI shard 1,
	// v0.1.94): write the skill again until a change is reported,
	// rather than racing that first look.
	var got string
	deadline := time.Now().Add(30 * time.Second)
	for n := 0; ; n++ {
		e.write("~/skills/fresh/SKILL.md", fmt.Sprintf("---\nname: fresh\ndescription: a new skill\n---\nbody %d\n", n))
		if err := e.c.Do(context.Background(), "extensions.reload", map[string]any{"session_id": sid}, nil); err != nil {
			t.Fatal(err)
		}
		seen := false
		for until := time.Now().Add(2 * time.Second); time.Now().Before(until); time.Sleep(25 * time.Millisecond) {
			b, _ := os.ReadFile(logf)
			if got = string(b); strings.Contains(got, "fresh") {
				seen = true
				break
			}
		}
		if seen {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for ConfigChange skills")
		}
	}
	if !strings.Contains(got, `"source":"skills"`) || !strings.Contains(got, e.path("~/skills/fresh/SKILL.md")) || strings.Contains(got, "old/SKILL.md") {
		t.Fatalf("hook input = %s", got)
	}
}
