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

	"github.com/sxh-io/sxh/internal/config"
)

// parseOne decodes one hook entry of the Claude Code settings shape.
func parseOne(t *testing.T, event, entry string) Hook {
	t.Helper()
	byEvent, err := ParseHooksJSON([]byte(`{"`+event+`":[{"matcher":"","hooks":[`+entry+`]}]}`), "")
	if err != nil {
		t.Fatal(err)
	}
	list := FromConfig(byEvent, "user", "test")
	if len(list) != 1 {
		t.Fatalf("hooks = %+v", list)
	}
	return list[0]
}

// TestHandlerTypesParse (EXT-02): Claude Code's handler schemas load;
// required fields are checked; an unknown type is refused; async on a
// non-command hook is ignored like Claude Code's schema does.
func TestHandlerTypesParse(t *testing.T) {
	h := parseOne(t, PreToolUse, `{"type":"http","url":"http://127.0.0.1:1/h","headers":{"Authorization":"Bearer $TOKEN"},"allowedEnvVars":["TOKEN"],"timeout":5,"onFailure":"block","statusMessage":"checking","cloud":"skip"}`)
	if h.HandlerType() != config.HookTypeHTTP || h.URL == "" || h.Command != h.URL || h.Timeout != 5*time.Second || !OnFailureBlocks(h.OnFailure) || h.AllowedEnvVars[0] != "TOKEN" {
		t.Fatalf("http hook = %+v", h)
	}
	h = parseOne(t, Stop, `{"type":"prompt","prompt":"Did the tests pass? $ARGUMENTS","model":"m","continueOnBlock":true,"async":true}`)
	if h.HandlerType() != config.HookTypePrompt || h.Command != h.Prompt || !h.ContinueOnBlock || h.Async {
		t.Fatalf("prompt hook = %+v", h)
	}
	h = parseOne(t, PostToolUse, `{"type":"mcp_tool","server":"plugin:p:s","tool":"lint","input":{"file":"${tool_input.path}"},"if":"Edit(*.go)"}`)
	if h.Command != "plugin:p:s/lint" || h.Input["file"] != "${tool_input.path}" || h.If != "Edit(*.go)" {
		t.Fatalf("mcp_tool hook = %+v", h)
	}
	h = parseOne(t, PreToolUse, `{"type":"command","command":"/bin/echo","args":["a b"],"asyncRewake":true,"rewakeMessage":"x"}`)
	if !h.Async || !h.AsyncRewake || len(h.Args) != 1 {
		t.Fatalf("command hook = %+v", h)
	}
	for _, bad := range []string{
		`{"type":"webhook","url":"http://x"}`,
		`{"type":"http","url":"ftp://x"}`,
		`{"type":"prompt"}`,
		`{"type":"agent","prompt":" "}`,
		`{"type":"mcp_tool","server":"s"}`,
		`{"type":"command","command":"x","shell":"fish"}`,
	} {
		if _, err := ParseHooksJSON([]byte(`{"PreToolUse":[{"hooks":[`+bad+`]}]}`), ""); err == nil {
			t.Errorf("%s: accepted", bad)
		}
	}
}

func TestHTTPHook(t *testing.T) {
	var mu sync.Mutex
	var got []map[string]any
	var auth []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		mu.Lock()
		got = append(got, m)
		auth = append(auth, r.Header.Get("Authorization")+"|"+r.Header.Get("X-Other")+"|"+r.Header.Get("Content-Type"))
		mu.Unlock()
		switch r.URL.Path {
		case "/block":
			_, _ = io.WriteString(w, `{"decision":"block","reason":"not on Fridays"}`)
		case "/empty":
		case "/text":
			_, _ = io.WriteString(w, "fine")
		case "/fail":
			w.WriteHeader(500)
			_, _ = io.WriteString(w, "boom")
		case "/redirect":
			http.Redirect(w, r, "/block", http.StatusFound)
		case "/context":
			_, _ = io.WriteString(w, `{"hookSpecificOutput":{"additionalContext":"lint is clean"}}`)
		}
	}))
	defer srv.Close()
	r := &Runner{LookupEnv: func(k string) (string, bool) {
		return map[string]string{"TOKEN": "s3cret", "OTHER": "leak"}[k], true
	}}
	hook := func(path, onFailure string) Hook {
		return Hook{Event: PreToolUse, Type: config.HookTypeHTTP, URL: srv.URL + path, Command: srv.URL + path, OnFailure: onFailure,
			Headers: map[string]string{"Authorization": "Bearer $TOKEN", "X-Other": "${OTHER}x\r\nInjected: 1"}, AllowedEnvVars: []string{"TOKEN"}}
	}
	p := Payload{SessionID: "s1", HookEventName: PreToolUse, ToolName: "execute_shell", ToolInput: json.RawMessage(`{"command":"ls"}`)}

	o := r.Run(context.Background(), hook("/block", ""), "", p)
	if !o.Blocked || o.Message != "not on Fridays" {
		t.Fatalf("block = %+v", o)
	}
	if got[0]["tool_name"] != "execute_shell" || got[0]["session_id"] != "s1" {
		t.Fatalf("posted input = %v", got[0])
	}
	if auth[0] != "Bearer s3cret|xInjected: 1|application/json" {
		t.Fatalf("headers = %q (only allowed variables are interpolated, no CR/LF)", auth[0])
	}
	if o := r.Run(context.Background(), hook("/empty", ""), "", p); o.Blocked || o.Failed {
		t.Fatalf("empty body = %+v", o)
	}
	if o := r.Run(context.Background(), hook("/context", ""), "", p); o.AdditionalContext != "lint is clean" {
		t.Fatalf("context = %+v", o)
	}
	o = r.Run(context.Background(), hook("/text", ""), "", p)
	if o.Blocked || !o.Failed || !strings.Contains(o.Message, "HTTP hook must return JSON") {
		t.Fatalf("plain text = %+v", o)
	}
	o = r.Run(context.Background(), hook("/fail", ""), "", p)
	if o.Blocked || !o.Failed || !strings.Contains(o.Message, "status 500") {
		t.Fatalf("500 = %+v", o)
	}
	// onFailure "block": the failure blocks the action.
	if o := r.Run(context.Background(), hook("/fail", "block"), "", p); !o.Blocked {
		t.Fatalf("500 with onFailure block = %+v", o)
	}
	// No redirect is followed.
	if o := r.Run(context.Background(), hook("/redirect", ""), "", p); o.Blocked || !o.Failed {
		t.Fatalf("redirect = %+v", o)
	}
}

// TestOnFailure: a failed command hook blocks with onFailure "block",
// except on Stop (Claude Code ignores it there) and for async hooks.
func TestOnFailure(t *testing.T) {
	r := &Runner{}
	h := Hook{Event: PreToolUse, Command: "exit 1", OnFailure: "block"}
	if o := r.Run(context.Background(), h, t.TempDir(), Payload{}); !o.Blocked || !o.Failed {
		t.Fatalf("exit 1 with onFailure block = %+v", o)
	}
	h.OnFailure = "anything-else" // any other value reads as block
	if o := r.Run(context.Background(), h, t.TempDir(), Payload{}); !o.Blocked {
		t.Fatalf("onFailure other value = %+v", o)
	}
	h.OnFailure = "continue"
	if o := r.Run(context.Background(), h, t.TempDir(), Payload{}); o.Blocked {
		t.Fatalf("onFailure continue = %+v", o)
	}
	h = Hook{Event: Stop, Command: "exit 1", OnFailure: "block"}
	if o := r.Run(context.Background(), h, t.TempDir(), Payload{}); o.Blocked {
		t.Fatalf("Stop ignores onFailure = %+v", o)
	}
	h = Hook{Event: PreToolUse, Command: `echo '{"decision": broken}'`, OnFailure: "block"}
	if o := r.Run(context.Background(), h, t.TempDir(), Payload{}); !o.Blocked || !strings.Contains(o.Message, "not valid JSON") {
		t.Fatalf("invalid JSON with onFailure block = %+v", o)
	}
	h = Hook{Event: PreToolUse, Command: "sleep 5", OnFailure: "block", Timeout: 100 * time.Millisecond}
	if o := r.Run(context.Background(), h, t.TempDir(), Payload{}); !o.Blocked || !o.TimedOut {
		t.Fatalf("timeout with onFailure block = %+v", o)
	}
}

// TestCommandExecForm: args spawn the command directly, no shell.
func TestCommandExecForm(t *testing.T) {
	r := &Runner{}
	h := Hook{Event: UserPromptSubmit, Command: "/bin/echo", Args: []string{"$HOME; not a shell"}}
	o := r.Run(context.Background(), h, t.TempDir(), Payload{})
	if o.ExitCode != 0 || strings.TrimSpace(o.Stdout) != "$HOME; not a shell" {
		t.Fatalf("exec form = %+v", o)
	}
}

func TestPromptHook(t *testing.T) {
	var calls []string
	answer := `{"ok": false, "reason": "the command deletes files"}`
	r := &Runner{Model: func(_ context.Context, h Hook, p Payload, system, user string, transcript bool) (string, error) {
		calls = append(calls, system+"\n--\n"+user+"\n--transcript="+map[bool]string{true: "yes", false: "no"}[transcript])
		return "```json\n" + answer + "\n```", nil
	}}
	p := Payload{HookEventName: PreToolUse, ToolName: "execute_shell", ToolInput: json.RawMessage(`{"command":"rm -rf /"}`)}
	h := Hook{Event: PreToolUse, Type: config.HookTypePrompt, Prompt: "Refuse destructive commands: $ARGUMENTS", Command: "Refuse destructive commands: $ARGUMENTS"}
	o := r.Run(context.Background(), h, "", p)
	if !o.Blocked || !o.StopTurn || o.Message != "the command deletes files" {
		t.Fatalf("prompt block = %+v", o)
	}
	if !strings.Contains(calls[0], "You are evaluating a hook in sxh") || !strings.Contains(calls[0], `"command":"rm -rf /"`) ||
		strings.Contains(calls[0], "$ARGUMENTS") || !strings.HasSuffix(calls[0], "--transcript=no") {
		t.Fatalf("prompt call = %s", calls[0])
	}
	if got := BlockReason(PreToolUse, "execute_shell", o); got != "PreToolUse:execute_shell hook error: [Refuse destructive commands: $ARGUMENTS]: the command deletes files" {
		t.Fatalf("block reason = %q", got)
	}
	h.ContinueOnBlock = true
	if o := r.Run(context.Background(), h, "", p); !o.Blocked || o.StopTurn {
		t.Fatalf("continueOnBlock = %+v", o)
	}
	// Stop: the transcript is asked for; ok false continues the session
	// (a block), impossible true does not.
	h = Hook{Event: Stop, Type: config.HookTypePrompt, Prompt: "tests pass"}
	o = r.Run(context.Background(), h, "", Payload{HookEventName: Stop})
	if !o.Blocked || o.StopTurn || !strings.Contains(calls[len(calls)-1], "stop-condition hook") || !strings.Contains(calls[len(calls)-1], "Condition: tests pass") ||
		!strings.HasSuffix(calls[len(calls)-1], "--transcript=yes") {
		t.Fatalf("Stop prompt = %+v / %s", o, calls[len(calls)-1])
	}
	answer = `{"ok": false, "impossible": true, "reason": "no test suite"}`
	if o := r.Run(context.Background(), h, "", Payload{HookEventName: Stop}); o.Blocked || !o.Impossible {
		t.Fatalf("impossible = %+v", o)
	}
	answer = `{"ok": true, "reason": "fine"}`
	if o := r.Run(context.Background(), h, "", Payload{}); o.Blocked || o.Failed || o.ExitCode != 0 {
		t.Fatalf("ok = %+v", o)
	}
	answer = `I think it is fine`
	if o := r.Run(context.Background(), h, "", Payload{}); o.Blocked || !o.Failed {
		t.Fatalf("no JSON = %+v", o)
	}
	r.Model = func(context.Context, Hook, Payload, string, string, bool) (string, error) {
		return "", errors.New("down")
	}
	if o := r.Run(context.Background(), Hook{Event: PreToolUse, Type: config.HookTypePrompt, Prompt: "x", OnFailure: "block"}, "", Payload{}); !o.Blocked ||
		!strings.Contains(o.Message, "Error executing prompt hook: down") {
		t.Fatalf("model error with onFailure block = %+v", o)
	}
}

func TestAgentHook(t *testing.T) {
	var prompt string
	r := &Runner{Agent: func(_ context.Context, h Hook, p Payload, pr string) (string, error) {
		prompt = pr
		return "I checked.\n{\"ok\": false, \"reason\": \"no test ran\"}", nil
	}}
	o := r.Run(context.Background(), Hook{Event: Stop, Type: config.HookTypeAgent, Prompt: "Verify that unit tests ran and passed."}, "", Payload{})
	if !o.Blocked || o.StopTurn || o.Message != "Agent hook condition was not met: no test ran" {
		t.Fatalf("agent = %+v", o)
	}
	if !strings.Contains(prompt, "verifying a stop condition") || !strings.Contains(prompt, "Verify that unit tests ran and passed.") {
		t.Fatalf("agent prompt = %s", prompt)
	}
}

func TestMCPToolHook(t *testing.T) {
	var args map[string]any
	text, isErr := `{"decision":"block","reason":"lint failed"}`, false
	r := &Runner{MCPTool: func(_ context.Context, h Hook, p Payload, a map[string]any) (string, bool, error) {
		args = a
		return text, isErr, nil
	}}
	h := Hook{Event: PostToolUse, Type: config.HookTypeMCPTool, Server: "lint", Tool: "check",
		Input: map[string]any{"file": "${tool_input.path}", "n": 3, "all": "${tool_input}", "missing": "${nope.x}"}}
	p := Payload{ToolName: "edit_file", ToolInput: json.RawMessage(`{"path":"a.go"}`)}
	o := r.Run(context.Background(), h, "", p)
	if !o.Blocked || o.Message != "lint failed" {
		t.Fatalf("mcp_tool = %+v", o)
	}
	if args["file"] != "a.go" || args["n"] != 3 || args["all"] != `{"path":"a.go"}` || args["missing"] != "" {
		t.Fatalf("interpolated input = %v", args)
	}
	text, isErr = "server exploded", true
	if o := r.Run(context.Background(), h, "", p); o.Blocked || !o.Failed || o.Message != "server exploded" {
		t.Fatalf("tool error = %+v", o)
	}
	h.OnFailure = "block"
	if o := r.Run(context.Background(), h, "", p); !o.Blocked {
		t.Fatalf("tool error with onFailure block = %+v", o)
	}
}

// TestIfAndAsync: "if" filters tool-event hooks; async hooks run in the
// background and report through AsyncDone.
func TestIfAndAsync(t *testing.T) {
	done := make(chan Outcome, 1)
	r := &Runner{
		If:        func(rule string) bool { return rule == "Bash(git *)" },
		AsyncDone: func(o Outcome) { done <- o },
	}
	list := []Hook{
		{Event: PreToolUse, Command: "exit 2", If: "Bash(rm *)"},
		{Event: PreToolUse, Command: `echo '{"additionalContext":"later"}'`, Async: true},
		{Event: PreToolUse, Command: "echo ran >&2; exit 2", If: "Bash(git *)"},
	}
	res := r.Dispatch(context.Background(), list, PreToolUse, "execute_shell", t.TempDir(), Payload{}, nil)
	if len(res.Outcomes) != 1 || !res.Blocked || !strings.Contains(res.Reason, "ran") {
		t.Fatalf("dispatch = %+v", res)
	}
	select {
	case o := <-done:
		if o.AdditionalContext != "later" {
			t.Fatalf("async outcome = %+v", o)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("async hook did not report")
	}
	// "if" is ignored on events without a tool.
	res = r.Dispatch(context.Background(), []Hook{{Event: Stop, Command: "exit 2", If: "Bash(rm *)"}}, Stop, "", t.TempDir(), Payload{}, nil)
	if !res.Blocked {
		t.Fatalf("if on Stop = %+v", res)
	}
}
