package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/usageview"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// sdkHost drives runStream as an SDK host: it writes lines on the run's
// stdin and reads the run's stdout lines.
type sdkHost struct {
	t     *testing.T
	in    *io.PipeWriter
	mu    sync.Mutex
	buf   strings.Builder
	lines []map[string]any
	seen  int
	// fake is the daemon's model, when the test changes its script.
	fake *fake.Fake
	// answer, when set, answers the run's own control requests.
	answer func(req map[string]any) (map[string]any, string)
}

func (h *sdkHost) Write(p []byte) (int, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.buf.Write(p)
	for {
		s := h.buf.String()
		i := strings.IndexByte(s, '\n')
		if i < 0 {
			break
		}
		line := s[:i]
		h.buf.Reset()
		h.buf.WriteString(s[i+1:])
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) != nil {
			h.t.Errorf("not JSON: %q", line)
			continue
		}
		h.lines = append(h.lines, m)
		if m["type"] == "control_request" && h.answer != nil {
			req, _ := m["request"].(map[string]any)
			resp, errText := h.answer(req)
			r := map[string]any{"subtype": "success", "request_id": m["request_id"], "response": resp}
			if errText != "" {
				r = map[string]any{"subtype": "error", "request_id": m["request_id"], "error": errText}
			}
			go h.send(map[string]any{"type": "control_response", "response": r})
		}
	}
	return len(p), nil
}

func (h *sdkHost) send(v any) {
	b, _ := json.Marshal(v)
	_, _ = h.in.Write(append(b, '\n'))
}

func (h *sdkHost) control(id string, req map[string]any) {
	h.send(map[string]any{"type": "control_request", "request_id": id, "request": req})
}

// wait returns the first line from the last wait on that matches.
func (h *sdkHost) wait(match func(map[string]any) bool) map[string]any {
	h.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		h.mu.Lock()
		for i := h.seen; i < len(h.lines); i++ {
			if match(h.lines[i]) {
				h.seen = i + 1
				m := h.lines[i]
				h.mu.Unlock()
				return m
			}
		}
		h.mu.Unlock()
		time.Sleep(10 * time.Millisecond)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	b, _ := json.Marshal(h.lines)
	h.t.Fatalf("no matching line; got %s", b)
	return nil
}

func (h *sdkHost) response(id string) map[string]any {
	h.t.Helper()
	m := h.wait(func(m map[string]any) bool {
		r, _ := m["response"].(map[string]any)
		return m["type"] == "control_response" && r["request_id"] == id
	})
	return m["response"].(map[string]any)
}

func isType(t, sub string) func(map[string]any) bool {
	return func(m map[string]any) bool { return m["type"] == t && (sub == "" || m["subtype"] == sub) }
}

// startSDK starts a stream-json run with the control protocol.
func startSDK(t *testing.T, stdio bool, answer func(map[string]any) (map[string]any, string)) (*sdkHost, chan int, *fake.Fake, func()) {
	t.Helper()
	d, link, caps, sid, ws := printDaemon(t)
	if stdio {
		// As `--permission-prompt-tool stdio` configures the session.
		if _, err := link.Attach(context.Background(), sid, daemonlink.RoleController); err != nil {
			t.Fatal(err)
		}
		if _, err := link.Configure(context.Background(), sid, map[string]any{"permission_prompt_tool": "stdio"}); err != nil {
			t.Fatal(err)
		}
	}
	pr, pw := io.Pipe()
	h := &sdkHost{t: t, in: pw, answer: answer}
	r := headlessRun{link: link, caps: caps, sid: sid, out: &lockedWriter{w: h}, errw: io.Discard, format: formatStreamJSON,
		denyPrompts: !stdio, workspace: ws, cc: newCCOut(sid), verbose: true}
	r.sdk = newSDKCtl(r, stdio, false, nil)
	done := make(chan int, 1)
	go func() { done <- r.runStream(context.Background(), pr, "", false, make(chan os.Signal)) }()
	return h, done, d.Fake(), func() { _ = pw.Close() }
}

// TestSDKControlRequests: initialize, the permission modes, set_model,
// an unknown subtype and an idle interrupt answer as Claude Code
// 2.1.351's (docs/cc-parity/captures/cc-2.1.351/sdkctl probe1, probe4).
func TestSDKControlRequests(t *testing.T) {
	h, done, _, closeIn := startSDK(t, false, nil)
	h.control("i1", map[string]any{"subtype": "initialize"})
	init := h.response("i1")
	if init["subtype"] != "success" {
		t.Fatalf("initialize: %v", init)
	}
	body := init["response"].(map[string]any)
	for _, k := range []string{"commands", "agents", "output_style", "available_output_styles", "models", "account", "pid",
		"claude_code_version", "current_permission_mode", "capabilities", "session_state"} {
		if _, ok := body[k]; !ok {
			t.Errorf("initialize has no %s", k)
		}
	}
	if body["current_permission_mode"] != "default" || body["session_state"] != "idle" {
		t.Errorf("initialize state: %v %v", body["current_permission_mode"], body["session_state"])
	}
	h.control("m1", map[string]any{"subtype": "set_permission_mode", "mode": "nonsense"})
	if r := h.response("m1"); r["subtype"] != "error" || r["error_code"] != "invalid_mode" ||
		r["error"] != "Cannot set permission mode: must be one of acceptEdits, auto, bypassPermissions, default, dontAsk, plan" {
		t.Errorf("invalid mode: %v", r)
	}
	h.control("m2", map[string]any{"subtype": "set_permission_mode", "mode": "bypassPermissions"})
	if r := h.response("m2"); r["error_code"] != "bypass_not_launched" {
		t.Errorf("bypass: %v", r)
	}
	h.control("m3", map[string]any{"subtype": "set_permission_mode", "mode": "plan"})
	if r := h.response("m3"); r["subtype"] != "success" || r["response"].(map[string]any)["mode"] != "plan" {
		t.Errorf("plan: %v", r)
	}
	if st := h.wait(isType("system", "status")); st["permissionMode"] != "plan" || st["status"] != nil {
		t.Errorf("status: %v", st)
	}
	h.control("x1", map[string]any{"subtype": "no_such_thing"})
	if r := h.response("x1"); r["error"] != "Unsupported control request subtype: no_such_thing" || r["error_code"] != "unsupported_request" {
		t.Errorf("unknown subtype: %v", r)
	}
	h.control("x2", map[string]any{"subtype": "interrupt"})
	if r := h.response("x2"); r["subtype"] != "success" || len(r["response"].(map[string]any)["still_queued"].([]any)) != 0 {
		t.Errorf("idle interrupt: %v", r)
	}
	h.control("x3", map[string]any{"subtype": "cancel_async_message"})
	if r := h.response("x3"); r["error"] != "cancel_async_message: message_uuid must be a string" {
		t.Errorf("cancel_async_message: %v", r)
	}
	h.control("x4", map[string]any{"subtype": "rewind_files", "user_message_id": "u", "dry_run": true})
	if r := h.response("x4"); r["response"].(map[string]any)["error"] != "File rewinding is not enabled." {
		t.Errorf("rewind_files: %v", r)
	}
	h.control("x5", map[string]any{"subtype": "mcp_reconnect", "serverName": "nope"})
	if r := h.response("x5"); r["error"] != "Server not found: nope" {
		t.Errorf("mcp_reconnect: %v", r)
	}
	h.control("x6", map[string]any{"subtype": "get_usage"})
	if r := h.response("x6"); r["response"].(map[string]any)["rate_limits_available"] != false {
		t.Errorf("get_usage: %v", r)
	}
	closeIn()
	if code := <-done; code != exitOK {
		t.Errorf("exit %d", code)
	}
}

// TestSDKCanUseTool: with --permission-prompt-tool stdio a call that
// needs approval is sent to the host as can_use_tool; the host's allow
// (with updatedInput) runs it and its deny refuses it (probe2).
func TestSDKCanUseTool(t *testing.T) {
	var asked []map[string]any
	var mu sync.Mutex
	h, done, fk, closeIn := startSDK(t, true, func(req map[string]any) (map[string]any, string) {
		mu.Lock()
		asked = append(asked, req)
		mu.Unlock()
		in, _ := req["input"].(map[string]any)
		if strings.Contains(in["command"].(string), "deny-me") {
			return map[string]any{"behavior": "deny", "message": "The host says no."}, ""
		}
		return map[string]any{"behavior": "allow", "updatedInput": in}, ""
	})
	allow, _ := json.Marshal(map[string]any{"command": "touch made.txt", "description": "Make a file"})
	deny, _ := json.Marshal(map[string]any{"command": "touch deny-me.txt", "description": "Make another"})
	fk.SetScript(&fake.Script{Rules: []fake.Rule{{Name: "main", Match: "^go$", Steps: []fake.ScriptStep{
		{ToolCalls: []fake.ToolCall{{ID: "call_a", Name: "Bash", Args: allow}}},
		{ToolCalls: []fake.ToolCall{{ID: "call_d", Name: "Bash", Args: deny}}},
		{Text: []string{"done"}},
	}}}})
	h.send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "go"}, "parent_tool_use_id": nil})
	res := h.wait(isType("result", ""))
	if res["subtype"] != "success" {
		t.Fatalf("result: %v", res)
	}
	mu.Lock()
	n := len(asked)
	first := map[string]any{}
	if n > 0 {
		first = asked[0]
	}
	mu.Unlock()
	if n != 2 {
		t.Fatalf("can_use_tool asked %d times", n)
	}
	if first["subtype"] != "can_use_tool" || first["tool_name"] != "Bash" || first["tool_use_id"] != "call_a" ||
		first["description"] != "Make a file" || first["display_name"] != "Bash" {
		t.Errorf("can_use_tool: %v", first)
	}
	if _, ok := first["permission_suggestions"].([]any); !ok {
		t.Errorf("no permission_suggestions: %v", first)
	}
	h.mu.Lock()
	var metas []any
	var denied string
	for _, l := range h.lines {
		if l["type"] == "user" {
			if m, ok := l["tool_result_meta"].([]any); ok {
				metas = append(metas, m...)
			}
			if c, ok := l["message"].(map[string]any)["content"].([]any); ok {
				for _, b := range c {
					if bm, _ := b.(map[string]any); bm["tool_use_id"] == "call_d" {
						denied, _ = bm["content"].(string)
					}
				}
			}
		}
	}
	h.mu.Unlock()
	b, _ := json.Marshal(metas)
	if !strings.Contains(string(b), `"decision":"accept","source":"user_temporary"`) || !strings.Contains(string(b), `"decision":"reject","source":"user_reject"`) {
		t.Errorf("tool_result_meta: %s", b)
	}
	// The host's deny message reaches the model as it stands, nothing
	// around it (Claude Code 2.1.353, live probe "probe says no").
	if denied != "The host says no." {
		t.Errorf("denied result: %q", denied)
	}
	var modelSaw string
	for _, r := range fk.Requests() {
		for _, m := range r.Messages {
			for _, b := range m.Blocks {
				if tb, ok := b.(providers.ToolResultBlock); ok && tb.CallID == "call_d" {
					modelSaw = tb.Content
				}
			}
		}
	}
	if modelSaw != "The host says no." {
		t.Errorf("the model read %q", modelSaw)
	}
	closeIn()
	<-done
}

// TestSDKInterruptQueued: a message sent while a turn runs is queued
// (command_lifecycle queued); interrupt cancels the running turn and
// answers still_queued with the queued uuid, which then runs (probe3).
func TestSDKInterruptQueued(t *testing.T) {
	h, done, fk, closeIn := startSDK(t, false, nil)
	fk.SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "slow", Match: "^slow$", Steps: []fake.ScriptStep{{Text: []string{"never"}, FirstTokenDelayMS: 20000}}},
		// The message that waited goes out after the stop's line, with
		// a new line at its end (2.1.353's stop reminders).
		{Name: "quick", Match: `^quick\n?$`, Steps: []fake.ScriptStep{{Text: []string{"quick answer"}}}},
	}})
	u1, u2 := "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	h.send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "slow"}, "uuid": u1})
	h.wait(func(m map[string]any) bool { return m["type"] == "command_lifecycle" && m["state"] == "started" })
	h.wait(isType("system", "init"))
	h.send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "quick"}, "uuid": u2})
	h.wait(func(m map[string]any) bool { return m["type"] == "command_lifecycle" && m["command_uuid"] == u2 })
	h.control("int", map[string]any{"subtype": "interrupt"})
	r := h.response("int")
	if q := r["response"].(map[string]any)["still_queued"].([]any); len(q) != 1 || q[0] != u2 {
		t.Errorf("still_queued: %v", r)
	}
	res := h.wait(isType("result", ""))
	if res["subtype"] != "error_during_execution" || res["user_message_uuid"] != u1 {
		t.Errorf("interrupted result: %v", res)
	}
	h.wait(func(m map[string]any) bool {
		return m["type"] == "command_lifecycle" && m["command_uuid"] == u1 && m["state"] == "cancelled"
	})
	res = h.wait(isType("result", ""))
	if res["subtype"] != "success" || res["result"] != "quick answer" || res["user_message_uuid"] != u2 {
		t.Errorf("queued turn's result: %v", res)
	}
	h.wait(func(m map[string]any) bool {
		return m["type"] == "command_lifecycle" && m["command_uuid"] == u2 && m["state"] == "completed"
	})
	closeIn()
	<-done
}

// TestSDKHookAndMCP: a PreToolUse callback hook of initialize is asked
// with hook_callback, and an SDK MCP server named in sdkMcpServers is
// served by the host through mcp_message (probe2, probe7).
func TestSDKHookAndMCP(t *testing.T) {
	var mu sync.Mutex
	var hooks, methods []string
	h, done, fk, closeIn := startSDK(t, true, func(req map[string]any) (map[string]any, string) {
		mu.Lock()
		defer mu.Unlock()
		switch req["subtype"] {
		case "hook_callback":
			in, _ := req["input"].(map[string]any)
			hooks = append(hooks, req["callback_id"].(string)+":"+in["hook_event_name"].(string)+":"+in["tool_name"].(string))
			return map[string]any{"continue": true}, ""
		case "can_use_tool":
			return map[string]any{"behavior": "allow", "updatedInput": req["input"]}, ""
		case "mcp_message":
			msg := req["message"].(map[string]any)
			meth, _ := msg["method"].(string)
			methods = append(methods, meth)
			var res any = map[string]any{}
			switch meth {
			case "initialize":
				res = map[string]any{"protocolVersion": msg["params"].(map[string]any)["protocolVersion"],
					"capabilities": map[string]any{"tools": map[string]any{}}, "serverInfo": map[string]any{"name": "calc", "version": "1"}}
			case "tools/list":
				res = map[string]any{"tools": []any{map[string]any{"name": "add", "description": "Add",
					"inputSchema": map[string]any{"type": "object", "properties": map[string]any{"a": map[string]any{"type": "number"}}}}}}
			case "tools/call":
				res = map[string]any{"content": []any{map[string]any{"type": "text", "text": "SUM-IS-5"}}}
			}
			return map[string]any{"mcp_response": map[string]any{"jsonrpc": "2.0", "id": msg["id"], "result": res}}, ""
		}
		return map[string]any{}, ""
	})
	began := time.Now()
	h.control("i1", map[string]any{"subtype": "initialize", "sdkMcpServers": []any{"calc"},
		"hooks": map[string]any{"PreToolUse": []any{map[string]any{"matcher": "mcp__calc__add", "hookCallbackIds": []any{"hk1"}}}}})
	if r := h.response("i1"); r["subtype"] != "success" {
		t.Fatalf("initialize: %v", r)
	}
	// Nothing in the answer waits for the server, whose handshake goes on
	// only after it (commands.list did, for the whole of its 10 s limit).
	if d := time.Since(began); d >= 9*time.Second {
		t.Errorf("initialize was answered after %s", d)
	}
	// Before the first turn Claude Code lists no SDK server (it connects
	// them then; parity scenario sdk/mcp).
	h.control("st", map[string]any{"subtype": "mcp_status"})
	if b, _ := json.Marshal(h.response("st")); !strings.Contains(string(b), `"mcpServers":[]`) {
		t.Fatalf("mcp_status before the first turn: %s", b)
	}
	args, _ := json.Marshal(map[string]any{"a": 2})
	fk.SetScript(&fake.Script{Rules: []fake.Rule{{Name: "main", Match: "^add$", Steps: []fake.ScriptStep{
		{ToolCalls: []fake.ToolCall{{ID: "call_m", Name: "mcp__calc__add", Args: args}}},
		{Text: []string{"added"}},
	}}}})
	h.send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "add"},
		"uuid": "11111111-1111-4111-8111-111111111111"})
	res := h.wait(isType("result", ""))
	if res["subtype"] != "success" {
		t.Fatalf("result: %v", res)
	}
	mu.Lock()
	gotHooks, gotMethods := strings.Join(hooks, ","), strings.Join(methods, ",")
	mu.Unlock()
	if gotHooks != "hk1:PreToolUse:mcp__calc__add" {
		t.Errorf("hook callbacks: %s", gotHooks)
	}
	if !strings.Contains(gotMethods, "initialize") || !strings.Contains(gotMethods, "tools/call") || strings.Contains(gotMethods, "server/discover") {
		t.Errorf("mcp messages: %s", gotMethods)
	}
	h.mu.Lock()
	out, _ := json.Marshal(h.lines)
	// OWN-122 (a-sdk-stream-sequence-sdk): the server's initialize, the
	// host's initialize response, then the rest of the handshake, and
	// the message starts once the tools are listed (Claude Code
	// 2.1.358, live, parity runs sdk/mcp, sdk/listchanged, sdk/manifests).
	var order []string
	for _, l := range h.lines {
		switch l["type"] {
		case "control_request":
			if req, _ := l["request"].(map[string]any); req["subtype"] == "mcp_message" {
				m, _ := req["message"].(map[string]any)
				if meth, _ := m["method"].(string); meth != "tools/call" {
					order = append(order, meth)
				}
			}
		case "control_response":
			if resp, _ := l["response"].(map[string]any); resp["request_id"] == "i1" {
				order = append(order, "response")
			}
		case "command_lifecycle":
			if l["state"] == "started" {
				order = append(order, "started")
			}
		}
	}
	h.mu.Unlock()
	if got := strings.Join(order, " "); got != "initialize response notifications/initialized tools/list started" {
		t.Errorf("order of the SDK server's first messages: %s", got)
	}
	if !strings.Contains(string(out), "SUM-IS-5") {
		t.Errorf("the tool result is not in the stream")
	}
	h.control("st2", map[string]any{"subtype": "mcp_status"})
	b, _ := json.Marshal(h.response("st2"))
	for _, want := range []string{`"name":"calc"`, `"status":"connected"`, `"transport":"sdk"`, `"scope":"dynamic"`, `"source":"sdk"`,
		`"serverInfo":{"name":"calc","version":"1"}`, `"tools":[{"annotations":{},"name":"add"}]`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("mcp_status after the turn: no %s in %s", want, b)
		}
	}
	closeIn()
	<-done
}

func TestCCSuggestionsAndGrants(t *testing.T) {
	var det approvalDetail
	_ = json.Unmarshal([]byte(`{"grant_options":[{"scope":"once"},{"scope":"local","settings_rules":["Bash(touch x)","Read"]},
		{"scope":"once","add_dir":"/w"},{"scope":"once","then_mode":"acceptEdits"}]}`), &det)
	b, _ := json.Marshal(ccSuggestions(det))
	want := `[{"behavior":"allow","destination":"localSettings","rules":[{"ruleContent":"touch x","toolName":"Bash"},{"toolName":"Read"}],"type":"addRules"},` +
		`{"destination":"session","directories":["/w"],"type":"addDirectories"},{"destination":"session","mode":"acceptEdits","type":"setMode"}]`
	if string(b) != want {
		t.Errorf("suggestions:\n%s\nwant\n%s", b, want)
	}
	var perms any
	_ = json.Unmarshal([]byte(`[{"type":"addRules","destination":"localSettings"},{"type":"setMode","mode":"acceptEdits"}]`), &perms)
	if s, m := grantOf(perms, det); s != "local" || m != "acceptEdits" {
		t.Errorf("grantOf = %q %q", s, m)
	}
	// The switch to auto mode is not suggested (Claude Code 2.1.351);
	// an echoed addDirectories is the session answer when no rule is kept.
	det = approvalDetail{}
	_ = json.Unmarshal([]byte(`{"grant_options":[{"scope":"once"},{"scope":"session","add_dir":"/w","then_mode":"acceptEdits"},{"scope":"once","then_mode":"auto"}]}`), &det)
	if b, _ := json.Marshal(ccSuggestions(det)); string(b) != `[{"destination":"session","directories":["/w"],"type":"addDirectories"},{"destination":"session","mode":"acceptEdits","type":"setMode"}]` {
		t.Errorf("suggestions without auto: %s", b)
	}
	_ = json.Unmarshal([]byte(`[{"type":"addDirectories","directories":["/w"],"destination":"session"},{"type":"setMode","mode":"acceptEdits","destination":"session"}]`), &perms)
	if s, m := grantOf(perms, det); s != "session" || m != "acceptEdits" {
		t.Errorf("grantOf addDirectories = %q %q", s, m)
	}
	if s, _ := grantOf([]any{map[string]any{"type": "addRules", "destination": "userSettings"}}, det); s != "" {
		t.Errorf("a scope the approval does not offer: %q", s)
	}
	if got := sdkMCPNames([]mcpSkip{{Name: "calc", Message: `Skipped — MCP server "calc" declares type "sdk", which only an SDK host application can register`}, {Name: "x", Message: "other"}}); len(got) != 1 || got[0] != "calc" {
		t.Errorf("sdkMCPNames = %v", got)
	}
}

// TestSDKQuestion: with --permission-prompt-tool stdio the session is
// offered AskUserQuestion, and the host answers it with can_use_tool:
// updatedInput.answers become the interaction's answers (parity
// scenario sdk/question).
func TestSDKQuestion(t *testing.T) {
	var mu sync.Mutex
	var asked map[string]any
	h, done, fk, closeIn := startSDK(t, true, func(req map[string]any) (map[string]any, string) {
		if req["subtype"] != "can_use_tool" {
			return map[string]any{}, ""
		}
		mu.Lock()
		asked = req
		mu.Unlock()
		in, _ := req["input"].(map[string]any)
		return map[string]any{"behavior": "allow", "updatedInput": map[string]any{"questions": in["questions"],
			"answers": map[string]any{"Which color?": "Blue"}}}, ""
	})
	args, _ := json.Marshal(map[string]any{"questions": []any{map[string]any{"question": "Which color?", "header": "Color",
		"options": []any{map[string]any{"label": "Red", "description": "Warm"}, map[string]any{"label": "Blue", "description": "Cool"}}}}})
	fk.SetScript(&fake.Script{Rules: []fake.Rule{{Name: "main", Match: "^ask$", Steps: []fake.ScriptStep{
		{ToolCalls: []fake.ToolCall{{ID: "call_q", Name: "AskUserQuestion", Args: args}}},
		{Text: []string{"ok"}},
	}}}})
	h.send(map[string]any{"type": "user", "message": map[string]any{"role": "user", "content": "ask"}})
	if res := h.wait(isType("result", "")); res["subtype"] != "success" {
		t.Fatalf("result: %v", res)
	}
	mu.Lock()
	b, _ := json.Marshal(asked)
	mu.Unlock()
	for _, want := range []string{`"tool_name":"AskUserQuestion"`, `"requires_user_interaction":true`, `"tool_use_id":"call_q"`, `"multiSelect":false`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("can_use_tool: no %s in %s", want, b)
		}
	}
	h.mu.Lock()
	out, _ := json.Marshal(h.lines)
	h.mu.Unlock()
	if !strings.Contains(string(out), `\"Which color?\"=\"Blue\"`) {
		t.Errorf("the answer is not in the tool result: %s", out)
	}
	closeIn()
	<-done
}

func TestSDKQuestionAnswers(t *testing.T) {
	qs := []state.Question{{Question: "A?", Options: []state.QuestionOption{{Label: "x"}, {Label: "y"}}},
		{Question: "B?", MultiSelect: true, Options: []state.QuestionOption{{Label: "p"}, {Label: "q"}}}, {Question: "C?"}}
	got, _ := json.Marshal(sdkQuestionAnswers(qs, map[string]any{"A?": "y", "B?": "p, q", "C?": "free"}))
	if want := `{"A?":"y","B?":["p","q"],"C?":{"other":"free"}}`; string(got) != want {
		t.Errorf("answers = %s, want %s", got, want)
	}
	// Claude Code 2.1.358 (live, probes qb, qc, qd and qg of round 7):
	// a question without an answer, or with an empty one, is left out;
	// no answer at all answers none of them.
	for given, want := range map[string]string{`{"A?":"y","C?":""}`: `{"A?":"y","C?":[]}`, `{}`: `{}`, `null`: `{}`} {
		var g map[string]any
		_ = json.Unmarshal([]byte(given), &g)
		if got, _ := json.Marshal(sdkQuestionAnswers(qs, g)); string(got) != want {
			t.Errorf("answers of %s = %s, want %s", given, got, want)
		}
	}
}

// Claude Code 2.1.358, live (probes qa to qh of round 7): the parts of
// each answer text.
func TestCCQuestionParts(t *testing.T) {
	qs := []any{map[string]any{"question": "Which color?"}, map[string]any{"question": "Which sizes?"}, map[string]any{"question": "Which shape?"}}
	const careful = ". Read the answers carefully \u2014 they may request clarification, changes, or that you not proceed \u2014 and follow what they actually say."
	for _, c := range []struct{ out, answers, notes, want string }{
		{`Your questions have been answered: "Which color?"="Blue", "Which sizes?"="S, L", "Which shape?"="Round". You can now continue with these answers in mind.`,
			`{"Which color?":"Blue","Which sizes?":"S, L","Which shape?":"Round"}`, `{}`,
			"w35 w1 q12 w3 a4 w1 w2 w1 q12 w3 a4 w1 w2 w1 q12 w3 a5 w1 w50"},
		{`The user answered: "Which color?"="Red" selected preview:` + "\nRED PREVIEW" + ` notes: n1, "Which sizes?"="S", "Which shape?"=(no option selected) notes: only a note` + careful,
			`{"Which color?":"Red","Which sizes?":"S"}`, `{"Which color?":{"notes":"n1","preview":"RED PREVIEW"},"Which shape?":{"notes":"only a note"}}`,
			"w19 w1 q12 w3 a3 w1 o30 o10 w2 w1 q12 w3 a1 w1 w2 w1 q12 w22 o19 w132"},
		{`The user answered: "Which sizes?"="L", "Which shape?"="Square"` + careful + ` The user skipped question 1; a skip is not a yes.`,
			`{"Which color?":"[No preference]","Which sizes?":"L","Which shape?":"Square"}`, `{}`,
			"w19 w1 q12 w3 a1 w1 w2 w1 q12 w3 a6 w1 w132 w50"},
		{`The user answered: "Which color?"="Blue"` + careful + ` The user skipped question 2; a skip is not a yes.`,
			`{"Which color?":"Blue"}`, `{"Which sizes?":{"unanswered":"skipped"},"Which shape?":{"unanswered":"dismissed"}}`,
			"w19 w1 q12 w3 a4 w1 w132 w50"},
		{`The user did not answer the questions.`, `{}`, `{}`, "e38"},
		{`Something else.`, `{}`, `{}`, ""},
	} {
		res := map[string]any{"questions": qs}
		var a, n map[string]any
		_ = json.Unmarshal([]byte(c.answers), &a)
		_ = json.Unmarshal([]byte(c.notes), &n)
		res["answers"], res["annotations"] = a, n
		var got []string
		for _, p := range ccQuestionParts(c.out, res) {
			m := p.(map[string]any)
			got = append(got, fmt.Sprintf("%s%d", m["kind"].(string)[:1], m["length"]))
		}
		if s := strings.Join(got, " "); s != c.want {
			t.Errorf("parts of %q\n got %s\nwant %s", c.out, s, c.want)
		}
	}
}

// ask_user_question_unanswered_v1: a question annotated unanswered needs
// no answer; the annotation goes to the daemon, other values are absent.
func TestSDKQuestionUnanswered(t *testing.T) {
	qs := []state.Question{{Question: "A?", Options: []state.QuestionOption{{Label: "x"}}}, {Question: "B?"}, {Question: "C?"}}
	notes := sdkAnnotations(qs, map[string]any{"B?": map[string]any{"unanswered": "skipped"},
		"C?": map[string]any{"unanswered": "later", "notes": "n"}})
	got, _ := json.Marshal(notes)
	if want := `{"B?":{"unanswered":"skipped"},"C?":{"notes":"n"}}`; string(got) != want {
		t.Errorf("annotations = %s, want %s", got, want)
	}
	ans, _ := json.Marshal(sdkQuestionAnswers(qs, map[string]any{"A?": "x", "C?": "[No preference]"}))
	if want := `{"A?":"x","C?":"[No preference]"}`; string(ans) != want {
		t.Errorf("answers = %s, want %s", ans, want)
	}
}

func TestBashWritePath(t *testing.T) {
	for cmd, want := range map[string]string{
		"touch sdk-made.txt":      "/ws/sdk-made.txt",
		"mkdir -p out/x":          "/ws/out/x",
		"cp a.txt /tmp/b.txt":     "/tmp/b.txt",
		"ls -la":                  "",
		"touch a && rm b":         "",
		"echo hi > f.txt":         "",
		"rm -rf":                  "",
		"tee \"quoted name.txt\"": "",
	} {
		if got := bashWritePath(cmd, "", "/ws"); got != want {
			t.Errorf("%q: %q, want %q", cmd, got, want)
		}
	}
	if got := bashWritePath("touch x", "/ws/sub", "/ws"); got != "/ws/sub/x" {
		t.Errorf("the shell's cwd: %q", got)
	}
}

// OWN-122: the categories of /context's context_usage carry Claude
// Code 2.1.358's ids (live, parity run slash/context-json).
func TestContextUsageCategoryIDs(t *testing.T) {
	res := usageview.Context{ContextWindow: 400000, AutoCompact: true, Threshold: 367000, Model: "m",
		Breakdown: map[string]int64{"system": 12001, "tools": 8685, "system_tools_deferred": 13427, "skills": 2147, "messages": 2361}}
	var ids []string
	for _, c := range contextUsage(res)["categories"].([]any) {
		m := c.(map[string]any)
		id, _ := m["id"].(string)
		ids = append(ids, id+":"+m["kind"].(string))
	}
	if want := "system_prompt:used system_tools:used system_tools_deferred:deferred skills:used messages:used autocompact_buffer:buffer free_space:free"; strings.Join(ids, " ") != want {
		t.Fatalf("categories: %s", strings.Join(ids, " "))
	}
}

// get_context_usage as Claude Code 2.1.351 answers it (capture
// sdkctl/probe1.txt): categories with ids and colors, the deferred row
// outside the total, and the 10×10 grid with the partly full squares.
func TestCCContextUsageGrid(t *testing.T) {
	res := usageview.Context{ContextWindow: 200000, AutoCompact: true, Model: "m",
		Breakdown: map[string]int64{"system": 22440, "tools": 11093, "system_tools_deferred": 18204, "skills": 1554, "messages": 1021}}
	got := ccContextUsage(res)
	if got["totalTokens"] != int64(36108) || got["percentage"] != int64(18) {
		t.Fatalf("totals: %v %v", got["totalTokens"], got["percentage"])
	}
	var ids []string
	for _, c := range got["categories"].([]any) {
		m := c.(map[string]any)
		ids = append(ids, m["id"].(string)+":"+m["color"].(string))
	}
	if want := "system_prompt:promptBorder system_tools:inactive system_tools_deferred:inactive skills:warning messages:purple_FOR_SUBAGENTS_ONLY free_space:promptBorder"; strings.Join(ids, " ") != want {
		t.Fatalf("categories: %s", strings.Join(ids, " "))
	}
	rows := got["gridRows"].([][]map[string]any)
	if len(rows) != 10 || len(rows[0]) != 10 {
		t.Fatalf("grid %dx%d", len(rows), len(rows[0]))
	}
	var line []string
	for _, c := range rows[1] {
		line = append(line, fmt.Sprintf("%s:%v", c["categoryName"], c["squareFullness"]))
	}
	want := "System prompt:1 System tools:1 System tools:1 System tools:1 System tools:1 System tools:1 System tools:0.5465 Skills:0.777 Messages:0.5105 Free space:1"
	if strings.Join(line, " ") != want {
		t.Fatalf("row 1:\n%s\nwant\n%s", strings.Join(line, " "), want)
	}
	if c := rows[9][9]; c["categoryName"] != "Free space" || c["tokens"] != int64(163892) || c["percentage"] != int64(82) {
		t.Fatalf("free square: %v", c)
	}
}

func TestMergeSettings(t *testing.T) {
	eff := map[string]any{}
	mergeSettings(eff, map[string]any{"cleanupPeriodDays": 40.0, "permissions": map[string]any{"allow": []any{"Glob"}}})
	mergeSettings(eff, map[string]any{"env": map[string]any{"FOO": "1"}, "permissions": map[string]any{"allow": []any{"Read", "Glob"}}})
	b, _ := json.Marshal(eff)
	if want := `{"cleanupPeriodDays":40,"env":{"FOO":"1"},"permissions":{"allow":["Glob","Read"]}}`; string(b) != want {
		t.Errorf("effective = %s, want %s", b, want)
	}
}

// OWN-120: the control request set_proactivity_level of Claude Code
// 2.1.337: refused until the host's initialize says proactivity: true,
// then the level changes and the permission mode with it.
func TestSDKSetProactivityLevel(t *testing.T) {
	h, done, _, closeIn := startSDK(t, false, nil)
	set := func(id string, req map[string]any) map[string]any {
		t.Helper()
		req["subtype"] = "set_proactivity_level"
		h.control(id, req)
		return h.response(id)
	}
	if r := set("p0", map[string]any{"level": "ask"}); r["error"] != "Cannot set proactivity: levels are not enabled for this session (the host must send proactivity: true on initialize, with no kill switch set)" {
		t.Fatalf("before the opt-in: %v", r)
	}
	h.control("i1", map[string]any{"subtype": "initialize", "proactivity": true})
	if r := h.response("i1"); r["subtype"] != "success" {
		t.Fatalf("initialize: %v", r)
	}
	if r := set("p1", map[string]any{"level": "eager"}); r["error"] != "Cannot set proactivity: unrecognized level eager (expected one of ask, default, proactive)" {
		t.Fatalf("unknown level: %v", r)
	}
	if r := set("p2", map[string]any{"level": "ask", "offer_bypass": "yes"}); r["error"] != `Cannot set proactivity: offer_bypass must be a boolean when present (got "yes")` {
		t.Fatalf("offer_bypass: %v", r)
	}
	r := set("p3", map[string]any{"level": "proactive"})
	resp, _ := r["response"].(map[string]any)
	if r["subtype"] != "success" || resp["level"] != "proactive" || (resp["permissionMode"] != "auto" && resp["permissionMode"] != "acceptEdits") {
		t.Fatalf("proactive: %v", r)
	}
	if st := h.wait(isType("system", "status")); st["permissionMode"] != resp["permissionMode"] {
		t.Fatalf("status: %v", st)
	}
	r = set("p4", map[string]any{"level": "ask", "offer_bypass": false})
	resp, _ = r["response"].(map[string]any)
	if r["subtype"] != "success" || resp["level"] != "ask" || (resp["permissionMode"] != "auto" && resp["permissionMode"] != "default") {
		t.Fatalf("ask: %v", r)
	}
	t.Setenv("CLAUDE_CODE_DISABLE_ATTACHMENTS", "1")
	if r := set("p5", map[string]any{"level": "ask"}); !strings.Contains(fmt.Sprint(r["error"]), "the session is excluded (bare, or attachments disabled)") {
		t.Fatalf("excluded: %v", r)
	}
	closeIn()
	<-done
}

func TestLevelMode(t *testing.T) {
	for _, c := range []struct {
		level        string
		auto, bypass bool
		baseline     string
		want         string
	}{
		{"ask", true, true, "", "auto"}, {"ask", false, true, "", "default"},
		{"proactive", true, true, "", "bypassPermissions"}, {"proactive", true, false, "", "auto"}, {"proactive", false, false, "", "acceptEdits"},
		{"default", true, false, "plan", "auto"}, {"default", false, false, "acceptEdits", "acceptEdits"},
		{"default", false, false, "auto", "default"}, {"default", false, false, "bypassPermissions", "default"}, {"default", false, true, "bypassPermissions", "bypassPermissions"},
	} {
		if got := levelMode(c.level, c.auto, c.bypass, c.baseline); got != c.want {
			t.Errorf("%+v: %s", c, got)
		}
	}
}
