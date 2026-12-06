package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

func itemTypes(items []conversation.Item) string {
	var out []string
	for _, it := range items {
		out = append(out, string(it.Type))
	}
	return strings.Join(out, ",")
}

// AtToolRoundBoundary hooks run before every provider call, after every
// tool result of the previous iteration is stored, in registration order
// (steering, then messages); what they inject follows the tool results in
// the request and stays in the running conversation.
func TestAtToolRoundBoundaryOrderAndPlacement(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.MultiToolCallStep{Calls: []fake.ToolCall{
			{ID: "a", Name: "write_file", Args: json.RawMessage(`{"path":"a.txt","content":"A"}`)},
			{ID: "b", Name: "list_directory", Args: json.RawMessage(`{"path":"."}`)},
		}},
		fake.TextStep{Chunks: []string{"second"}},
	)

	var mu sync.Mutex
	var trace []string
	seen := map[int]string{}
	inject := func(label string, at int) RoundBoundaryHook {
		return func(ctx context.Context, cs *CallState) ([]providers.Message, error) {
			mu.Lock()
			trace = append(trace, fmt.Sprintf("%s:%d", label, cs.Iteration))
			if label == "steer" {
				seen[cs.Iteration] = itemTypes(env.store.snapshot())
			}
			mu.Unlock()
			if cs.Iteration != at {
				return nil, nil
			}
			// Contract: persist what is injected.
			it, _ := conversation.NewUserMessage(cs.SessionID, cs.TurnID, label+" input")
			_ = env.store.CommitMessage(ctx, cs.SessionID, cs.TurnID, it)
			return []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: label + " input"}}}}, nil
		}
	}
	steer := &Hooks{AtToolRoundBoundary: []RoundBoundaryHook{inject("steer", 2)}}
	msgs := &Hooks{AtToolRoundBoundary: []RoundBoundaryHook{inject("message", 2)},
		BeforeModelCall: []func(context.Context, *CallState) error{func(_ context.Context, cs *CallState) error {
			mu.Lock()
			trace = append(trace, fmt.Sprintf("before:%d", cs.Iteration))
			mu.Unlock()
			return nil
		}}}
	loop := env.loop(f, Config{Hooks: steer.Merge(msgs)})
	env.store.addUser(t, "trn_b", "start")
	final, err := loop.Run(context.Background(), env.turn("trn_b"))
	if err != nil || final != "second" {
		t.Fatalf("run: %q %v", final, err)
	}
	if got := strings.Join(trace, ","); got != "steer:1,message:1,before:1,steer:2,message:2,before:2" {
		t.Fatalf("trace = %s", got)
	}
	if seen[1] != "user_message" {
		t.Fatalf("iteration 1 boundary saw %s", seen[1])
	}
	if seen[2] != "user_message,tool_call,tool_call,tool_result,tool_result" {
		t.Fatalf("iteration 2 boundary saw %s (tool results must be stored first)", seen[2])
	}
	reqs := f.Requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	m := reqs[1].Messages
	n := len(m)
	if n < 4 || m[n-3].Role != providers.RoleTool || m[n-2].Text() != "steer input" || m[n-1].Text() != "message input" {
		t.Fatalf("injected messages misplaced: %+v", m)
	}
	// The persisted conversation rebuilds to the same request.
	if got := HistoryToMessages(env.store.snapshot()[:7]); len(got) != len(m) {
		t.Fatalf("rebuilt %d messages, live %d", len(got), len(m))
	}
}

// ReloadHistory rebuilds the running messages from storage through the
// history views, so a compaction stored by a BeforeModelCall hook takes
// effect on the same call.
func TestReloadHistoryAppliesViews(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.ToolCallStep{CallID: "c1", Tool: "list_directory", Args: json.RawMessage(`{"path":"."}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	hide := false
	hooks := &Hooks{
		HistoryViews: []HistoryView{func(_ context.Context, _ string, items []conversation.Item) ([]conversation.Item, error) {
			if !hide {
				return items, nil
			}
			var out []conversation.Item
			for _, it := range items {
				if it.Type == conversation.UserMessage {
					out = append(out, it)
				}
			}
			return out, nil
		}},
		BeforeModelCall: []func(context.Context, *CallState) error{func(_ context.Context, cs *CallState) error {
			if cs.Iteration == 2 {
				hide, cs.ReloadHistory = true, true
			}
			return nil
		}},
	}
	loop := env.loop(f, Config{Hooks: hooks})
	env.store.addUser(t, "trn_r", "go")
	if _, err := loop.Run(context.Background(), env.turn("trn_r")); err != nil {
		t.Fatal(err)
	}
	reqs := f.Requests()
	if len(reqs) != 2 || len(reqs[0].Messages) != 1 || len(reqs[1].Messages) != 1 || reqs[1].Messages[0].Text() != "go" {
		t.Fatalf("reload not applied: %+v", reqs)
	}
}

// tool.started is announced before the call runs; tool_result items store
// the model-visible output as a string with call_id and exit_code.
func TestToolStartedAndToolResultShape(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.ToolCallStep{CallID: "sh1", Tool: "execute_shell", Args: json.RawMessage(`{"command":"echo hi; exit 3"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	loop := env.loop(f, DefaultConfig())
	env.store.addUser(t, "trn_s", "run")
	if _, err := loop.Run(context.Background(), env.turn("trn_s")); err != nil {
		t.Fatal(err)
	}
	started := env.store.ephemeralOf(event.ToolStarted)
	if len(started) != 1 || started[0].payload["call_id"] != "sh1" || started[0].payload["name"] != "execute_shell" {
		t.Fatalf("tool.started = %+v", started)
	}
	var res struct {
		CallID   string          `json:"call_id"`
		Output   json.RawMessage `json:"output"`
		IsError  bool            `json:"is_error"`
		ExitCode *int            `json:"exit_code"`
	}
	for _, it := range env.store.snapshot() {
		if it.Type == conversation.ToolResult {
			if err := json.Unmarshal(it.Content, &res); err != nil {
				t.Fatal(err)
			}
		}
	}
	var text string
	if err := json.Unmarshal(res.Output, &text); err != nil || !strings.Contains(text, "hi") {
		t.Fatalf("output is not a string: %s (%v)", res.Output, err)
	}
	if res.CallID != "sh1" || !res.IsError || res.ExitCode == nil || *res.ExitCode != 3 {
		t.Fatalf("tool_result = %+v", res)
	}
}

type memArtifacts struct{ n int }

func (m *memArtifacts) PutRef(_ context.Context, _ string, data []byte, _ string) (json.RawMessage, error) {
	m.n++
	return json.RawMessage(fmt.Sprintf(`{"id":"art_%d","size":%d}`, m.n, len(data))), nil
}

// Oversized output is cut on a rune boundary and the tool_result carries
// the artifact reference for artifact.get.
func TestOversizedOutputCarriesArtifact(t *testing.T) {
	env := newP0Env(t)
	big := strings.Repeat("é", 50)
	if err := env.ws.WriteFile("big.txt", []byte(big)); err != nil {
		t.Fatal(err)
	}
	f := fake.New("fake-1",
		fake.ToolCallStep{CallID: "r1", Tool: "read_file", Args: json.RawMessage(`{"path":"big.txt"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	cfg := DefaultConfig()
	cfg.MaxOutput = 33
	loop := New(f, "fake", env.reg, env.exec, env.store, &memArtifacts{}, cfg, nil)
	env.store.addUser(t, "trn_o", "read")
	if _, err := loop.Run(context.Background(), env.turn("trn_o")); err != nil {
		t.Fatal(err)
	}
	var res struct {
		Output    string          `json:"output"`
		Truncated bool            `json:"truncated"`
		Artifact  json.RawMessage `json:"artifact"`
	}
	for _, it := range env.store.snapshot() {
		if it.Type == conversation.ToolResult {
			_ = json.Unmarshal(it.Content, &res)
		}
	}
	if !res.Truncated || !strings.Contains(string(res.Artifact), "art_1") {
		t.Fatalf("tool_result = %+v", res)
	}
	// read_file numbers its lines ("1\t", TOOL-20).
	head := strings.TrimPrefix(strings.SplitN(res.Output, "\n[full output", 2)[0], "1\t")
	if !strings.HasPrefix(head, "é") || strings.ContainsRune(head, '�') {
		t.Fatalf("cut inside a rune: %q", head)
	}
}

// Labelled sections are attributed in the preview's system parts.
func TestPreviewAttributesSections(t *testing.T) {
	env := newP0Env(t)
	hooks := &Hooks{
		ContextBuilders: []ContextBuilder{func(context.Context, TurnInfo) (string, error) { return "plain", nil }},
		Sections: []Section{
			{Kind: "instructions", Build: func(context.Context, TurnInfo) (string, error) { return "AGENTS rules", nil }},
			{Kind: "memory", Build: func(context.Context, TurnInfo) (string, error) { return "remembered", nil }},
		},
	}
	loop := env.loop(fake.New("fake-1"), Config{Hooks: hooks})
	env.store.addUser(t, "trn_p", "hello")
	p, err := loop.Preview(context.Background(), env.turn(""))
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[string]string{}
	var joined strings.Builder
	for _, part := range p.SystemParts {
		kinds[part.Kind] += part.Text
		joined.WriteString(part.Text)
	}
	if joined.String() != p.System {
		t.Fatalf("parts do not add up to the system prompt")
	}
	if !strings.Contains(kinds["system"], "plain") || !strings.Contains(kinds["instructions"], "AGENTS rules") || !strings.Contains(kinds["memory"], "remembered") {
		t.Fatalf("attribution = %+v", kinds)
	}
	if len(p.Messages) != 1 || len(p.Tools) == 0 {
		t.Fatalf("preview = %d messages, %d tools", len(p.Messages), len(p.Tools))
	}
}

// announcingProvider wraps a provider and reports the first tool call of
// every response with EventToolUseStart before the response completes, as
// the streaming adapters do.
type announcingProvider struct{ providers.Provider }

func (p announcingProvider) CreateResponse(ctx context.Context, req providers.Request) (providers.Stream, error) {
	s, err := p.Provider.CreateResponse(ctx, req)
	if err != nil {
		return nil, err
	}
	return &announcingStream{Stream: s}, nil
}

type announcingStream struct {
	providers.Stream
	held *providers.StreamEvent
}

func (s *announcingStream) Next(ctx context.Context) (providers.StreamEvent, error) {
	if s.held != nil {
		ev := *s.held
		s.held = nil
		return ev, nil
	}
	ev, err := s.Stream.Next(ctx)
	if err == nil && ev.Kind == providers.EventMessageComplete && ev.Message != nil {
		if uses := ev.Message.ToolUses(); len(uses) > 0 {
			s.held = &ev
			return providers.StreamEvent{Kind: providers.EventToolUseStart, CallID: uses[0].CallID, ToolName: uses[0].Name}, nil
		}
	}
	return ev, err
}

func TestToolStartedAtStreamTime(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.MultiToolCallStep{Calls: []fake.ToolCall{
			{ID: "a", Name: "read_file", Args: json.RawMessage(`{"path":"x"}`)},
			{ID: "b", Name: "read_file", Args: json.RawMessage(`{"path":"y"}`)},
		}},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	loop := env.loop(announcingProvider{f}, DefaultConfig())
	env.store.addUser(t, "trn_a", "go")
	if _, err := loop.Run(context.Background(), env.turn("trn_a")); err != nil {
		t.Fatal(err)
	}
	started := env.store.ephemeralOf(event.ToolStarted)
	if len(started) != 2 {
		t.Fatalf("tool.started = %+v", started)
	}
	if p := started[0].payload; p["call_id"] != "a" || p["streamed"] != true || p["name"] != "read_file" {
		t.Fatalf("first = %v", p)
	}
	if p := started[1].payload; p["call_id"] != "b" || p["streamed"] != false || p["index"] != 1 {
		t.Fatalf("second = %v", p)
	}
}
