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

// TestPostToolUseHookOutputs: Claude Code's PostToolUse. tool_response
// is the tool's result object (Read's {type, file}); updatedToolOutput
// replaces what the model reads; additionalContext reaches it as
// "PostToolUse:Read hook additional context: …"; continue: false ends
// the turn after the call.
func TestPostToolUseHookOutputs(t *testing.T) {
	t.Parallel()
	logf := filepath.Join(t.TempDir(), "post.jsonl")
	script := `in=$(cat); printf '%s\n' "$in" >> '` + logf + `'; case "$in" in ` +
		`*'other.txt'*) echo '{"continue":false,"stopReason":"enough"}';; ` +
		`*'"tool_name":"Read"'*) echo '{"hookSpecificOutput":{"hookEventName":"PostToolUse","additionalContext":"CTX-NOTE","updatedToolOutput":{"type":"text","file":{"filePath":"x","content":"REPLACED-CONTENT"}}}}';; ` +
		`esac`
	e := newEnv(t, envOpts{
		files: map[string]string{"notes.txt": "ORIGINAL-CONTENT", "other.txt": "OTHER"},
		configure: func(c *config.Config) {
			c.Hooks.PostToolUse = hookList(config.HookSpec{Command: script})
		},
	})
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "p1", Tool: "Read", Args: json.RawMessage(`{"file_path":"` + e.path("notes.txt") + `"}`)},
		fake.ToolCallStep{CallID: "p2", Tool: "Read", Args: json.RawMessage(`{"file_path":"` + e.path("other.txt") + `"}`)},
		fake.TextStep{Chunks: []string{"never"}},
	)
	if tr := e.run(e.c, sid, "read"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) != 2 {
		t.Fatalf("the turn went on after continue: false: %d requests", len(reqs))
	}
	txt := reqText(reqs[1])
	if !strings.Contains(txt, "REPLACED-CONTENT") || strings.Contains(txt, "ORIGINAL-CONTENT") ||
		!strings.Contains(txt, "PostToolUse:Read hook additional context: CTX-NOTE") {
		t.Fatalf("model input: %s", txt)
	}
	b, _ := os.ReadFile(logf)
	var in struct {
		ToolResponse struct {
			Type string `json:"type"`
			File struct {
				Content string `json:"content"`
			} `json:"file"`
		} `json:"tool_response"`
	}
	if err := json.Unmarshal([]byte(strings.SplitN(string(b), "\n", 2)[0]), &in); err != nil {
		t.Fatal(err)
	}
	if in.ToolResponse.Type != "text" || !strings.Contains(in.ToolResponse.File.Content, "ORIGINAL-CONTENT") {
		t.Fatalf("tool_response = %+v", in.ToolResponse)
	}
}

// TestUserPromptSubmitSessionTitle: a UserPromptSubmit hook's
// sessionTitle renames the session (Claude Code 2.1.337).
func TestUserPromptSubmitSessionTitle(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.UserPromptSubmit = hookList(config.HookSpec{Command: `echo '{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","sessionTitle":"Fix the parser"}}'`})
	}})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	waitFor(t, "session title", func() bool {
		sess, err := e.d.App.SessionGet(ctx, sid)
		return err == nil && sess.Name == "Fix the parser"
	})
}

// TestPreCompactHookInstructions: a PreCompact hook's stdout joins the
// summary instructions (Claude Code 2.1.337: "<user>\n\n<hook>").
func TestPreCompactHookInstructions(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.PreCompact = hookList(config.HookSpec{Command: `echo "KEEP-THE-API-NOTES"`})
	})
	ctx := context.Background()
	sid := e.session(e.c, "admin")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "any", Match: ".*", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"reply"}}}},
	}})
	if tr := e.run(e.c, sid, "hello"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	ct, err := e.c.SessionCompact(ctx, sid, client.CompactOptions{Instructions: "USER-FOCUS"})
	if err != nil {
		t.Fatal(err)
	}
	if tr := e.waitTurn(sid, ct.ID); tr.Status != "COMPLETED" {
		t.Fatalf("compaction = %+v", tr)
	}
	reqs := e.d.Fake().Requests()
	if txt := reqText(reqs[len(reqs)-1]); !strings.Contains(txt, `USER-FOCUS\n\nKEEP-THE-API-NOTES`) {
		t.Fatalf("summary request: %s", txt)
	}
}

// TestSkillFrontmatterHooks: a skill's frontmatter hooks run once the
// skill was invoked, for the rest of the session; a once hook runs a
// single time (Claude Code 2.1.337). CLAUDE_PLUGIN_ROOT is the skill's
// directory.
func TestSkillFrontmatterHooks(t *testing.T) {
	t.Parallel()
	logf := filepath.Join(t.TempDir(), "skillhook.log")
	skill := "---\ndescription: Guarded reads.\nhooks:\n  PreToolUse:\n    - matcher: Read\n      hooks:\n        - type: command\n          command: \"echo \\\"$CLAUDE_PLUGIN_ROOT\\\" >> '" + logf + "'\"\n          once: true\n---\nGUARD-BODY\n"
	e := fullEnv(t, map[string]string{
		".sxh/skills/guard/SKILL.md": skill,
		"notes.txt":                  "NOTES",
	}, allowSkills)
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	read := fake.ToolCall{ID: "r", Name: "Read", Args: json.RawMessage(`{"file_path":"` + e.path("notes.txt") + `"}`)}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "pre", Match: "^before$", Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{read}}, {Text: []string{"ok"}}}},
		{Name: "load", Match: "^load$", Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{skillCall("s1", "guard", "")}}, {Text: []string{"ok"}}}},
		{Name: "after", Match: "^after$", Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{read}}, {ToolCalls: []fake.ToolCall{read}}, {Text: []string{"ok"}}}},
	}})
	for _, in := range []string{"before", "load", "after"} {
		if tr := e.run(e.c, sid, in); tr.Status != "COMPLETED" {
			t.Fatalf("%s: turn = %+v", in, tr)
		}
	}
	b, _ := os.ReadFile(logf)
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 1 || !strings.HasSuffix(lines[0], filepath.Join(".sxh", "skills", "guard")) {
		t.Fatalf("skill hook runs = %q", b)
	}
}

// TestConfigChangeVetoesExternalEdit: a ConfigChange hook that refuses
// an edit made to a settings file outside sxh keeps the session on the
// settings it had (Claude Code 2.1.337); a later edit it accepts
// applies.
func TestConfigChangeVetoesExternalEdit(t *testing.T) {
	t.Parallel()
	e := fullEnv(t, nil, func(c *config.Config) {
		c.Hooks.ConfigChange = hookList(config.HookSpec{Matcher: "local_settings",
			Command: `cat > /dev/null; grep -q Concise .sxh/settings.local.json 2>/dev/null && { echo "no concise" >&2; exit 2; }; exit 0`})
	})
	ctx := context.Background()
	if _, err := e.c.WorkspaceTrustSet(ctx, e.ws, true); err != nil {
		t.Fatal(err)
	}
	sid := e.session(e.c, "admin")
	style := func() any {
		snap, err := e.d.App.SettingsForSession(ctx, sid)
		if err != nil {
			t.Fatal(err)
		}
		v, _ := snap.Lookup("outputStyle")
		return v
	}
	if style() != nil {
		t.Fatalf("outputStyle = %v before the edit", style())
	}
	local := filepath.Join(e.ws, ".sxh", "settings.local.json")
	if err := os.MkdirAll(filepath.Dir(local), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(local, []byte(`{"outputStyle":"Concise"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the refused edit", func() bool {
		for _, ev := range e.events(sid, "hook.executed") {
			if ev["event"] == "ConfigChange" && ev["blocked"] == true {
				return true
			}
		}
		return false
	})
	if v := style(); v != nil {
		t.Fatalf("outputStyle = %v after a refused edit", v)
	}
	if err := os.WriteFile(local, []byte(`{"outputStyle":"Explanatory"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the accepted edit", func() bool { return style() == "Explanatory" })
}

// OWN-122: a PreToolUse hook's continue: false does not refuse the
// call: it runs, and the turn ends after it (Claude Code 2.1.358, live,
// parity run oddhooks/pre-continue-false). Two blocking hooks: the last
// one is the one named (oddhooks/two-hooks). A permissionDecision that
// is no decision: the call goes on and the event says no_verdict
// (oddhooks/pre-bogus-decision).
func TestPreToolUseHookAnswers358(t *testing.T) {
	t.Parallel()
	ranf := filepath.Join(t.TempDir(), "ran")
	e := newEnv(t, envOpts{
		files: map[string]string{"notes.txt": "NOTES", "other.txt": "OTHER", "third.txt": "THIRD-CONTENT"},
		configure: func(c *config.Config) {
			c.Hooks.PreToolUse = hookList(
				config.HookSpec{Command: `case "$(cat)" in *notes.txt*) echo '{"continue":false,"stopReason":"enough","systemMessage":"a system message"}';; *other.txt*) echo first >&2; exit 2;; *third.txt*) echo '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"bogus"}}';; esac`},
				config.HookSpec{Command: `case "$(cat)" in *other.txt*) echo second >&2; exit 2;; esac`},
			)
			c.Hooks.PostToolUse = hookList(config.HookSpec{Command: `case "$(cat)" in *notes.txt*) echo ran > '` + ranf + `';; esac`})
		},
	})
	sid := e.session(e.c, "admin")
	read := func(id, name string) fake.ToolCallStep {
		return fake.ToolCallStep{CallID: id, Tool: "Read", Args: json.RawMessage(`{"file_path":"` + e.path(name) + `"}`)}
	}
	e.d.Fake().SetSteps(read("p1", "other.txt"), read("p2", "third.txt"), read("p3", "notes.txt"), fake.TextStep{Chunks: []string{"never"}})
	if tr := e.run(e.c, sid, "read"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().Requests()
	if len(reqs) != 3 {
		t.Fatalf("the turn went on after continue: false: %d requests", len(reqs))
	}
	if txt := reqText(reqs[1]); !strings.Contains(txt, "PreToolUse:Read hook error: [") || !strings.Contains(txt, "]: second") || strings.Contains(txt, "]: first") {
		t.Errorf("two blocking hooks: %s", txt)
	}
	if txt := reqText(reqs[2]); !strings.Contains(txt, "THIRD-CONTENT") {
		t.Errorf("a call with an unknown permissionDecision must run: %s", txt)
	}
	var stopped, said, unchecked bool
	for _, ev := range e.events(sid, "hook.executed") {
		stopped = stopped || ev["stopped"] == true
		said = said || ev["system_message"] == "a system message"
		unchecked = unchecked || ev["no_verdict"] == true
	}
	b, _ := os.ReadFile(ranf)
	if !stopped || !said || !unchecked || string(b) != "ran\n" {
		t.Errorf("stopped %v, system_message %v, no_verdict %v, the stopped call ran %q", stopped, said, unchecked, b)
	}
}
