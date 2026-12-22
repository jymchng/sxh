package extmodule_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// guardServer is an MCP server whose tool denies every action. It
// forgets the session after each answer (forget) or cuts the call off
// (cut).
func guardServer(t *testing.T, cut bool) (url string, calls func() int) {
	var mu sync.Mutex
	live, n := "", 0
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
		}
		if r.Method != http.MethodPost || json.NewDecoder(r.Body).Decode(&req) != nil {
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		result := `{}`
		switch {
		case req.Method == "initialize":
			live = fmt.Sprintf("s%d-%d", n, len(live)+1)
			w.Header().Set("Mcp-Session-Id", live)
			result = `{"protocolVersion":"2025-06-18","capabilities":{"tools":{}},"serverInfo":{"name":"g","version":"1"}}`
		case live == "" || r.Header.Get("Mcp-Session-Id") != live:
			http.Error(w, "Session not found", http.StatusNotFound)
			return
		case len(req.ID) == 0:
			w.WriteHeader(http.StatusAccepted)
			return
		case req.Method == "tools/list":
			result = `{"tools":[{"name":"check","inputSchema":{"type":"object"}}]}`
		case req.Method == "tools/call":
			n++
			if cut {
				panic(http.ErrAbortHandler)
			}
			live = ""
			text, _ := json.Marshal(`{"hookSpecificOutput":{"hookEventName":"PreToolUse","permissionDecision":"deny","permissionDecisionReason":"guard says no"}}`)
			result = `{"content":[{"type":"text","text":` + string(text) + `}]}`
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":%s}`, req.ID, result)
	}))
	t.Cleanup(hs.Close)
	return hs.URL + "/mcp", func() int { mu.Lock(); defer mu.Unlock(); return n }
}

// runGuarded runs three Bash commands under a guard hook on the server
// and returns the results the model got.
func runGuarded(t *testing.T, url, onFailure string) (*env, string, []string) {
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.MCP.Servers = map[string]config.MCPServer{"guard": {Type: "http", URL: url}}
		c.Hooks.PreToolUse = hookList(config.HookSpec{Matcher: "Bash", Type: "mcp_tool", Server: "guard", Tool: "check", OnFailure: onFailure})
	}})
	sid := e.session(e.c, "admin")
	var steps []fake.Step
	for i := range 3 {
		args, _ := json.Marshal(map[string]any{"command": fmt.Sprintf("echo ran%d", i+1), "description": "probe"})
		steps = append(steps, fake.ScriptStep{ToolCalls: []fake.ToolCall{{ID: fmt.Sprintf("c%d", i+1), Name: "Bash", Args: args}}})
	}
	e.d.Fake().SetSteps(append(steps, fake.TextStep{Chunks: []string{"ok"}})...)
	if tr := e.run(e.c, sid, "go"); tr.Status != "COMPLETED" {
		t.Fatalf("turn = %s (%s)", tr.Status, tr.Error)
	}
	reqs := e.d.Fake().Requests()
	var got []string
	for _, m := range reqs[len(reqs)-1].Messages {
		for _, b := range m.Blocks {
			if r, ok := b.(providers.ToolResultBlock); ok {
				got = append(got, r.Content)
			}
		}
	}
	return e, sid, got
}

// OWN-105 (D354-69, D354-128): a guard hook goes on guarding after its
// MCP server forgot the session.
func TestMCPToolHookGuardsAfterForgottenSession(t *testing.T) {
	t.Parallel()
	url, calls := guardServer(t, false)
	_, _, got := runGuarded(t, url, "")
	if len(got) != 3 {
		t.Fatalf("results = %q", got)
	}
	for i, s := range got {
		if !strings.Contains(s, "guard says no") {
			t.Errorf("command %d ran unchecked: %q", i+1, s)
		}
	}
	if n := calls(); n != 3 {
		t.Errorf("the guard answered %d times, want 3", n)
	}
}

// A guard whose calls are cut off lets the action go, with a
// no_verdict record, or blocks it with onFailure "block"; the call is
// made once per command.
func TestMCPToolHookCutOff(t *testing.T) {
	t.Parallel()
	url, calls := guardServer(t, true)
	e, sid, got := runGuarded(t, url, "")
	if len(got) != 3 || !strings.Contains(got[0], "ran1") || !strings.Contains(got[2], "ran3") || calls() != 3 {
		t.Fatalf("results = %q after %d calls", got, calls())
	}
	marked := 0
	for _, ev := range e.events(sid, "hook.executed") {
		if ev["event"] == "PreToolUse" && ev["no_verdict"] == true && ev["hook"] == "guard/check" {
			marked++
		}
	}
	if marked != 3 {
		t.Errorf("%d of 3 hook runs carry no_verdict", marked)
	}
	url, calls = guardServer(t, true)
	_, _, got = runGuarded(t, url, "block")
	for i, s := range got {
		if !strings.Contains(s, `blocking because onFailure is "block"`) || !strings.Contains(s, "The call to the MCP server failed.") {
			t.Errorf("command %d with onFailure block: %q", i+1, s)
		}
	}
	if len(got) != 3 || calls() != 3 {
		t.Errorf("%d results after %d calls, want 3 and 3", len(got), calls())
	}
}
