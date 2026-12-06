package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tools"
)

// usage.estimated: streamed characters / 4, approximate, with the item id
// of the response (REND-14).
func TestUsageEstimatedWhileStreaming(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1", fake.TextStep{Chunks: []string{"12345678", "9012"}})
	loop := env.loop(f, DefaultConfig())
	env.store.addUser(t, "trn_a", "go")
	if _, err := loop.Run(context.Background(), env.turn("trn_a")); err != nil {
		t.Fatal(err)
	}
	est := env.store.ephemeralOf(event.UsageEstimated)
	if len(est) == 0 {
		t.Fatal("no usage.estimated")
	}
	last := est[len(est)-1].payload
	if last["output_tokens"] != 3 || last["approximate"] != true || last["turn_id"] != "trn_a" || last["item_id"] == "" {
		t.Fatalf("last estimate = %v", last)
	}
	prev := 0
	for _, e := range est {
		n := e.payload["output_tokens"].(int)
		if n <= prev {
			t.Fatalf("estimates not increasing: %v", est)
		}
		prev = n
	}
}

// Tool-call input counts as output once the message completes.
func TestUsageEstimatedCountsToolInput(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.ToolCallStep{CallID: "a", Tool: "list_directory", Args: json.RawMessage(`{"path":"."}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	loop := env.loop(f, DefaultConfig())
	env.store.addUser(t, "trn_a", "go")
	if _, err := loop.Run(context.Background(), env.turn("trn_a")); err != nil {
		t.Fatal(err)
	}
	est := env.store.ephemeralOf(event.UsageEstimated)
	if len(est) == 0 || est[0].payload["output_tokens"] != 3 { // {"path":"."} is 12 characters
		t.Fatalf("estimates = %v", est)
	}
}

// provider.retrying carries the attempt, the limit, the delay and the
// error kind before each retry (REND-17).
func TestProviderRetryingEvent(t *testing.T) {
	env := newP0Env(t)
	boom := &providers.Error{Provider: "fake", Kind: providers.ErrRateLimit, Retryable: true, Msg: "429 slow down"}
	f := fake.New("fake-1", fake.ErrorStep{Err: boom}, fake.TextStep{Chunks: []string{"ok"}})
	cfg := DefaultConfig()
	cfg.RetryBackoff = 5 * time.Millisecond
	loop := env.loop(f, cfg)
	env.store.addUser(t, "trn_a", "go")
	if final, err := loop.Run(context.Background(), env.turn("trn_a")); err != nil || final != "ok" {
		t.Fatalf("run = %q, %v", final, err)
	}
	re := env.store.ephemeralOf(event.ProviderRetrying)
	if len(re) != 1 {
		t.Fatalf("provider.retrying = %v", re)
	}
	p := re[0].payload
	if p["attempt"] != 2 || p["max_attempts"] != 3 || p["delay_ms"] != int64(5) || p["kind"] != "rate_limit" || p["error"] != "429 slow down" || p["turn_id"] != "trn_a" {
		t.Fatalf("payload = %v", p)
	}
}

// blockTool blocks until its context ends.
type blockTool struct{ started chan struct{} }

func (blockTool) Definition() tools.Definition {
	return tools.Definition{Name: "block", Description: "blocks", InputSchema: json.RawMessage(`{"type":"object"}`)}
}

func (b blockTool) Execute(ctx context.Context, _ json.RawMessage) (tools.Result, error) {
	close(b.started)
	<-ctx.Done()
	return tools.Result{Output: ctx.Err().Error(), IsError: true}, nil
}

// A call cut short by the turn's cancellation stores a result marked
// interrupted, so clients do not show "Error: context canceled" (COMP-32).
func TestInterruptedToolResultIsMarked(t *testing.T) {
	env := newP0Env(t)
	bt := blockTool{started: make(chan struct{})}
	if err := env.reg.Register(bt); err != nil {
		t.Fatal(err)
	}
	f := fake.New("fake-1", fake.ToolCallStep{CallID: "a", Tool: "block", Args: json.RawMessage(`{}`)})
	loop := env.loop(f, DefaultConfig())
	env.store.addUser(t, "trn_a", "go")
	ctx, cancel := context.WithCancel(context.Background())
	go func() {
		<-bt.started
		cancel()
	}()
	_, err := loop.Run(ctx, env.turn("trn_a"))
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("run err = %v", err)
	}
	var got map[string]any
	for _, it := range env.store.snapshot() {
		if it.Type == "tool_result" {
			if err := json.Unmarshal(it.Content, &got); err != nil {
				t.Fatal(err)
			}
		}
	}
	if got == nil || got["interrupted"] != true || got["is_error"] != true {
		t.Fatalf("tool result = %v", got)
	}
}

// An edit_file result carries its hunks (REND-06).
func TestEditResultCarriesHunks(t *testing.T) {
	env := newP0Env(t)
	if err := env.ws.WriteFile("f.txt", []byte("a\nb\nc\nd\ne\nf\n")); err != nil {
		t.Fatal(err)
	}
	f := fake.New("fake-1",
		fake.ToolCallStep{CallID: "r", Tool: "read_file", Args: json.RawMessage(`{"path":"f.txt"}`)},
		fake.ToolCallStep{CallID: "e", Tool: "edit_file", Args: json.RawMessage(`{"path":"f.txt","old_string":"e","new_string":"E"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	loop := env.loop(f, DefaultConfig())
	env.store.addUser(t, "trn_a", "go")
	if _, err := loop.Run(context.Background(), env.turn("trn_a")); err != nil {
		t.Fatal(err)
	}
	var c struct {
		Edit struct {
			Path  string `json:"path"`
			Hunks []struct {
				OldStart int      `json:"old_start"`
				NewStart int      `json:"new_start"`
				OldLines []string `json:"old_lines"`
				NewLines []string `json:"new_lines"`
			} `json:"hunks"`
		} `json:"edit"`
	}
	for _, it := range env.store.snapshot() {
		if it.Type == "tool_result" {
			if err := json.Unmarshal(it.Content, &c); err != nil {
				t.Fatal(err)
			}
		}
	}
	if c.Edit.Path != "f.txt" || len(c.Edit.Hunks) != 1 {
		t.Fatalf("edit = %+v", c.Edit)
	}
	h := c.Edit.Hunks[0]
	if h.OldStart != 2 || h.NewStart != 2 || len(h.OldLines) != 5 || h.OldLines[3] != "e" || h.NewLines[3] != "E" {
		t.Fatalf("hunk = %+v", h)
	}
}
