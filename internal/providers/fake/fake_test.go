package fake

import (
	"context"
	"errors"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

func TestFakeTextScript(t *testing.T) {
	ctx := context.Background()
	f := New("fake-1", TextStep{Chunks: []string{"hel", "lo ", "world"}, Usage: providers.Usage{InputTokens: 3, OutputTokens: 9}})
	stream, err := f.CreateResponse(ctx, providers.Request{Model: "fake-1"})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var text string
	var usage *providers.Usage
	for {
		ev, err := stream.Next(ctx)
		if err != nil {
			if err == providers.ErrStreamClosed {
				break
			}
			t.Fatalf("next: %v", err)
		}
		switch ev.Kind {
		case providers.EventDelta:
			text += ev.Delta
		case providers.EventMessageComplete:
			usage = ev.Usage
			if ev.Message.Text() != "hello world" {
				t.Fatalf("final text = %q", ev.Message.Text())
			}
		case providers.EventError:
			t.Fatalf("unexpected stream error: %v", ev.Err)
		}
	}
	if text != "hello world" {
		t.Fatalf("deltas = %q", text)
	}
	if usage == nil || usage.InputTokens != 3 || usage.OutputTokens != 9 {
		t.Fatalf("usage wrong: %+v", usage)
	}
	if reqs := f.Requests(); len(reqs) != 1 {
		t.Fatalf("requests recorded = %d", len(reqs))
	}
}

func TestFakeToolCallScript(t *testing.T) {
	ctx := context.Background()
	f := New("fake-1", ToolCallStep{CallID: "call_1", Tool: "read_file", Args: []byte(`{"path":"a.txt"}`), Thinking: "let me look", FinalText: "checking"})
	stream, err := f.CreateResponse(ctx, providers.Request{})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var msg *providers.Message
	for {
		ev, err := stream.Next(ctx)
		if err != nil {
			if err == providers.ErrStreamClosed {
				break
			}
			t.Fatalf("next: %v", err)
		}
		if ev.Kind == providers.EventMessageComplete {
			msg = ev.Message
		}
	}
	if msg == nil {
		t.Fatal("no completion")
	}
	uses := msg.ToolUses()
	if len(uses) != 1 || uses[0].Name != "read_file" || uses[0].CallID != "call_1" {
		t.Fatalf("tool uses wrong: %+v", uses)
	}
	if string(uses[0].Input) != `{"path":"a.txt"}` {
		t.Fatalf("args wrong: %s", uses[0].Input)
	}
	if msg.Text() != "checking" {
		t.Fatalf("final text = %q", msg.Text())
	}
}

func TestFakeErrorAndInterrupt(t *testing.T) {
	ctx := context.Background()
	boom := errors.New("quota exceeded")
	f := New("fake-1", ErrorStep{Err: boom})
	stream, _ := f.CreateResponse(ctx, providers.Request{})
	if _, err := stream.Next(ctx); err == nil || !errors.Is(err, boom) {
		t.Fatalf("error step: %v", err)
	}
	stream.Close()

	f2 := New("fake-1", StreamInterruptStep{Deltas: []string{"par", "tial"}, Err: boom})
	s2, _ := f2.CreateResponse(ctx, providers.Request{})
	deltas := 0
	for {
		ev, err := s2.Next(ctx)
		if err != nil {
			if !errors.Is(err, boom) {
				t.Fatalf("interrupt error: %v", err)
			}
			break
		}
		deltas++
		_ = ev
	}
	if deltas != 2 {
		t.Fatalf("interrupt deltas = %d", deltas)
	}
	s2.Close()
}

func TestFakeScriptExhaustion(t *testing.T) {
	f := New("fake-1") // no steps
	if f.Remaining() != 0 {
		t.Fatal("remaining must be 0")
	}
	if _, err := f.CreateResponse(context.Background(), providers.Request{}); err == nil {
		t.Fatal("exhausted script must fail")
	}
	if f.Name() != "fake" || len(f.Models()) != 1 {
		t.Fatal("identity methods")
	}
}

func TestFakeDeterministicOrdering(t *testing.T) {
	ctx := context.Background()
	f := New("m",
		TextStep{Chunks: []string{"one"}},
		TextStep{Chunks: []string{"two"}},
	)
	for _, want := range []string{"one", "two"} {
		s, err := f.CreateResponse(ctx, providers.Request{})
		if err != nil {
			t.Fatal(err)
		}
		ev, err := s.Next(ctx)
		if err != nil || ev.Delta != want {
			t.Fatalf("step out of order: %v %v (want %s)", ev, err, want)
		}
		s.Close()
	}
	if f.Remaining() != 0 {
		t.Fatal("script must be consumed in order")
	}
}
