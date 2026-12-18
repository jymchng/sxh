package hooks

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestHTTPHook(t *testing.T) {
	t.Setenv("HOOK_TOKEN", "s3cret")
	t.Setenv("OTHER_TOKEN", "nope")
	var got struct {
		body  map[string]any
		auth  string
		other string
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(b, &got.body)
		got.auth, got.other = r.Header.Get("Authorization"), r.Header.Get("X-Other")
		switch r.URL.Path {
		case "/deny":
			_, _ = w.Write([]byte(`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"no via http"}}`))
		case "/empty":
		case "/text":
			_, _ = w.Write([]byte("hello"))
		case "/500":
			w.WriteHeader(500)
		case "/callback":
			w.Header().Set(CallbackFailureHeader, "Hook callback hk failed: the SDK host replied with an error or an invalid answer.")
			w.WriteHeader(502)
		}
	}))
	defer srv.Close()
	h := Hook{Event: PreToolUse, Type: "http", URL: srv.URL + "/deny",
		Headers:        map[string]string{"Authorization": "Bearer $HOOK_TOKEN", "X-Other": "${OTHER_TOKEN}x"},
		AllowedEnvVars: []string{"HOOK_TOKEN"}}
	o := (&Runner{}).Run(context.Background(), h, t.TempDir(), Payload{SessionID: "s1", ToolName: "Bash"})
	if !o.Blocked || o.Decision != "deny" || o.Message != "no via http" {
		t.Fatalf("deny = %+v", o)
	}
	if got.body["hook_event_name"] != "PreToolUse" || got.body["tool_name"] != "Bash" || got.auth != "Bearer s3cret" || got.other != "x" {
		t.Fatalf("request = %+v", got)
	}
	h.URL = srv.URL + "/empty"
	if o := (&Runner{}).Run(context.Background(), h, t.TempDir(), Payload{}); o.Blocked || o.ExitCode != 0 || o.NonBlockingError() {
		t.Fatalf("empty body = %+v", o)
	}
	h.URL = srv.URL + "/text"
	if o := (&Runner{}).Run(context.Background(), h, t.TempDir(), Payload{}); !o.NonBlockingError() || !strings.Contains(o.Message, "HTTP hook must return JSON, but got non-JSON response body: hello") {
		t.Fatalf("text body = %+v", o)
	}
	h.URL = srv.URL + "/500"
	if o := (&Runner{}).Run(context.Background(), h, t.TempDir(), Payload{}); !o.NonBlockingError() || o.Message != "HTTP 500 from "+h.URL {
		t.Fatalf("500 = %+v", o)
	}
	// onFailure "block" turns the failure into a block.
	h.OnFailure = "block"
	if o := (&Runner{}).Run(context.Background(), h, t.TempDir(), Payload{}); !o.Blocked ||
		!strings.HasPrefix(o.Message, "["+h.URL+"]: failed; blocking because onFailure is \"block\"") {
		t.Fatalf("500 with onFailure block = %+v", o)
	}
	// An SDK host's failed callback names the callback, as Claude Code
	// 2.1.351 does (parity scenario sdk/hookfail).
	cb := h
	cb.URL = srv.URL + "/callback"
	if o := (&Runner{}).Run(context.Background(), cb, t.TempDir(), Payload{}); !o.Blocked ||
		o.Message != "[callback]: failed; blocking because onFailure is \"block\"\nHook callback hk failed: the SDK host replied with an error or an invalid answer." {
		t.Fatalf("callback failure with onFailure block = %+v", o)
	}
	// A policy refusal.
	r := &Runner{HTTPAllowed: func(string, Hook) (string, []string) { return "HTTP hook blocked: x", nil }}
	if o := r.Run(context.Background(), h, t.TempDir(), Payload{}); !o.Failed || !strings.Contains(o.Message, "HTTP hook blocked: x") {
		t.Fatalf("refused = %+v", o)
	}
	// Not on SessionStart.
	if sel := (&Runner{}).Selected([]Hook{{Event: SessionStart, Type: "http", URL: srv.URL}}, SessionStart, "startup", Payload{}); len(sel) != 0 {
		t.Fatalf("http on SessionStart selected: %+v", sel)
	}
}

func TestMatchHookURL(t *testing.T) {
	for _, c := range []struct {
		pattern, url string
		want         bool
	}{
		{"*", "http://x/y", true},
		{"https://hooks.example.com/*", "https://hooks.example.com/a/b", true},
		{"https://hooks.example.com/*", "http://hooks.example.com/a", false},
		{"https://*.example.com", "https://a.Example.com/any?x=1", true},
		{"https://hooks.example.com", "https://hooks.example.com:8443/x", false},
		{"https://hooks.example.com:*", "https://hooks.example.com:8443/x", true},
		{"https://hooks.example.com/exact", "https://hooks.example.com/exact2", false},
	} {
		if got := MatchHookURL(c.pattern, c.url); got != c.want {
			t.Errorf("MatchHookURL(%q, %q) = %v", c.pattern, c.url, got)
		}
	}
}

func TestPromptAndAgentHooks(t *testing.T) {
	var prompts []string
	var mu sync.Mutex
	r := &Runner{
		Prompt: func(_ context.Context, h Hook, _ Payload, prompt string) (Verdict, error) {
			mu.Lock()
			prompts = append(prompts, prompt)
			mu.Unlock()
			if strings.Contains(prompt, "fail") {
				return Verdict{}, errors.New("model down")
			}
			return Verdict{OK: !strings.Contains(prompt, "rm -rf"), Reason: "dangerous", Impossible: strings.Contains(prompt, "impossible")}, nil
		},
		Agent: func(context.Context, Hook, Payload, string, string) (Verdict, error) {
			return Verdict{OK: false, Reason: "tests did not run"}, nil
		},
	}
	in := Payload{ToolName: "Bash", ToolInput: json.RawMessage(`{"command":"rm -rf /"}`)}
	o := r.Run(context.Background(), Hook{Event: PreToolUse, Type: "prompt", Prompt: "Is this safe? $ARGUMENTS"}, t.TempDir(), in)
	if !o.Blocked || o.Message != "[Is this safe? $ARGUMENTS]: dangerous" || !o.Stopped {
		t.Fatalf("prompt deny = %+v", o)
	}
	if !strings.Contains(prompts[0], `"command":"rm -rf /"`) || strings.Contains(prompts[0], "$ARGUMENTS") {
		t.Fatalf("prompt text = %q", prompts[0])
	}
	o = r.Run(context.Background(), Hook{Event: PreToolUse, Type: "prompt", Prompt: "check", ContinueOnBlock: true}, t.TempDir(), in)
	if !o.Blocked || o.Stopped || !strings.Contains(prompts[1], "check\n\nARGUMENTS: {") {
		t.Fatalf("continueOnBlock = %+v / %q", o, prompts[1])
	}
	o = r.Run(context.Background(), Hook{Event: Stop, Type: "prompt", Prompt: "impossible?"}, t.TempDir(), in)
	if o.Blocked {
		t.Fatalf("impossible stop condition blocked: %+v", o)
	}
	o = r.Run(context.Background(), Hook{Event: PreToolUse, Type: "prompt", Prompt: "fail"}, t.TempDir(), in)
	if o.Blocked || !o.NonBlockingError() || o.Message != "Error executing prompt hook: model down" {
		t.Fatalf("prompt error = %+v", o)
	}
	o = r.Run(context.Background(), Hook{Event: Stop, Type: "agent", Prompt: "verify"}, t.TempDir(), in)
	if !o.Blocked || o.Message != "Agent hook condition was not met: tests did not run" || o.Stopped {
		t.Fatalf("agent = %+v", o)
	}
	o = r.Run(context.Background(), Hook{Event: PermissionRequest, Type: "agent", Prompt: "verify"}, t.TempDir(), in)
	if o.Message != AgentPermissionRequestRefusal {
		t.Fatalf("agent on PermissionRequest = %+v", o)
	}
}

func TestMCPToolHook(t *testing.T) {
	var args string
	r := &Runner{MCPTool: func(_ context.Context, h Hook, _ Payload, a json.RawMessage) (string, bool, error) {
		args = string(a)
		if h.Tool == "bad" {
			return "boom", true, nil
		}
		return `{"decision":"block","reason":"from mcp"}`, false, nil
	}}
	h := Hook{Event: PreToolUse, Type: "mcp_tool", Server: "s", Tool: "t",
		Input: json.RawMessage(`{"path":"${tool_input.file_path}","n":"${tool_input.n}","note":"x ${tool_name} y","missing":"${nope.x}"}`)}
	o := r.Run(context.Background(), h, t.TempDir(), Payload{ToolName: "Write", ToolInput: json.RawMessage(`{"file_path":"/a/b","n":3}`)})
	if !o.Blocked || o.Message != "from mcp" {
		t.Fatalf("mcp = %+v", o)
	}
	var a map[string]any
	_ = json.Unmarshal([]byte(args), &a)
	if a["path"] != "/a/b" || a["n"] != float64(3) || a["note"] != "x Write y" || a["missing"] != "" {
		t.Fatalf("args = %s", args)
	}
	h.Tool = "bad"
	if o := r.Run(context.Background(), h, t.TempDir(), Payload{}); !o.NonBlockingError() || o.Message != "boom" {
		t.Fatalf("mcp error = %+v", o)
	}
}

func TestHookOutputs(t *testing.T) {
	r := &Runner{Overflow: func(_, id, field, text string) (string, error) {
		if id != "SessionStart" || field != "additionalContext" {
			t.Errorf("overflow id %q field %q", id, field)
		}
		return "/tmp/overflow.txt", nil
	}}
	big := strings.Repeat("x", MaxHookText+5)
	o := r.Run(context.Background(), Hook{Event: SessionStart, Command: `printf '%s' '{"hookSpecificOutput":{"hookEventName":"SessionStart","additionalContext":"` + big + `","sessionTitle":"T1","reloadSkills":true,"initialUserMessage":"go"}}'`}, t.TempDir(), Payload{})
	if !strings.HasPrefix(o.AdditionalContext, "<persisted-output>\nOutput too large (9.8KB). Full output saved to: /tmp/overflow.txt\n\nPreview (first 2KB):\nxxx") ||
		!strings.HasSuffix(o.AdditionalContext, "\n...\n</persisted-output>") ||
		o.SessionTitle != "T1" || !o.ReloadSkills || o.InitialUserMessage != "go" {
		t.Fatalf("SessionStart = %+v", o.AdditionalContext[:120])
	}
	o = r.Run(context.Background(), Hook{Event: PostToolUse, Command: `echo '{"hookSpecificOutput":{"hookEventName":"PostToolUse","updatedToolOutput":"replaced"}}'`}, t.TempDir(), Payload{})
	if string(o.UpdatedToolOutput) != `"replaced"` {
		t.Fatalf("updatedToolOutput = %s", o.UpdatedToolOutput)
	}
	o = r.Run(context.Background(), Hook{Event: PermissionRequest, Command: `echo '{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow","updatedInput":{"command":"ls"},"updatedPermissions":[{"type":"addRules","rules":[{"toolName":"Bash","ruleContent":"ls"}],"behavior":"allow","destination":"session"}]}}}'`}, t.TempDir(), Payload{})
	if o.Decision != "allow" || string(o.UpdatedInput) != `{"command":"ls"}` || !strings.Contains(string(o.UpdatedPermissions), "addRules") {
		t.Fatalf("PermissionRequest = %+v", o)
	}
	o = r.Run(context.Background(), Hook{Event: Stop, Command: `printf '{"terminalSequence":"\\u001b]0;title\\u0007"}'`}, t.TempDir(), Payload{})
	if o.TerminalSequence != "\x1b]0;title\x07" || TerminalSequence("\x1b]777;notify;a;b\x1b\\") != "\x1b]777;notify;a;b\x07" {
		t.Fatalf("terminalSequence = %q (%s)", o.TerminalSequence, o.Stdout)
	}
	for seq, ok := range map[string]bool{
		"\x07": true, "\x1b]9;done\x07": true, "\x1b]9;4;1;50\x07": true, "\x1b]9;5 left\x07": false, "\x1b]2;a\x07\x07": true, "\x1b]777;notify;a;b\x1b\\": true, "\x1b]99;x\x07": true,
		"\x1b]52;c;AAAA\x07": false, "\x1b[2J": false, "\x1b]0;a\x1b[31m\x07": false, "x": false, "\x1b]0;" + strings.Repeat("a", 5000) + "\x07": false,
	} {
		if got := TerminalSequence(seq) != ""; got != ok {
			t.Errorf("TerminalSequence(%q) = %v", seq, got)
		}
	}
}

func TestIfAndOnceAndAsync(t *testing.T) {
	var ifs []string
	r := &Runner{If: func(rule string, p Payload) bool {
		ifs = append(ifs, rule)
		return strings.HasPrefix(rule, "Bash(git")
	}}
	list := []Hook{
		{Event: PreToolUse, Command: "true", If: "Bash(git *)"},
		{Event: PreToolUse, Command: "false", If: "Bash(rm *)"},
		{Event: Stop, Command: "true", If: "Bash(git *)"}, // not a tool event: skipped
	}
	if sel := r.Selected(list, PreToolUse, "Bash", Payload{}); len(sel) != 1 || sel[0].If != "Bash(git *)" {
		t.Fatalf("if = %+v", sel)
	}
	if sel := r.Selected(list, Stop, "", Payload{}); len(sel) != 0 {
		t.Fatalf("if on Stop = %+v", sel)
	}

	done := make(chan Outcome, 1)
	var once []Hook
	r = &Runner{
		AsyncDone: func(_ string, _ Payload, o Outcome) { done <- o },
		Once:      func(h Hook) { once = append(once, h) },
	}
	start := time.Now()
	o := r.Run(context.Background(), Hook{Event: PostToolUse, Command: `sleep 1; echo '{"systemMessage":"later"}'`, Async: true}, t.TempDir(), Payload{})
	if !o.Async || o.Blocked || time.Since(start) > 500*time.Millisecond {
		t.Fatalf("async = %+v", o)
	}
	select {
	case o := <-done:
		if o.SystemMessage != "later" {
			t.Fatalf("async outcome = %+v", o)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("async hook never finished")
	}
	r.Run(context.Background(), Hook{Event: PostToolUse, Command: "true", Once: true}, t.TempDir(), Payload{})
	if len(once) != 1 {
		t.Fatalf("once = %v", once)
	}
}

// TestHookEffortEnv (EXT-01): a command hook of an event that carries
// effort gets CLAUDE_EFFORT (and SXH_EFFORT), as Claude Code's
// "if(e.effortLevel!==void 0)o.CLAUDE_EFFORT=e.effortLevel"; an event
// without effort does not.
func TestHookEffortEnv(t *testing.T) {
	r := &Runner{Enrich: func(_ context.Context, _ string, p *Payload) { p.Effort = &Effort{Level: "high"} }}
	cmd := `echo "{\"systemMessage\":\"$CLAUDE_EFFORT/$SXH_EFFORT\"}"`
	if o := r.Run(context.Background(), Hook{Event: PreToolUse, Command: cmd}, t.TempDir(), Payload{ToolName: "Bash"}); o.SystemMessage != "high/high" {
		t.Fatalf("PreToolUse hook effort = %+v", o)
	}
	if o := r.Run(context.Background(), Hook{Event: SessionStart, Command: cmd}, t.TempDir(), Payload{}); o.SystemMessage != "/" {
		t.Fatalf("SessionStart hook effort = %q", o.SystemMessage)
	}
}

// TestOnFailureBlock (EXT-02): a command hook that crashes or times out
// blocks only with onFailure "block" ("[<command>]: failed|timed out;
// blocking because onFailure is "block""), never on Stop, and never
// when it is async.
func TestOnFailureBlock(t *testing.T) {
	r := &Runner{}
	ctx := context.Background()
	crash := Hook{Event: PreToolUse, Command: "echo broken >&2; exit 3"}
	if o := r.Run(ctx, crash, t.TempDir(), Payload{}); o.Blocked || !o.NonBlockingError() {
		t.Fatalf("crash without onFailure = %+v", o)
	}
	crash.OnFailure = "block"
	o := r.Run(ctx, crash, t.TempDir(), Payload{})
	if !o.Blocked || o.Message != "[echo broken >&2; exit 3]: failed; blocking because onFailure is \"block\"\nbroken" {
		t.Fatalf("crash with onFailure block = %+v", o)
	}
	slow := Hook{Event: PreToolUse, Command: "sleep 5", Timeout: 200 * time.Millisecond, OnFailure: "block"}
	if o := r.Run(ctx, slow, t.TempDir(), Payload{}); !o.Blocked || !o.TimedOut || !strings.HasPrefix(o.Message, "[sleep 5]: timed out; blocking because onFailure is \"block\"") {
		t.Fatalf("timeout with onFailure block = %+v", o)
	}
	slow.OnFailure = ""
	if o := r.Run(ctx, slow, t.TempDir(), Payload{}); o.Blocked || !o.TimedOut {
		t.Fatalf("timeout without onFailure = %+v", o)
	}
	crash.Event = Stop
	if o := r.Run(ctx, crash, t.TempDir(), Payload{}); o.Blocked {
		t.Fatalf("onFailure block on Stop = %+v", o)
	}
}
