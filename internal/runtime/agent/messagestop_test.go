package agent

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tools"
)

// cutTool runs until its context ends and reports what it had, as Grep
// and Glob do for a message sent now.
type cutTool struct{ started chan struct{} }

func (c *cutTool) Definition() tools.Definition {
	return tools.Definition{Name: "Cut", InputSchema: json.RawMessage(`{"type":"object"}`), Effects: []tools.Effect{tools.EffectRead}}
}

func (c *cutTool) Execute(ctx context.Context, _ json.RawMessage) (tools.Result, error) {
	close(c.started)
	<-ctx.Done()
	data := map[string]any{}
	if tools.StoppedForMessage(ctx) {
		data[tools.DataStoppedByMessage] = true
	}
	return tools.Result{Output: "partial", Data: data}, nil
}

// D354-85: the result of a search a message sent now cut stands, and no
// "[Request interrupted …]" follows it (Claude Code 2.1.354, live,
// capture cc-2.1.354/search-cut-short). The user's own stop still
// refuses the call.
func TestMessageStopKeepsThePartialResult(t *testing.T) {
	for _, tc := range []struct {
		cause error
		want  string
		items string
	}{
		{ErrSendNow, "partial", "user_message,tool_call,tool_result"},
		{ErrUserInterrupt, tools.UserStoppedRunning, "user_message,tool_call,tool_result,context"},
	} {
		env := newP0Env(t)
		tool := &cutTool{started: make(chan struct{})}
		if err := env.reg.Register(tool); err != nil {
			t.Fatal(err)
		}
		f := fake.New("fake-1", fake.ToolCallStep{CallID: "c1", Tool: "Cut", Args: json.RawMessage(`{}`)}, fake.TextStep{Chunks: []string{"late"}})
		env.store.addUser(t, "trn_a", "search")
		ctx, cancel := context.WithCancelCause(context.Background())
		go func() {
			select {
			case <-tool.started:
			case <-time.After(20 * time.Second):
			}
			cancel(tc.cause)
		}()
		if _, err := env.loop(f, DefaultConfig()).Run(ctx, env.turn("trn_a")); err == nil {
			t.Fatal("a stopped turn ended without an error")
		}
		items := env.store.snapshot()
		if got := itemTypes(items); got != tc.items {
			t.Fatalf("%v: items %s, want %s", tc.cause, got, tc.items)
		}
		msgs := HistoryToMessages(items)
		r, ok := msgs[len(msgs)-1].Blocks[0].(providers.ToolResultBlock)
		if !ok || r.Content != tc.want {
			t.Errorf("%v: result %+v", tc.cause, r)
		}
	}
}
