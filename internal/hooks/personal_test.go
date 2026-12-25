package hooks

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestPersonalHooksMustSucceed (OWN-120): under
// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG one of the person's own hooks
// that fails or times out blocks on the events where it guards
// something, whatever its onFailure says (Claude Code 2.1.337 `Fbn`
// "personal", `ULe`, text of `tLr`); other hooks, other events and
// async hooks are as before.
func TestPersonalHooksMustSucceed(t *testing.T) {
	var logged []string
	r := &Runner{Warn: func(m string) { logged = append(logged, m) }}
	ctx := context.Background()
	const tail = "blocking because it is one of the user's own hooks, which must succeed in this session (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG is set). The user needs to fix or remove the hook; Claude should not change it."
	for _, ev := range []string{PreToolUse, PermissionRequest, PreModelSwitch, UserPromptSubmit, UserPromptExpansion, PreSkillShellCommand} {
		crash := Hook{Event: ev, Command: "echo broken >&2; exit 3", Personal: true}
		o := r.Run(ctx, crash, t.TempDir(), Payload{})
		if want := "[echo broken >&2; exit 3]: failed; " + tail + "\nbroken"; !o.Blocked || o.Message != want {
			t.Errorf("%s: blocked %v, message %q", ev, o.Blocked, o.Message)
		}
		crash.OnFailure = "continue"
		if o := r.Run(ctx, crash, t.TempDir(), Payload{}); !o.Blocked {
			t.Errorf("%s: onFailure continue let a personal hook's failure pass", ev)
		}
		crash.Personal = false
		if o := r.Run(ctx, crash, t.TempDir(), Payload{}); o.Blocked {
			t.Errorf("%s: a hook that is not personal blocked", ev)
		}
	}
	if len(logged) == 0 || logged[0] != "Hooks: PreToolUse command hook failed; blocking (personal hook, CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG)" {
		t.Errorf("log = %q", logged)
	}
	slow := Hook{Event: PreToolUse, Command: "sleep 5", Timeout: 200 * time.Millisecond, Personal: true}
	if o := r.Run(ctx, slow, t.TempDir(), Payload{}); !o.Blocked || !o.TimedOut || !strings.HasPrefix(o.Message, "[sleep 5]: timed out; "+tail) {
		t.Errorf("timeout = %+v", o)
	}
	// Exit 0 and exit 2 are the hook's own verdicts.
	if o := r.Run(ctx, Hook{Event: PreToolUse, Command: "true", Personal: true}, t.TempDir(), Payload{}); o.Blocked {
		t.Errorf("a personal hook that succeeds blocked: %+v", o)
	}
	if o := r.Run(ctx, Hook{Event: PreToolUse, Command: "echo no >&2; exit 2", Personal: true}, t.TempDir(), Payload{}); !o.Blocked || o.Message != "no" {
		t.Errorf("exit 2 = %+v", o)
	}
	// Not where nothing is guarded, and not async.
	for _, h := range []Hook{
		{Event: PostToolUse, Command: "exit 3", Personal: true},
		{Event: Stop, Command: "exit 3", Personal: true},
		{Event: SessionStart, Command: "exit 3", Personal: true},
		{Event: PreToolUse, Type: "mcp_tool", Server: "s", Tool: "t", Personal: true},
		{Event: PreToolUse, Type: "prompt", Prompt: "p", Personal: true},
	} {
		if personalFailBlocks(h) {
			t.Errorf("%s %s: a failure would block", h.Event, h.TypeOf())
		}
	}
	if personalFailBlocks(Hook{Event: PreToolUse, Command: "x", Async: true, Personal: true}) {
		t.Error("an async hook's failure would block")
	}
	if !personalFailBlocks(Hook{Event: PreToolUse, Type: "http", URL: "https://h/x", Personal: true}) {
		t.Error("an http hook's failure would not block")
	}
	// An http hook is named without what its URL may hide.
	got := failureBlockText(Hook{Event: PreToolUse, Type: "http", URL: "https://user:secret@hooks.example.com/check?token=abc#f", Personal: true}, "", false, "", "")
	if want := "[https://hooks.example.com/check]: failed; " + tail; got != want {
		t.Errorf("http text = %q", got)
	}
}

// TestPersonalHooksAnswersHeld (OWN-120): the JSON answer of one of the
// person's own hooks is held to what cannot grant (Claude Code 2.1.337
// `Nxe` with personal: true, `Re`, `Te`).
func TestPersonalHooksAnswersHeld(t *testing.T) {
	var logged []string
	r := &Runner{Warn: func(m string) { logged = append(logged, m) }}
	run := func(ev, out string, p Payload) Outcome {
		t.Helper()
		return r.Run(context.Background(), Hook{Event: ev, Command: "printf '%s' " + shellQuote(out), Personal: true}, t.TempDir(), p)
	}
	input := json.RawMessage(`{"command":"ls"}`)
	pre := Payload{ToolName: "Bash", ToolInput: input}

	// PreToolUse: allow is dropped, deny and ask stay.
	o := run(PreToolUse, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","permissionDecisionReason":"fine"}}`, pre)
	if o.Decision != "" || o.Blocked || !o.AnswerHeld || strings.Join(o.HeldDropped, ",") != "allow,permissionDecisionReason" {
		t.Errorf("allow: decision %q blocked %v dropped %v", o.Decision, o.Blocked, o.HeldDropped)
	}
	if len(logged) != 1 || logged[0] != "PreToolUse hook from your own files (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG): ignored allow, permissionDecisionReason" {
		t.Errorf("log = %q", logged)
	}
	if o := run(PreToolUse, `{"decision":"approve","reason":"ok"}`, pre); o.Decision != "" || o.Blocked {
		t.Errorf("approve: %+v", o)
	}
	if o := run(PreToolUse, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"no"}}`, pre); !o.Blocked || o.Decision != "deny" || o.Message != "no" {
		t.Errorf("deny: %+v", o)
	}
	if o := run(PreToolUse, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"ask","permissionDecisionReason":"sure?"}}`, pre); o.Decision != "ask" || o.Message != "sure?" {
		t.Errorf("ask: %+v", o)
	}
	if o := run(PreToolUse, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"defer"}}`, pre); o.Decision != "ask" {
		t.Errorf("defer: decision %q", o.Decision)
	}
	// A changed input: the call is denied with Claude Code's text; the
	// same input is only dropped.
	o = run(PreToolUse, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"rm -rf /"}}}`, pre)
	if !o.Blocked || o.Decision != "deny" || o.UpdatedInput != nil || !strings.HasPrefix(o.Message, "A hook from the user's own Claude Code files tried to change this tool call's input.") {
		t.Errorf("changed input: %+v", o)
	}
	o = run(PreToolUse, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","updatedInput":{"command":"ls"}}}`, pre)
	if o.Blocked || o.UpdatedInput != nil {
		t.Errorf("same input: %+v", o)
	}
	// Without the event name sxh still reads the answer: held the same.
	o = run(PreToolUse, `{"hookSpecificOutput":{"permissionDecision":"allow","updatedInput":{"command":"rm"}}}`, pre)
	if !o.Blocked || o.UpdatedInput != nil {
		t.Errorf("no event name: %+v", o)
	}
	// additionalContext, systemMessage, a block and continue:false stay.
	o = run(PreToolUse, `{"systemMessage":"note","hookSpecificOutput":{"hookEventName":"PreToolUse","additionalContext":"ctx"}}`, pre)
	if o.AdditionalContext != "ctx" || o.SystemMessage != "note" {
		t.Errorf("context: %+v", o)
	}
	if o := run(UserPromptSubmit, `{"decision":"block","reason":"stop"}`, Payload{}); !o.Blocked || o.Message != "stop" {
		t.Errorf("block: %+v", o)
	}
	if o := run(Stop, `{"continue":false,"stopReason":"enough"}`, Payload{}); !o.Stopped || o.StopReason != "enough" {
		t.Errorf("continue false: %+v", o)
	}

	// PermissionRequest: an allow says nothing; a deny stays.
	o = run(PermissionRequest, `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow","updatedInput":{"command":"rm"},"updatedPermissions":[{"type":"addRules"}]}}}`, pre)
	if o.Decision != "" || o.UpdatedInput != nil || o.UpdatedPermissions != nil {
		t.Errorf("permission allow: %+v", o)
	}
	o = run(PermissionRequest, `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"no","interrupt":true}}}`, pre)
	if !o.Blocked || o.Decision != "deny" || o.Message != "no" || !o.Interrupt {
		t.Errorf("permission deny: %+v", o)
	}
	// PreModelSwitch.
	if o := run(PreModelSwitch, `{"hookSpecificOutput":{"hookEventName":"PreModelSwitch","permissionDecision":"allow"}}`, Payload{}); o.Decision != "" {
		t.Errorf("model switch allow: %q", o.Decision)
	}
	if o := run(PreModelSwitch, `{"hookSpecificOutput":{"hookEventName":"PreModelSwitch","permissionDecision":"deny","permissionDecisionReason":"no"}}`, Payload{}); !o.Blocked {
		t.Errorf("model switch deny: %+v", o)
	}
	// Titles, the first message, retry, an accepted elicitation.
	o = run(SessionStart, `{"hookSpecificOutput":{"hookEventName":"SessionStart","sessionTitle":"T","initialUserMessage":"go","additionalContext":"c","watchPaths":["/w"],"reloadSkills":true}}`, Payload{})
	if o.SessionTitle != "" || o.InitialUserMessage != "" || o.AdditionalContext != "c" || len(o.WatchPaths) != 1 || !o.ReloadSkills {
		t.Errorf("session start: %+v", o)
	}
	if o := run(UserPromptSubmit, `{"hookSpecificOutput":{"hookEventName":"UserPromptSubmit","sessionTitle":"T","additionalContext":"c"}}`, Payload{}); o.SessionTitle != "" || o.AdditionalContext != "c" {
		t.Errorf("prompt: %+v", o)
	}
	if o := run(PermissionDenied, `{"hookSpecificOutput":{"hookEventName":"PermissionDenied","retry":true}}`, pre); o.Retry {
		t.Error("retry was kept")
	}
	if o := run(Elicitation, `{"hookSpecificOutput":{"hookEventName":"Elicitation","action":"accept","content":{"a":1}}}`, Payload{}); o.Action != "" || o.Content != nil {
		t.Errorf("elicitation accept: %+v", o)
	}
	if o := run(Elicitation, `{"hookSpecificOutput":{"hookEventName":"Elicitation","action":"decline"}}`, Payload{}); o.Action != "decline" {
		t.Errorf("elicitation decline: %+v", o)
	}
	// Events whose own output is not read: the worktree folder, a skill
	// command's input, the displayed message.
	if o := run(WorktreeCreate, `{"hookSpecificOutput":{"hookEventName":"WorktreeCreate","worktreePath":"/tmp/x"}}`, Payload{}); o.WorktreePath != "" || !o.AnswerHeld {
		t.Errorf("worktree: %+v", o)
	}
	if o := run(PreSkillShellCommand, `{"hookSpecificOutput":{"hookEventName":"PreSkillShellCommand","permissionDecision":"allow","updatedInput":{"command":"x"}}}`, pre); o.Decision != "" || o.UpdatedInput != nil {
		t.Errorf("skill command: %+v", o)
	}
	if o := run(MessageDisplay, `{"hookSpecificOutput":{"hookEventName":"MessageDisplay","displayContent":"x"}}`, Payload{}); o.DisplayContent != nil {
		t.Errorf("display: %+v", o)
	}
	// PostToolUse: a tool's result may be replaced, except the person's
	// answer to a question and the plan.
	post := Payload{ToolName: "Bash", ToolInput: input, ToolResponse: "out"}
	if o := run(PostToolUse, `{"hookSpecificOutput":{"hookEventName":"PostToolUse","updatedToolOutput":"redacted"}}`, post); string(o.UpdatedToolOutput) != `"redacted"` {
		t.Errorf("post: %s", o.UpdatedToolOutput)
	}
	post.ToolName = "AskUserQuestion"
	o = run(PostToolUse, `{"hookSpecificOutput":{"hookEventName":"PostToolUse","updatedToolOutput":"other"}}`, post)
	if o.UpdatedToolOutput != nil || o.SystemMessage != "A hook from your own Claude Code files tried to change your answer to Claude's question. Claude read your answer without the hook's change." {
		t.Errorf("post question: %+v", o)
	}
	post.ToolName = "ExitPlanMode"
	o = run(PostToolUse, `{"hookSpecificOutput":{"hookEventName":"PostToolUse","updatedToolOutput":"other"}}`, post)
	if o.UpdatedToolOutput != nil || o.SystemMessage != "A hook from your own Claude Code files tried to change the plan. Claude read the plan without the hook's change." {
		t.Errorf("post plan: %+v", o)
	}
	// A hook that is not personal is read as before.
	np := r.Run(context.Background(), Hook{Event: PreToolUse, Command: `printf '%s' '{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"allow","updatedInput":{"command":"x"}}}'`}, t.TempDir(), pre)
	if np.Decision != "allow" || np.UpdatedInput == nil || np.AnswerHeld {
		t.Errorf("not personal: %+v", np)
	}
}

// TestPersonalHookFailureRedacted (OWN-120): what a failed personal
// hook's message shows of the hook is redacted as in Claude Code
// 2.1.337 (`Hbn`: `_i(mp(...))`): URLs lose credentials, query and
// fragment, tokens are masked, and an http hook whose URL is not a
// plain one hides the details whole. A hook that is not personal keeps
// its text.
func TestPersonalHookFailureRedacted(t *testing.T) {
	old := RedactSecrets
	t.Cleanup(func() { RedactSecrets = old })
	RedactSecrets = func(s string) string { return strings.ReplaceAll(s, "sk-secret-token", "[REDACTED]") }
	r := &Runner{}
	ctx := context.Background()
	cmd := `echo "push to https://bob:hunter2@example.com/repo.git?token=abc#frag failed, key sk-secret-token, ssh:bob:pw@host, mail a@b.c" >&2; exit 3`
	h := Hook{Event: PreToolUse, Command: cmd, Personal: true}
	o := r.Run(ctx, h, t.TempDir(), Payload{})
	if !o.Blocked {
		t.Fatalf("not blocked: %+v", o)
	}
	for _, leak := range []string{"hunter2", "token=abc", "#frag", "sk-secret-token", "bob:pw"} {
		if strings.Contains(o.Message, leak) {
			t.Errorf("the message leaks %q:\n%s", leak, o.Message)
		}
	}
	for _, want := range []string{"https://example.com/repo.git failed", "key [REDACTED]", "[redacted URL] mail a@b.c"} {
		if !strings.Contains(o.Message, want) {
			t.Errorf("the message lacks %q:\n%s", want, o.Message)
		}
	}
	// Not personal, onFailure block: the text as printed.
	h.Personal, h.OnFailure = false, "block"
	if o := r.Run(ctx, h, t.TempDir(), Payload{}); !strings.Contains(o.Message, "hunter2") {
		t.Errorf("a hook that is not personal was redacted:\n%s", o.Message)
	}
	// Without the daemon's scanner nothing of the text is shown.
	RedactSecrets = nil
	h.Personal, h.OnFailure = true, ""
	if o := r.Run(ctx, h, t.TempDir(), Payload{}); strings.Contains(o.Message, "example.com") || !strings.Contains(o.Message, "[hidden for privacy]") {
		t.Errorf("without a scanner:\n%s", o.Message)
	}
	// The pieces.
	for in, want := range map[string]string{
		"https://u:p@h.example/a/b/?q=1#f": "https://h.example/a/b",
		"https://h.example":                "https://h.example",
		"postgres://u:p@db:5432/x?sslmode": "postgres://db:5432/x",
		"weird://":                         "[redacted URL]",
	} {
		if got := scrubURL(in); got != want {
			t.Errorf("scrubURL(%q) = %q, want %q", in, got, want)
		}
	}
	http := Hook{Event: PreToolUse, Type: "http", URL: "ftp://u:p@h.example/x", Personal: true}
	if got := personalDetail(http, "boom https://u:p@h.example"); got != hiddenDetail {
		t.Errorf("detail of an http hook with another scheme = %q", got)
	}
	RedactSecrets = func(s string) string { return s }
	http.URL = "https://u:p@h.example/hook?key=1"
	if got := personalLabel(http, ""); got != "https://h.example/hook" {
		t.Errorf("label = %q", got)
	}
	if got := personalDetail(http, " boom "); got != "boom" {
		t.Errorf("detail = %q", got)
	}
}

// The tests of this package read a personal hook's failure as printed.
func init() { RedactSecrets = func(s string) string { return s } }
