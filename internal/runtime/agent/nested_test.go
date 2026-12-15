package agent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tools"
)

// nestTool runs one inner Write through the loop's nested runner (a
// stand-in for Code Mode's REPL).
type nestTool struct{ write tools.Definition }

func (n *nestTool) Definition() tools.Definition {
	return tools.Definition{Name: "Nest", InputSchema: json.RawMessage(`{"type":"object"}`)}
}

func (n *nestTool) Execute(ctx context.Context, _ json.RawMessage) (tools.Result, error) {
	run := tools.NestedRunnerFrom(ctx)
	if run == nil {
		return tools.Result{Output: "no runner", IsError: true}, nil
	}
	out := run(ctx, tools.NestedCall{Definition: n.write, Input: json.RawMessage(`{"path":"inner.txt","content":"from inside"}`)})
	return tools.Result{Output: "inner: " + out.Result.Output + " id=" + out.CallID}, nil
}

// CODEMODE-09, 10, 14: an inner call takes the model's tool path under
// its own name (PreToolUse and PostToolUse hooks see Write), is stored
// as a tool_call and tool_result with parent_call_id, and stays out of
// the provider history.
func TestNestedCallTakesTheToolPath(t *testing.T) {
	env := newP0Env(t)
	var write tools.Definition
	for _, d := range env.reg.List() {
		if d.Name == "Write" {
			write = d
		}
	}
	if err := env.reg.Register(&nestTool{write: write}); err != nil {
		t.Fatal(err)
	}
	f := fake.New("fake-1",
		fake.ToolCallStep{CallID: "toolu_outer", Tool: "Nest", Args: json.RawMessage(`{}`), FinalText: "nesting"},
		fake.TextStep{Chunks: []string{"finished"}},
	)
	var mu sync.Mutex
	var seen []string
	hooks := &Hooks{
		BeforeToolCall: []func(context.Context, *ToolCallInfo) (*tools.Result, error){func(ctx context.Context, c *ToolCallInfo) (*tools.Result, error) {
			mu.Lock()
			seen = append(seen, "pre:"+c.Name+":"+tools.ParentCall(ctx))
			mu.Unlock()
			return nil, nil
		}},
		AfterToolCall: []func(context.Context, *ToolCallInfo, *tools.Result){func(_ context.Context, c *ToolCallInfo, r *tools.Result) {
			mu.Lock()
			seen = append(seen, "post:"+c.Name)
			mu.Unlock()
		}},
	}
	loop := env.loop(f, Config{Hooks: hooks})
	env.store.addUser(t, "trn_n", "nest")
	if _, err := loop.Run(context.Background(), env.turn("trn_n")); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(seen, ","); got != "pre:Nest:,pre:Write:toolu_outer,post:Write,post:Nest" {
		t.Fatalf("hook order: %s", got)
	}
	if b, err := os.ReadFile(filepath.Join(env.ws.Root(), "inner.txt")); err != nil || string(b) != "from inside" {
		t.Fatalf("inner write: %q %v", b, err)
	}
	items := env.store.snapshot()
	inner := 0
	for _, it := range items {
		if IsInnerItem(it) {
			inner++
			if !strings.Contains(string(it.Content), `"parent_call_id":"toolu_outer"`) {
				t.Fatalf("inner item: %s", it.Content)
			}
		}
	}
	if inner != 2 {
		t.Fatalf("inner items = %d", inner)
	}
	msgs := HistoryToMessages(items)
	for _, m := range msgs {
		for _, b := range m.Blocks {
			if s, _ := json.Marshal(b); strings.Contains(string(s), `"CallID":"toolu_cc_`) {
				t.Fatalf("inner call in the provider history: %s", s)
			}
		}
	}
	reqs := f.Requests()
	last := reqs[len(reqs)-1]
	for _, m := range last.Messages {
		for _, b := range m.Blocks {
			if s, _ := json.Marshal(b); strings.Contains(string(s), `"CallID":"toolu_cc_`) {
				t.Fatalf("inner call sent to the model: %s", s)
			}
		}
	}
	_ = conversation.ToolCall
}
