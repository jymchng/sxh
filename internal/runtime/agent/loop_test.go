package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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

// memStore is an in-memory Store for loop tests.
type memStore struct {
	mu          sync.Mutex
	items       map[string][]conversation.Item
	checkpoints []ckpt
	durable     []evt
	ephemeral   []string
}

type ckpt struct{ sessionID, turnID, stage string }
type evt struct{ sessionID, typ string }

func (m *memStore) History(_ context.Context, sessionID string) ([]conversation.Item, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]conversation.Item{}, m.items[sessionID]...), nil
}

func (m *memStore) CommitMessage(_ context.Context, sessionID, turnID string, it *conversation.Item) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	it.SessionID = sessionID
	it.TurnID = turnID
	m.items[sessionID] = append(m.items[sessionID], *it)
	return nil
}

func (m *memStore) Checkpoint(_ context.Context, sessionID, turnID, stage string, _ any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.checkpoints = append(m.checkpoints, ckpt{sessionID, turnID, stage})
	return nil
}

func (m *memStore) Durable(_ context.Context, sessionID, typ string, _ map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.durable = append(m.durable, evt{sessionID, typ})
	return nil
}

func (m *memStore) Ephemeral(_ context.Context, _, typ string, _ map[string]any) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.ephemeral = append(m.ephemeral, typ)
}

func newLoopEnv(t *testing.T, steps ...fake.Step) (*Loop, *memStore, *fake.Fake, *workspace.Workspace) {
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
	loop := New(f, "fake", reg, exec, st, nil, DefaultConfig(), observability.NewNopLogger())
	return loop, st, f, ws
}

func TestLoopPlainCompletion(t *testing.T) {
	loop, st, _, _ := newLoopEnv(t, fake.TextStep{Chunks: []string{"all ", "done"}})
	tr := TurnRequest{SessionID: "ses_a", TurnID: "trn_a", WorkspacePath: "/tmp/ws"}
	final, err := loop.Run(context.Background(), tr)
	if err != nil || final != "all done" {
		t.Fatalf("run: %q %v", final, err)
	}
	// assistant message persisted + lifecycle events + deltas ephemeral
	if len(st.items["ses_a"]) != 1 {
		t.Fatalf("items = %d", len(st.items["ses_a"]))
	}
	if st.durable[0].typ != event.AgentStarted || st.durable[len(st.durable)-1].typ != event.AgentCompleted {
		t.Fatalf("lifecycle events: %+v", st.durable)
	}
	foundDelta := false
	for _, e := range st.ephemeral {
		if e == event.MessageDelta {
			foundDelta = true
		}
	}
	if !foundDelta {
		t.Fatal("no message.delta emitted")
	}
	_ = fmt.Sprint()
}

func TestLoopToolCallRoundTrip(t *testing.T) {
	loop, st, f, ws := newLoopEnv(t,
		fake.ToolCallStep{CallID: "c1", Tool: "write_file", Args: json.RawMessage(`{"path":"out.txt","content":"hi"}`), FinalText: "writing"},
		fake.ToolCallStep{CallID: "c2", Tool: "read_file", Args: json.RawMessage(`{"path":"out.txt"}`), FinalText: "reading"},
		fake.TextStep{Chunks: []string{"the file says hi"}},
	)
	tr := TurnRequest{SessionID: "ses_b", TurnID: "trn_b", WorkspacePath: ws.Root()}
	final, err := loop.Run(context.Background(), tr)
	if err != nil {
		t.Fatal(err)
	}
	if final != "the file says hi" {
		t.Fatalf("final = %q", final)
	}
	// items: assistant(tool), tool_call, tool_result, assistant(tool), tool_call, tool_result, assistant(text)
	types := map[conversation.ItemType]int{}
	for _, it := range st.items["ses_b"] {
		types[it.Type]++
	}
	if types[conversation.ToolCall] != 2 || types[conversation.ToolResult] != 2 || types[conversation.AssistantMessage] != 3 {
		t.Fatalf("item mix wrong: %+v", types)
	}
	// The second provider call must have seen the tool result content.
	reqs := f.Requests()
	if len(reqs) != 3 {
		t.Fatalf("provider calls = %d", len(reqs))
	}
	foundResult := false
	for _, m := range reqs[2].Messages {
		for _, b := range m.Blocks {
			if tr2, ok := b.(providers.ToolResultBlock); ok && strings.Contains(tr2.Content, "wrote") {
				foundResult = true
			}
		}
	}
	if !foundResult {
		t.Fatal("tool result not fed back to provider")
	}
	// The written file exists in the workspace.
	data, err := ws.ReadFile("out.txt", 0)
	if err != nil || string(data) != "hi" {
		t.Fatalf("tool write missing: %v %s", err, data)
	}
}

func TestLoopPermissionDenialFeedsModel(t *testing.T) {
	ws, err := workspace.New(filepath.Join(t.TempDir(), "ws"))
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	if err := builtin.RegisterAll(reg, ws, builtin.DefaultShellConfig()); err != nil {
		t.Fatal(err)
	}
	gate := &denyGate{}
	exec := tools.NewExecutor(reg, gate, 5*time.Second, observability.NewNopLogger(), nil)
	f := fake.New("fake-1",
		fake.ToolCallStep{CallID: "c1", Tool: "execute_shell", Args: json.RawMessage(`{"command":"ls"}`)},
		fake.TextStep{Chunks: []string{"cannot run that"}},
	)
	st := &memStore{items: map[string][]conversation.Item{}}
	loop := New(f, "fake", reg, exec, st, nil, DefaultConfig(), observability.NewNopLogger())
	final, err := loop.Run(context.Background(), TurnRequest{SessionID: "ses_c", TurnID: "trn_c", WorkspacePath: ws.Root()})
	if err != nil || final != "cannot run that" {
		t.Fatalf("run: %q %v", final, err)
	}
	// The tool result carried the denial to the model.
	result, _ := conversation.NewToolResult("s", "t", "c1", json.RawMessage(`{"output":"denied by permission policy"}`), true)
	_ = result
	items := st.items["ses_c"]
	if len(items) < 3 {
		t.Fatalf("items = %d", len(items))
	}
	last := items[len(items)-2]
	var outer struct {
		Output  json.RawMessage `json:"output"`
		IsError bool            `json:"is_error"`
	}
	if err := last.Decode(&outer); err != nil || !outer.IsError {
		t.Fatalf("result item wrong: %v (is_error=%v)", err, outer.IsError)
	}
	// output is stored as the model-visible text (a JSON string).
	var text string
	if err := json.Unmarshal(outer.Output, &text); err != nil ||
		!strings.Contains(text, "denied by permission policy") {
		t.Fatalf("denial not surfaced to model: %v %s", err, outer.Output)
	}
}

type denyGate struct{}

func (denyGate) Check(context.Context, tools.CheckRequest) (bool, string, error) {
	return false, "matched rule execute_shell", nil
}

func TestLoopCancellation(t *testing.T) {
	loop, _, _, _ := newLoopEnv(t, fake.TextStep{Chunks: []string{"x"}})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := loop.Run(ctx, TurnRequest{SessionID: "ses_d", TurnID: "trn_d", WorkspacePath: "/tmp"})
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
}

func TestLoopRetryOnRetryableProviderError(t *testing.T) {
	boom := &providers.Error{Provider: "fake", Kind: providers.ErrRateLimit, Retryable: true, Msg: "429"}
	loop, st, _, _ := newLoopEnv(t,
		fake.ErrorStep{Err: boom},
		fake.TextStep{Chunks: []string{"recovered"}},
	)
	loop.cfg.RetryBackoff = 10 * time.Millisecond
	final, err := loop.Run(context.Background(), TurnRequest{SessionID: "ses_e", TurnID: "trn_e", WorkspacePath: "/tmp"})
	if err != nil || final != "recovered" {
		t.Fatalf("retry run: %q %v", final, err)
	}
	if len(st.items["ses_e"]) != 1 {
		t.Fatal("expected one assistant item after retry")
	}
}

func TestLoopNonRetryableFails(t *testing.T) {
	boom := &providers.Error{Provider: "fake", Kind: providers.ErrAuth, Retryable: false, Msg: "401"}
	loop, _, _, _ := newLoopEnv(t, fake.ErrorStep{Err: boom})
	_, err := loop.Run(context.Background(), TurnRequest{SessionID: "ses_f", TurnID: "trn_f", WorkspacePath: "/tmp"})
	if err == nil || !strings.Contains(err.Error(), "auth") {
		t.Fatalf("non-retryable must fail: %v", err)
	}
}

func TestLoopMaxIterations(t *testing.T) {
	steps := make([]fake.Step, 0, 30)
	for i := 0; i < 30; i++ {
		steps = append(steps, fake.ToolCallStep{CallID: fmt.Sprintf("c%d", i), Tool: "list_directory", Args: json.RawMessage(`{}`)})
	}
	loop, _, _, ws := newLoopEnv(t, steps...)
	loop.cfg.MaxIterations = 3
	_, err := loop.Run(context.Background(), TurnRequest{SessionID: "ses_g", TurnID: "trn_g", WorkspacePath: ws.Root()})
	if err == nil || !strings.Contains(err.Error(), "iteration limit") {
		t.Fatalf("iteration limit: %v", err)
	}
}

// The default has no iteration limit (owner, 2026-12-03; Claude Code's
// interactive mode has none): 40 tool rounds then a final answer complete.
func TestLoopNoIterationLimitByDefault(t *testing.T) {
	steps := make([]fake.Step, 0, 41)
	for i := 0; i < 40; i++ {
		steps = append(steps, fake.ToolCallStep{CallID: fmt.Sprintf("c%d", i), Tool: "list_directory", Args: json.RawMessage(`{}`)})
	}
	steps = append(steps, fake.TextStep{Chunks: []string{"done"}})
	loop, _, _, ws := newLoopEnv(t, steps...)
	if loop.cfg.MaxIterations != 0 {
		t.Fatalf("default MaxIterations = %d, want 0 (no limit)", loop.cfg.MaxIterations)
	}
	if _, err := loop.Run(context.Background(), TurnRequest{SessionID: "ses_n", TurnID: "trn_n", WorkspacePath: ws.Root()}); err != nil {
		t.Fatalf("a long turn must not hit a limit: %v", err)
	}
}

func TestHistoryToMessages(t *testing.T) {
	sid, tid := "ses_h", "trn_h"
	user, _ := conversation.NewUserMessage(sid, tid, "hello")
	call, _ := conversation.NewToolCall(sid, tid, "c1", "read_file", json.RawMessage(`{"path":"a"}`))
	result, _ := conversation.NewToolResult(sid, tid, "c1", json.RawMessage(`"data"`), false)
	asst, _ := conversation.NewAssistantMessage(sid, tid, "done")
	sys, _ := conversation.NewSystem(sid, tid, "sys")
	msgs := HistoryToMessages([]conversation.Item{*user, *call, *result, *asst, *sys})
	if len(msgs) != 4 {
		t.Fatalf("messages = %d", len(msgs))
	}
	if msgs[0].Role != providers.RoleUser || msgs[1].Role != providers.RoleAssistant ||
		msgs[2].Role != providers.RoleTool || msgs[3].Role != providers.RoleAssistant {
		t.Fatalf("roles wrong: %+v", msgs)
	}
	_ = event.AgentStarted
}

// A tool call left without a result (a turn cancelled at an approval, a
// crash mid-tool) gets an error result once the conversation moves on, so
// the next turn's provider request stays valid. A trailing call is left
// alone: its turn may still be running.
func TestHistoryHealsToolCallsWithoutResults(t *testing.T) {
	sid, tid := "ses_h", "trn_h"
	user, _ := conversation.NewUserMessage(sid, tid, "fix it")
	asst, _ := conversation.NewAssistantMessage(sid, tid, "running two")
	c1, _ := conversation.NewToolCall(sid, tid, "c1", "read_file", json.RawMessage(`{}`))
	c2, _ := conversation.NewToolCall(sid, tid, "c2", "execute_shell", json.RawMessage(`{}`))
	r1, _ := conversation.NewToolResult(sid, tid, "c1", json.RawMessage(`"data"`), false)
	next, _ := conversation.NewUserMessage(sid, "trn_2", "use python3 instead")
	c3, _ := conversation.NewToolCall(sid, "trn_2", "c3", "execute_shell", json.RawMessage(`{}`))
	late, _ := conversation.NewToolResult(sid, tid, "c2", json.RawMessage(`"late"`), false)

	results := func(m providers.Message) map[string]providers.ToolResultBlock {
		got := map[string]providers.ToolResultBlock{}
		for _, b := range m.Blocks {
			if r, ok := b.(providers.ToolResultBlock); ok {
				got[r.CallID] = r
			}
		}
		return got
	}

	// c2 never got a result: it is closed before the next user message,
	// in the same tool message as c1's result.
	msgs := HistoryToMessages([]conversation.Item{*user, *asst, *c1, *c2, *r1, *next})
	if len(msgs) != 4 || msgs[2].Role != providers.RoleTool || msgs[3].Role != providers.RoleUser {
		t.Fatalf("roles: %+v", msgs)
	}
	got := results(msgs[2])
	if got["c1"].IsError || got["c1"].Content != "data" || !got["c2"].IsError || got["c2"].Content != MissingResultText {
		t.Fatalf("results: %+v", got)
	}

	// No result at all: a tool message is added; a late result for a
	// closed call is dropped (no result without its call).
	msgs = HistoryToMessages([]conversation.Item{*user, *asst, *c2, *next, *late})
	if len(msgs) != 4 || msgs[2].Role != providers.RoleTool || !results(msgs[2])["c2"].IsError {
		t.Fatalf("no result: %+v", msgs)
	}

	// A trailing call without a result is left for its running turn.
	msgs = HistoryToMessages([]conversation.Item{*next, *c3})
	if len(msgs) != 2 || msgs[1].Role != providers.RoleAssistant {
		t.Fatalf("trailing: %+v", msgs)
	}
}
