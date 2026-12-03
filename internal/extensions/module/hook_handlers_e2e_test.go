package extmodule_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// TestHTTPAndPromptHooksThroughDaemon (EXT-02): an http hook receives
// the PreToolUse input and its JSON answer denies the call; a prompt
// hook asks the session's model and its ok: false denies the call and
// ends the turn (no continueOnBlock); hooks.list reports the types.
func TestHTTPAndPromptHooksThroughDaemon(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var posted []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		var m map[string]any
		_ = json.Unmarshal(b, &m)
		mu.Lock()
		posted = append(posted, m)
		mu.Unlock()
		_, _ = io.WriteString(w, `{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"no reading from the web hook"}}`)
	}))
	defer srv.Close()
	e := newEnv(t, envOpts{
		files: map[string]string{"secret.txt": "TOP-SECRET-CONTENT"},
		configure: func(c *config.Config) {
			c.Hooks.PreToolUse = hookList(
				config.HookSpec{Matcher: "read_file", Type: "http", URL: srv.URL + "/hook"},
				config.HookSpec{Matcher: "list_directory", Type: "prompt", Prompt: "Refuse listing directories. Input: $ARGUMENTS"},
			)
		},
	})
	ctx := context.Background()
	sid := e.session(e.c, "controller")
	hl, err := e.c.HooksList(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if hl.Hooks[0].Type != "http" || hl.Hooks[0].Command != srv.URL+"/hook" || hl.Hooks[1].Type != "prompt" || hl.Hooks[1].TimeoutMS != 30000 {
		t.Fatalf("hooks.list = %+v", hl.Hooks)
	}

	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c1", Tool: "read_file", Args: json.RawMessage(`{"path":"secret.txt"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	if tr := e.run(e.c, sid, "read it"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	reqs := e.d.Fake().Requests()
	last := reqText(reqs[len(reqs)-1])
	if !strings.Contains(last, "no reading from the web hook") || strings.Contains(last, "TOP-SECRET-CONTENT") {
		t.Fatalf("http hook did not deny the call: %s", last)
	}
	mu.Lock()
	if len(posted) != 1 || posted[0]["hook_event_name"] != "PreToolUse" || posted[0]["tool_name"] != "read_file" {
		t.Fatalf("posted = %v", posted)
	}
	mu.Unlock()

	// Prompt hook: the second model call is the hook's.
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "c2", Tool: "list_directory", Args: json.RawMessage(`{"path":"."}`)},
		fake.TextStep{Chunks: []string{`{"ok": false, "reason": "listing is refused"}`}},
		fake.TextStep{Chunks: []string{"should not be reached"}},
	)
	n := len(e.d.Fake().Requests())
	tr := e.run(e.c, sid, "list")
	if tr.Status != "CANCELLED" {
		t.Fatalf("a prompt hook's block did not end the turn: %+v", tr)
	}
	reqs = e.d.Fake().Requests()
	if len(reqs) != n+2 {
		t.Fatalf("model calls = %d, want 2 (turn + hook)", len(reqs)-n)
	}
	hookReq := reqText(reqs[n+1])
	if !strings.Contains(hookReq, "You are evaluating a hook in sxh") || !strings.Contains(hookReq, `\"tool_name\":\"list_directory\"`) {
		t.Fatalf("prompt hook request = %s", hookReq)
	}
	var blocked map[string]any
	for _, ev := range e.events(sid, "hook.executed") {
		if ev["tool"] == "list_directory" {
			blocked = ev
		}
	}
	if blocked == nil || blocked["blocked"] != true || blocked["message"] != "listing is refused" {
		t.Fatalf("hook.executed = %v", blocked)
	}
}

// TestMCPToolAndAsyncHooks (EXT-02): an mcp_tool hook calls a
// configured server's tool with ${path} input and its text is
// UserPromptSubmit context; an async hook's additionalContext reaches
// the model at the next turn; an asyncRewake hook that exits 2 starts a
// turn with its output.
func TestMCPToolAndAsyncHooks(t *testing.T) {
	t.Parallel()
	log := hookLog{t: t, dir: t.TempDir()}
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"probe": mcpServerConfig()}
		c.Hooks.UserPromptSubmit = hookList(config.HookSpec{
			Type: "mcp_tool", Server: "probe", Tool: "echo", Input: map[string]any{"text": "MCP-HOOK-SAYS ${prompt}"},
		})
		c.Hooks.Stop = hookList(
			config.HookSpec{Command: `cat >/dev/null; echo '{"additionalContext":"ASYNC-HOOK-NOTE"}'`, Async: true},
			config.HookSpec{Command: `cat >/dev/null; if [ ! -f '` + log.dir + `/woke' ]; then touch '` + log.dir + `/woke'; echo "lint found 3 problems" >&2; exit 2; fi`, AsyncRewake: true},
		)
	}})
	sid := e.session(e.c, "controller")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"one"}}, fake.TextStep{Chunks: []string{"woken"}}, fake.TextStep{Chunks: []string{"two"}})
	if tr := e.run(e.c, sid, "first prompt"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	if txt := reqText(e.d.Fake().Requests()[0]); !strings.Contains(txt, "MCP-HOOK-SAYS first prompt") {
		t.Fatalf("mcp_tool hook context missing: %s", txt)
	}
	// The asyncRewake hook starts a turn with its output.
	var woke string
	waitFor(t, "the asyncRewake turn", func() bool {
		for _, r := range e.d.Fake().Requests() {
			if s := reqText(r); strings.Contains(s, "lint found 3 problems") {
				woke = s
				return true
			}
		}
		return false
	})
	if !strings.Contains(woke, `Stop hook blocking error from command`) {
		t.Fatalf("rewake input = %s", woke)
	}
	// Both async hooks were recorded.
	waitFor(t, "async hook records", func() bool {
		n := 0
		for _, ev := range e.events(sid, "hook.executed") {
			if ev["event"] == "Stop" {
				n++
			}
		}
		return n >= 2
	})
	// Wait for the woken turn to end before the next prompt.
	waitFor(t, "idle session", func() bool {
		var s struct {
			ActiveTurnID string `json:"active_turn_id"`
		}
		_ = e.c.Do(context.Background(), "session.get", map[string]any{"session_id": sid}, &s)
		return s.ActiveTurnID == ""
	})
	if tr := e.run(e.c, sid, "second prompt"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	found := false
	for _, r := range e.d.Fake().Requests() {
		found = found || strings.Contains(reqText(r), "ASYNC-HOOK-NOTE")
	}
	if !found {
		t.Fatal("the async hook's additionalContext did not reach a later turn")
	}
}

// TestAgentHookThroughDaemon (EXT-02): an agent hook on Stop runs a
// verifier subagent; its ok: false keeps the session working with
// "Agent hook condition was not met: …".
func TestAgentHookThroughDaemon(t *testing.T) {
	t.Parallel()
	e := newEnv(t, envOpts{
		modules: func() []application.Module { return []application.Module{application.NewAgentsModule()} },
		configure: func(c *config.Config) {
			c.Hooks.Stop = hookList(config.HookSpec{Type: "agent", Prompt: "Verify that unit tests ran and passed."})
		},
	})
	sid := e.session(e.c, "controller")
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "verifier", Match: "verifying a stop condition", Steps: []fake.ScriptStep{
			{Text: []string{`{"ok": false, "reason": "no test run in the transcript"}`}},
			{Text: []string{`{"ok": true, "reason": "tests ran"}`}},
		}},
		{Name: "main", Match: "run the tests", Steps: []fake.ScriptStep{{Text: []string{"done"}}}},
		{Name: "feedback", Match: "Stop hook feedback", Steps: []fake.ScriptStep{{Text: []string{"ran them now"}}}},
	}})
	if tr := e.run(e.c, sid, "run the tests"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %+v", tr)
	}
	waitFor(t, "the Stop hook feedback turn", func() bool {
		for _, r := range e.d.Fake().Requests() {
			if strings.Contains(reqText(r), "Agent hook condition was not met: no test run in the transcript") {
				return true
			}
		}
		return false
	})
}
