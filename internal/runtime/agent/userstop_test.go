package agent

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tools"
)

// stallStream sends its deltas, then waits for the call to be cancelled.
type stallStream struct {
	deltas []string
	sent   chan struct{}
}

func (s *stallStream) Next(ctx context.Context) (providers.StreamEvent, error) {
	if len(s.deltas) > 0 {
		d := s.deltas[0]
		s.deltas = s.deltas[1:]
		if len(s.deltas) == 0 {
			close(s.sent)
		}
		return providers.StreamEvent{Kind: providers.EventDelta, Delta: d}, nil
	}
	<-ctx.Done()
	return providers.StreamEvent{}, ctx.Err()
}

func (s *stallStream) Close() error { return nil }

type stallProvider struct{ stream *stallStream }

func (p *stallProvider) Name() string     { return "stall" }
func (p *stallProvider) Models() []string { return []string{"m"} }
func (p *stallProvider) CreateResponse(context.Context, providers.Request) (providers.Stream, error) {
	return p.stream, nil
}

// TUI-STOP (D351 r3-tui item 5): the user stops a turn while the model
// writes. As Claude Code 2.1.351 (live 2026-12-17, captures
// cc-2.1.351/r3-tui): what it wrote stays as its message, then "[Request
// interrupted by user]" follows, and the next prompt joins it in one
// user message. A stop for another reason records nothing.
func TestUserStopKeepsTheReplySoFar(t *testing.T) {
	env := newP0Env(t)
	st := &stallStream{deltas: []string{"Partial words ", "flowing "}, sent: make(chan struct{})}
	loop := env.loop(&stallProvider{stream: st}, DefaultConfig())
	env.store.addUser(t, "trn_a", "write a lot")
	ctx, cancel := context.WithCancelCause(context.Background())
	go func() { <-st.sent; time.Sleep(20 * time.Millisecond); cancel(ErrUserInterrupt) }()
	if _, err := loop.Run(ctx, env.turn("trn_a")); err == nil {
		t.Fatal("a stopped turn ended without an error")
	}
	items := env.store.snapshot()
	if got := itemTypes(items); got != "user_message,assistant_message,context" {
		t.Fatalf("items %s", got)
	}
	var a, c struct{ Text, Source string }
	_ = json.Unmarshal(items[1].Content, &a)
	_ = json.Unmarshal(items[2].Content, &c)
	if a.Text != "Partial words flowing " || c.Text != tools.InterruptedByUser || c.Source != ContextSourceInterrupt {
		t.Fatalf("assistant %+v, context %+v", a, c)
	}
	next, _ := conversation.NewUserMessage("ses_p0", "trn_b", "next")
	msgs := HistoryToMessages(append(items, *next))
	last := msgs[len(msgs)-1]
	if len(msgs) != 3 || msgs[1].Role != providers.RoleAssistant || last.Role != providers.RoleUser || len(last.Blocks) != 2 ||
		last.Blocks[0].(providers.TextBlock).Text != "[Request interrupted by user]\n" || last.Blocks[1].(providers.TextBlock).Text != "next" {
		t.Fatalf("messages %+v", msgs)
	}

	// A cancel that is not the user's stop records nothing.
	env2 := newP0Env(t)
	st2 := &stallStream{deltas: []string{"words"}, sent: make(chan struct{})}
	env2.store.addUser(t, "trn_a", "write")
	ctx2, cancel2 := context.WithCancelCause(context.Background())
	go func() { <-st2.sent; cancel2(errors.New("shutting down")) }()
	_, _ = env2.loop(&stallProvider{stream: st2}, DefaultConfig()).Run(ctx2, env2.turn("trn_a"))
	if got := itemTypes(env2.store.snapshot()); got != "user_message" {
		t.Fatalf("items after another cancel %s", got)
	}
}

// The user stops a turn while a tool runs: Claude Code records the call
// as refused ("…STOP what you are doing…"), from 2.1.352 with the
// correction that it had started (D352-14), and "[Request interrupted by
// user for tool use]" (live 2026-12-17 and 2026-12-20).
func TestUserStopDuringToolIsARefusal(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1", fake.ToolCallStep{CallID: "c1", Tool: "Bash", Args: json.RawMessage(`{"command":"sleep 30"}`)}, fake.TextStep{Chunks: []string{"late"}})
	loop := env.loop(f, DefaultConfig())
	env.store.addUser(t, "trn_a", "sleep")
	ctx, cancel := context.WithCancelCause(context.Background())
	go func() {
		for i := 0; i < 400 && len(env.store.ephemeralOf(event.ToolStarted)) == 0; i++ {
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(200 * time.Millisecond) // the command runs
		cancel(ErrUserInterrupt)
	}()
	start := time.Now()
	if _, err := loop.Run(ctx, env.turn("trn_a")); err == nil {
		t.Fatal("a stopped turn ended without an error")
	}
	if time.Since(start) > 20*time.Second {
		t.Fatal("the tool was not stopped")
	}
	items := env.store.snapshot()
	if got := itemTypes(items); got != "user_message,tool_call,tool_result,context" {
		t.Fatalf("items %s", got)
	}
	msgs := HistoryToMessages(items)
	last := msgs[len(msgs)-1]
	tr, ok := last.Blocks[0].(providers.ToolResultBlock)
	if !ok || tr.Content != tools.UserStoppedRunning || !tr.IsError || last.Blocks[1].(providers.TextBlock).Text != tools.InterruptedForToolUse {
		t.Fatalf("last message %+v", last)
	}
}

// PERM-05: the note given with a "Yes" follows the call's result in the
// same user message, as Claude Code 2.1.351 sends it (live 2026-12-17).
func TestApprovalNoteJoinsTheResults(t *testing.T) {
	user, _ := conversation.NewUserMessage("s", "t", "go")
	call, _ := conversation.NewToolCall("s", "t", "c1", "Bash", json.RawMessage(`{"command":"true"}`))
	res, _ := conversation.NewToolResult("s", "t", "c1", json.RawMessage(`{"output":"ok"}`), false)
	note, _ := conversation.New("s", "t", conversation.Context, json.RawMessage(`{"text":"and be careful","source":"approval_note"}`))
	msgs := HistoryToMessages([]conversation.Item{*user, *call, *res, *note})
	last := msgs[len(msgs)-1]
	if len(msgs) != 3 || len(last.Blocks) != 2 {
		t.Fatalf("messages %+v", msgs)
	}
	if tb, ok := last.Blocks[1].(providers.TextBlock); !ok || tb.Text != "and be careful" {
		t.Fatalf("last message %+v", last)
	}
}
