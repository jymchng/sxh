package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tools"
)

// D349-31: when a PreToolUse hook defers several calls of one response
// (print mode), the first stays deferred (no result, the turn ends),
// the response's other calls run, and each further deferred call gets
// Claude Code 2.1.349's "make it again" error.
func TestSeveralDeferredCalls(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.MultiToolCallStep{Calls: []fake.ToolCall{
			{ID: "d1", Name: "Bash", Args: json.RawMessage(`{"command":"echo one"}`)},
			{ID: "w", Name: "Write", Args: json.RawMessage(`{"path":"h.txt","content":"ran"}`)},
			{ID: "d2", Name: "Bash", Args: json.RawMessage(`{"command":"echo two"}`)},
		}},
		fake.TextStep{Chunks: []string{"never"}},
	)
	hooks := &Hooks{BeforeToolCall: []func(context.Context, *ToolCallInfo) (*tools.Result, error){func(_ context.Context, c *ToolCallInfo) (*tools.Result, error) {
		if c.Name == "Bash" {
			return &tools.Result{NotRun: true, Data: map[string]any{DataHookDeferred: "PreToolUse:Bash"}}, nil
		}
		return nil, nil
	}}}
	loop := env.loop(f, Config{Hooks: hooks})
	env.store.addUser(t, "trn_d", "go")
	if _, err := loop.Run(context.Background(), env.turn("trn_d")); err != nil {
		t.Fatal(err)
	}
	if n := len(f.Requests()); n != 1 {
		t.Fatalf("the turn went on after the deferral: %d requests", n)
	}
	results := map[string]string{}
	for _, it := range env.store.snapshot() {
		if it.Type == conversation.ToolResult {
			var r struct {
				CallID string `json:"call_id"`
				Output string `json:"output"`
			}
			_ = json.Unmarshal(it.Content, &r)
			results[r.CallID] = r.Output
		}
	}
	if _, ok := results["d1"]; ok {
		t.Fatalf("the first deferred call got a result: %v", results)
	}
	if _, ok := results["w"]; !ok {
		t.Fatalf("the other call did not run: %v", results)
	}
	if !strings.Contains(results["d2"], "A PreToolUse hook deferred this call, but another call from the same response is already waiting. This call did not run. Make it again after that one finishes.") {
		t.Fatalf("second deferred call: %v", results)
	}
	if data, _ := env.ws.ReadFile("h.txt", 0); string(data) != "ran" {
		t.Fatalf("Write did not run: %q", data)
	}
}
