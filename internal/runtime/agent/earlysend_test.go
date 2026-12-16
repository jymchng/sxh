package agent

import (
	"context"
	"fmt"
	"encoding/json"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/observability"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// heldScript is a HeldHooks hook for the tests: at the model call of
// iteration `at` a held hook runs until release is closed; resend is
// its verdict; said is what it said, given at the next call.
type heldScript struct {
	at      int
	release chan struct{}
	resend  bool
	said    []string
	stop    string

	mu    sync.Mutex
	ended bool
}

func (h *heldScript) hook(_ context.Context, info TurnInfo) Held {
	h.mu.Lock()
	defer h.mu.Unlock()
	switch {
	case info.Iteration == h.at && !h.ended:
		h.ended = true
		return Held{Running: h.release, Resend: func() bool { return h.resend }}
	case h.ended && h.said != nil:
		said := h.said
		h.said = nil
		return Held{Said: said}
	case info.Iteration == h.at && h.stop != "":
		return Held{Stop: h.stop}
	}
	return Held{}
}

func heldLoop(t *testing.T, h *heldScript, steps ...fake.Step) (*Loop, *memStore, *fake.Fake, *workspace.Workspace) {
	t.Helper()
	ws, err := workspace.New(filepath.Join(t.TempDir(), "ws"))
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	if err := builtin.RegisterAll(reg, ws, builtin.DefaultShellConfig()); err != nil {
		t.Fatal(err)
	}
	f := fake.New("fake-1", steps...)
	exec := tools.NewExecutor(reg, nil, 5*time.Second, observability.NewNopLogger(), observability.NewRegistry())
	st := &memStore{items: map[string][]conversation.Item{}}
	cfg := DefaultConfig()
	cfg.Hooks = &Hooks{HeldHooks: []func(context.Context, TurnInfo) Held{h.hook}}
	return New(f, "fake", reg, exec, st, nil, cfg, observability.NewNopLogger()), st, f, ws
}

func (m *memStore) count(typ string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	n := 0
	for _, e := range m.ephemeral {
		if e == typ {
			n++
		}
	}
	for _, e := range m.durable {
		if e.typ == typ {
			n++
		}
	}
	return n
}

// releaseAfter waits until the fake got n requests, gives the stream
// time to arrive, runs check and releases the hook.
func releaseAfter(t *testing.T, f *fake.Fake, n int, release chan struct{}, check func()) {
	t.Helper()
	go func() {
		deadline := time.Now().Add(10 * time.Second)
		for len(f.Requests()) < n && time.Now().Before(deadline) {
			time.Sleep(10 * time.Millisecond)
		}
		time.Sleep(150 * time.Millisecond)
		check()
		close(release)
	}()
}

// OWN-046: while a held hook runs the request is already sent, nothing
// of its reply is published; the hook adds nothing, so the reply is
// kept and published once it ends.
func TestHeldEarlySendKeepsReply(t *testing.T) {
	h := &heldScript{at: 2, release: make(chan struct{})}
	loop, st, f, ws := heldLoop(t, h,
		fake.ToolCallStep{CallID: "c1", Tool: "Write", Args: json.RawMessage(`{"path":"a.txt","content":"a"}`)},
		fake.TextStep{Chunks: []string{"all ", "done"}},
	)
	var early int
	releaseAfter(t, f, 2, h.release, func() { early = st.count(event.MessageDelta) })
	final, err := loop.Run(context.Background(), TurnRequest{SessionID: "s", TurnID: "t", WorkspacePath: ws.Root()})
	if err != nil || final != "all done" {
		t.Fatalf("run: %q %v", final, err)
	}
	if early != 0 {
		t.Fatalf("%d deltas published while the hook ran", early)
	}
	if st.count(event.MessageDelta) == 0 {
		t.Fatal("the kept reply was never published")
	}
	if n := len(f.Requests()); n != 2 {
		t.Fatalf("%d requests, want 2 (sent once)", n)
	}
}

// The hook added context (or blocked): the reply is dropped, nothing
// of it is published or stored, its usage is still recorded, and the
// request is sent again with what the hook said.
func TestHeldEarlySendDropsReply(t *testing.T) {
	h := &heldScript{at: 2, release: make(chan struct{}), resend: true, said: []string{"<system-reminder>\nPostToolUse:Write hook additional context: HOOK-CTX\n</system-reminder>"}}
	loop, st, f, ws := heldLoop(t, h,
		fake.ToolCallStep{CallID: "c1", Tool: "Write", Args: json.RawMessage(`{"path":"a.txt","content":"a"}`)},
		fake.TextStep{Chunks: []string{"DROPPED-REPLY"}, Usage: providers.Usage{InputTokens: 10, OutputTokens: 3}},
		fake.TextStep{Chunks: []string{"second"}},
	)
	releaseAfter(t, f, 2, h.release, func() {})
	final, err := loop.Run(context.Background(), TurnRequest{SessionID: "s", TurnID: "t", WorkspacePath: ws.Root()})
	if err != nil || final != "second" {
		t.Fatalf("run: %q %v", final, err)
	}
	reqs := f.Requests()
	if len(reqs) != 3 {
		t.Fatalf("%d requests, want 3", len(reqs))
	}
	if txt := requestTexts(reqs[2]); !strings.Contains(txt, "HOOK-CTX") || strings.Contains(txt, "DROPPED-REPLY") {
		t.Fatalf("resent request = %s", txt)
	}
	if txt := requestTexts(reqs[1]); strings.Contains(txt, "HOOK-CTX") {
		t.Fatal("the early request already had the hook's context")
	}
	for _, it := range st.items["s"] {
		if strings.Contains(string(it.Content), "DROPPED-REPLY") {
			t.Fatalf("the dropped reply was stored: %s", it.Content)
		}
	}
	if n := st.count(event.MessageDelta); n != 1 {
		t.Fatalf("%d deltas published, want only the second reply's", n)
	}
	if n := st.count(event.UsageRecorded); n != 1 {
		t.Fatalf("usage.recorded %d times, want the dropped reply's once", n)
	}
}

// No tool of the early reply runs before the held hook ends.
func TestHeldEarlySendNoToolBeforeHookEnds(t *testing.T) {
	h := &heldScript{at: 2, release: make(chan struct{})}
	loop, _, f, ws := heldLoop(t, h,
		fake.ToolCallStep{CallID: "c1", Tool: "Write", Args: json.RawMessage(`{"path":"a.txt","content":"a"}`)},
		fake.ToolCallStep{CallID: "c2", Tool: "Write", Args: json.RawMessage(`{"path":"b.txt","content":"b"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	var ranEarly bool
	releaseAfter(t, f, 2, h.release, func() {
		_, err := ws.ReadFile("b.txt", 0)
		ranEarly = err == nil
	})
	if _, err := loop.Run(context.Background(), TurnRequest{SessionID: "s", TurnID: "t", WorkspacePath: ws.Root()}); err != nil {
		t.Fatal(err)
	}
	if ranEarly {
		t.Fatal("the tool ran before the held hook ended")
	}
	if b, err := ws.ReadFile("b.txt", 0); err != nil || string(b) != "b" {
		t.Fatalf("the tool did not run after the hook: %v %q", err, b)
	}
}

// A held hook that ended and stopped the turn ends it before the next
// request.
func TestHeldHookStopEndsTurn(t *testing.T) {
	h := &heldScript{at: 2, stop: "security check failed"}
	h.ended = true
	loop, _, f, ws := heldLoop(t, h,
		fake.ToolCallStep{CallID: "c1", Tool: "Write", Args: json.RawMessage(`{"path":"a.txt","content":"a"}`)},
		fake.TextStep{Chunks: []string{"never"}},
	)
	if _, err := loop.Run(context.Background(), TurnRequest{SessionID: "s", TurnID: "t", WorkspacePath: ws.Root()}); err != nil {
		t.Fatal(err)
	}
	if n := len(f.Requests()); n != 1 {
		t.Fatalf("%d requests, want 1", n)
	}
}

func requestTexts(r providers.Request) string {
	var b strings.Builder
	for _, m := range r.Messages {
		for _, blk := range m.Blocks {
			switch v := blk.(type) {
			case providers.TextBlock:
				b.WriteString(v.Text + "\n")
			case providers.ToolResultBlock:
				b.WriteString(v.Content + "\n")
			}
		}
	}
	return b.String()
}

// PERF-WIRE-13 at the source: while held hooks keep the reply back, the
// deltas of one stream wait as one delta (texts appended, the first
// index kept); other publications keep their place.
func TestHoldGateMergesWaitingDeltas(t *testing.T) {
	running := make(chan struct{})
	g := newHoldGate(&Held{Running: running, Resend: func() bool { return false }})
	var out []string
	delta := func(typ, kind string, i int, text string) {
		d := map[string]any{"turn_id": "t", "iteration": 1, "item_id": "i", "kind": kind, "index": i, "attempt": 1, "delta": text}
		g.publishDelta(typ, d, func() { out = append(out, fmt.Sprintf("%s/%v/%v", typ, d["index"], d["delta"])) })
	}
	delta("message.delta", "text", 0, "a")
	delta("message.delta", "text", 1, "b")
	delta("agent.thinking", "thinking", 0, "x")
	delta("agent.thinking", "thinking", 1, "y")
	delta("message.delta", "text", 2, "c")
	g.publish(func() { out = append(out, "usage") })
	delta("message.delta", "text", 3, "d")
	delta("message.delta", "text", 4, "e")
	close(running)
	if g.wait(context.Background()) {
		t.Fatal("the reply was dropped")
	}
	delta("message.delta", "text", 5, "f")
	want := []string{"message.delta/0/ab", "agent.thinking/0/xy", "message.delta/2/c", "usage", "message.delta/3/de", "message.delta/5/f"}
	if fmt.Sprint(out) != fmt.Sprint(want) {
		t.Fatalf("published %v, want %v", out, want)
	}
}
