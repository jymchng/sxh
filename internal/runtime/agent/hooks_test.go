package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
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

// richStore is a single-session Store recording event payloads.
// honorCtx makes CommitMessage refuse a cancelled context, as the SQLite
// store does.
type richStore struct {
	honorCtx  bool
	mu        sync.Mutex
	items     []conversation.Item
	durable   []recEvent
	ephemeral []recEvent
}

type recEvent struct {
	typ     string
	payload map[string]any
}

func (s *richStore) History(context.Context, string) ([]conversation.Item, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]conversation.Item{}, s.items...), nil
}

func (s *richStore) CommitMessage(ctx context.Context, sessionID, turnID string, it *conversation.Item) error {
	if s.honorCtx && ctx.Err() != nil {
		return ctx.Err()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	it.SessionID, it.TurnID = sessionID, turnID
	s.items = append(s.items, *it)
	return nil
}

func (s *richStore) Checkpoint(context.Context, string, string, string, any) error { return nil }

func (s *richStore) Durable(_ context.Context, _, typ string, payload map[string]any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.durable = append(s.durable, recEvent{typ, payload})
	return nil
}

func (s *richStore) Ephemeral(_ context.Context, _, typ string, payload map[string]any) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.ephemeral = append(s.ephemeral, recEvent{typ, payload})
}

func (s *richStore) addUser(t *testing.T, turnID, text string) {
	t.Helper()
	it, err := conversation.NewUserMessage("ses_p0", turnID, text)
	if err != nil {
		t.Fatal(err)
	}
	s.mu.Lock()
	s.items = append(s.items, *it)
	s.mu.Unlock()
}

func (s *richStore) durableOf(typ string) []recEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []recEvent
	for _, e := range s.durable {
		if e.typ == typ {
			out = append(out, e)
		}
	}
	return out
}

func (s *richStore) ephemeralOf(typ string) []recEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []recEvent
	for _, e := range s.ephemeral {
		if e.typ == typ {
			out = append(out, e)
		}
	}
	return out
}

func (s *richStore) snapshot() []conversation.Item {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]conversation.Item{}, s.items...)
}

type p0env struct {
	ws    *workspace.Workspace
	reg   *tools.Registry
	exec  *tools.Executor
	store *richStore
}

func newP0Env(t *testing.T) *p0env {
	t.Helper()
	ws, err := workspace.New(filepath.Join(t.TempDir(), "ws"))
	if err != nil {
		t.Fatal(err)
	}
	reg := tools.NewRegistry()
	if err := builtin.RegisterAll(reg, ws, builtin.DefaultShellConfig()); err != nil {
		t.Fatal(err)
	}
	exec := tools.NewExecutor(reg, nil, 5*time.Second, observability.NewNopLogger(), nil)
	return &p0env{ws: ws, reg: reg, exec: exec, store: &richStore{}}
}

func (e *p0env) loop(prov providers.Provider, cfg Config) *Loop {
	return New(prov, prov.Name(), e.reg, e.exec, e.store, nil, cfg, observability.NewNopLogger())
}

func (e *p0env) turn(id string) TurnRequest {
	return TurnRequest{SessionID: "ses_p0", TurnID: id, WorkspacePath: e.ws.Root(), Model: "fake-1"}
}

// One response with several tool calls is one assistant message plus one
// tool message, live and when rebuilt from storage, so the stateless fake
// keeps selecting the right step across iterations and turns.
func TestLoopGroupsParallelToolCallsPerResponse(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1")
	f.SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "two", Match: "two tools", Steps: []fake.ScriptStep{
			{Text: []string{"doing two"}, ToolCalls: []fake.ToolCall{
				{ID: "a", Name: "Write", Args: json.RawMessage(`{"content":"A","path":"a.txt"}`)},
				{ID: "b", Name: "Read", Args: json.RawMessage(`{"file_path":"."}`)},
			}},
			{Text: []string{"done two"}},
		}},
		{Name: "second", Match: "second turn", Steps: []fake.ScriptStep{{Text: []string{"second ok"}}}},
	}})
	loop := env.loop(f, DefaultConfig())

	env.store.addUser(t, "trn_1", "please use two tools")
	final, err := loop.Run(context.Background(), env.turn("trn_1"))
	if err != nil || final != "done two" {
		t.Fatalf("turn 1: %q %v", final, err)
	}
	items := env.store.snapshot()
	var kinds []string
	for _, it := range items {
		kinds = append(kinds, string(it.Type))
	}
	want := "user_message,assistant_message,tool_call,tool_call,tool_result,tool_result,assistant_message"
	if strings.Join(kinds, ",") != want {
		t.Fatalf("item order = %v", kinds)
	}
	reqs := f.RequestsFor("two")
	if len(reqs) != 2 {
		t.Fatalf("requests = %d", len(reqs))
	}
	live := reqs[1].Messages
	if len(live) != 3 || live[1].Role != providers.RoleAssistant || len(live[1].Blocks) != 3 ||
		live[2].Role != providers.RoleTool || len(live[2].Blocks) != 2 {
		t.Fatalf("live grouping wrong: %+v", live)
	}
	if rebuilt := HistoryToMessages(items[:6]); !reflect.DeepEqual(rebuilt, live) {
		t.Fatalf("history rebuild differs from live:\nlive    %+v\nrebuilt %+v", live, rebuilt)
	}
	if data, err := env.ws.ReadFile("a.txt", 0); err != nil || string(data) != "A" {
		t.Fatalf("tool did not run: %v %q", err, data)
	}

	// Second turn: the fake selects statelessly from the rebuilt history.
	env.store.addUser(t, "trn_2", "now the second turn")
	final, err = loop.Run(context.Background(), env.turn("trn_2"))
	if err != nil || final != "second ok" {
		t.Fatalf("turn 2: %q %v", final, err)
	}
	r2 := f.RequestsFor("second")
	if len(r2) != 1 || !reflect.DeepEqual(r2[0].Messages, HistoryToMessages(env.store.snapshot()[:8])) {
		t.Fatalf("turn 2 request history mismatch: %+v", r2)
	}
}

func TestHooksOrderAndMutation(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.MultiToolCallStep{Calls: []fake.ToolCall{
			{ID: "w", Name: "Write", Args: json.RawMessage(`{"path":"h.txt","content":"original"}`)},
			{ID: "x", Name: "Bash", Args: json.RawMessage(`{"command":"touch blocked.txt"}`)},
		}},
		fake.TextStep{Chunks: []string{"finished"}},
	)
	var mu sync.Mutex
	var trace []string
	rec := func(s string) {
		mu.Lock()
		trace = append(trace, s)
		mu.Unlock()
	}
	var end TurnEnd
	var stops []string
	hooks := &Hooks{
		ContextBuilders: []ContextBuilder{func(_ context.Context, info TurnInfo) (string, error) {
			rec(fmt.Sprintf("ctx:%d", info.Iteration))
			return "CTX-SECTION", nil
		}},
		BeforeModelCall: []func(context.Context, *CallState) error{func(_ context.Context, cs *CallState) error {
			rec(fmt.Sprintf("before:%d", cs.Iteration))
			cs.Request.Model = "mutated-model"
			return nil
		}},
		AfterModelCall: []func(context.Context, *CallState, *ModelResult){func(_ context.Context, cs *CallState, res *ModelResult) {
			rec(fmt.Sprintf("after:%d", cs.Iteration))
			stops = append(stops, res.StopReason)
			if res.ItemID == "" || res.Attempts != 1 {
				t.Errorf("model result incomplete: %+v", res)
			}
		}},
		BeforeToolCall: []func(context.Context, *ToolCallInfo) (*tools.Result, error){func(_ context.Context, c *ToolCallInfo) (*tools.Result, error) {
			rec("btool:" + c.CallID)
			switch c.Name {
			case "Write":
				c.Input = json.RawMessage(`{"path":"h.txt","content":"rewritten"}`)
			case "Bash":
				return &tools.Result{Output: "blocked by hook", IsError: true}, nil
			}
			return nil, nil
		}},
		AfterToolCall: []func(context.Context, *ToolCallInfo, *tools.Result){func(_ context.Context, c *ToolCallInfo, r *tools.Result) {
			rec("atool:" + c.CallID)
			r.Output += " [hooked]"
		}},
		OnTurnEnd: []func(context.Context, TurnEnd){func(ctx context.Context, e TurnEnd) {
			rec("end")
			end = e
		}},
	}
	loop := env.loop(f, Config{Hooks: hooks})
	env.store.addUser(t, "trn_h", "go")
	final, err := loop.Run(context.Background(), env.turn("trn_h"))
	if err != nil || final != "finished" {
		t.Fatalf("run: %q %v", final, err)
	}
	want := "ctx:1,before:1,after:1,btool:w,atool:w,btool:x,atool:x,ctx:2,before:2,after:2,end"
	if got := strings.Join(trace, ","); got != want {
		t.Fatalf("hook order:\n got %s\nwant %s", got, want)
	}
	reqs := f.Requests()
	if reqs[0].Model != "mutated-model" || !strings.Contains(reqs[0].System, "CTX-SECTION") {
		t.Fatalf("request not mutated: model=%q system=%q", reqs[0].Model, reqs[0].System)
	}
	if stops[0] != providers.StopToolUse || stops[1] != providers.StopEndTurn {
		t.Fatalf("stop reasons = %v", stops)
	}
	if data, _ := env.ws.ReadFile("h.txt", 0); string(data) != "rewritten" {
		t.Fatalf("input rewrite not executed: %q", data)
	}
	if _, err := os.Stat(filepath.Join(env.ws.Root(), "blocked.txt")); !os.IsNotExist(err) {
		t.Fatal("blocked tool must not execute")
	}
	// The persisted call keeps the model's arguments; results carry the
	// hook output.
	var sawOriginal, sawBlocked bool
	for _, it := range env.store.snapshot() {
		if it.Type == conversation.ToolCall && strings.Contains(string(it.Content), `"original"`) {
			sawOriginal = true
		}
		if it.Type == conversation.ToolResult && strings.Contains(string(it.Content), "blocked by hook [hooked]") {
			sawBlocked = true
		}
	}
	if !sawOriginal || !sawBlocked {
		t.Fatalf("persisted items wrong (original=%v blocked=%v)", sawOriginal, sawBlocked)
	}
	if end.Err != nil || end.FinalText != "finished" || end.Iterations != 2 || end.TurnID != "trn_h" {
		t.Fatalf("turn end = %+v", end)
	}
}

func TestBeforeModelCallErrorAbortsTurn(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1", fake.TextStep{Chunks: []string{"never"}})
	var end TurnEnd
	boom := errors.New("policy says no")
	loop := env.loop(f, Config{Hooks: &Hooks{
		BeforeModelCall: []func(context.Context, *CallState) error{func(context.Context, *CallState) error { return boom }},
		OnTurnEnd:       []func(context.Context, TurnEnd){func(_ context.Context, e TurnEnd) { end = e }},
	}})
	_, err := loop.Run(context.Background(), env.turn("trn_x"))
	if !errors.Is(err, boom) || !errors.Is(end.Err, boom) {
		t.Fatalf("err=%v end=%v", err, end.Err)
	}
	if len(f.Requests()) != 0 {
		t.Fatal("provider must not be called")
	}
	if len(env.store.durableOf(event.AgentFailed)) != 1 {
		t.Fatal("agent.failed expected")
	}
}

func TestResolverAppliesFromNextModelCall(t *testing.T) {
	env := newP0Env(t)
	f1 := fake.NewNamed("fake1", "m1",
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"file_path":"."}`),
			Usage: providers.Usage{InputTokens: 1, OutputTokens: 1}},
	)
	f2 := fake.NewNamed("fake2", "m2", fake.TextStep{Chunks: []string{"from f2"}})
	var mu sync.Mutex
	cur := ModelSettings{Model: "m1", System: "SYS-ONE", Effort: "low"}
	calls := 0
	resolve := func(context.Context) (ModelSettings, error) {
		mu.Lock()
		defer mu.Unlock()
		calls++
		return cur, nil
	}
	hooks := &Hooks{AfterToolCall: []func(context.Context, *ToolCallInfo, *tools.Result){
		func(context.Context, *ToolCallInfo, *tools.Result) {
			// session.configure lands while the turn runs.
			mu.Lock()
			cur = ModelSettings{Provider: f2, ProviderName: "fake2", Model: "m2", System: "SYS-TWO", Effort: "high"}
			mu.Unlock()
		},
	}}
	loop := env.loop(f1, Config{Hooks: hooks, Resolve: resolve})
	final, err := loop.Run(context.Background(), env.turn("trn_r"))
	if err != nil || final != "from f2" {
		t.Fatalf("run: %q %v", final, err)
	}
	r1, r2 := f1.Requests(), f2.Requests()
	if len(r1) != 1 || len(r2) != 1 {
		t.Fatalf("requests f1=%d f2=%d", len(r1), len(r2))
	}
	if r1[0].Model != "m1" || r1[0].Effort != "low" || !strings.Contains(r1[0].System, "SYS-ONE") {
		t.Fatalf("first call settings wrong: %+v", r1[0])
	}
	if r2[0].Model != "m2" || r2[0].Effort != "high" || !strings.Contains(r2[0].System, "SYS-TWO") || strings.Contains(r2[0].System, "SYS-ONE") {
		t.Fatalf("second call settings wrong: model=%s effort=%s system=%q", r2[0].Model, r2[0].Effort, r2[0].System)
	}
	if calls != 2 {
		t.Fatalf("resolver calls = %d, want one per model call", calls)
	}
	started := env.store.durableOf(event.AgentStarted)
	if len(started) != 1 || started[0].payload["provider"] != "fake1" || started[0].payload["model"] != "m1" {
		t.Fatalf("agent.started = %+v", started)
	}
	u := env.store.durableOf(event.UsageRecorded)
	if len(u) != 1 || u[0].payload["provider"] != "fake1" || u[0].payload["model"] != "m1" {
		t.Fatalf("usage = %+v", u)
	}
}

func TestEffortWithoutResolver(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1", fake.TextStep{Chunks: []string{"ok"}})
	tr := env.turn("trn_e")
	tr.Effort = "max"
	if _, err := env.loop(f, DefaultConfig()).Run(context.Background(), tr); err != nil {
		t.Fatal(err)
	}
	if got := f.Requests()[0].Effort; got != "max" {
		t.Fatalf("effort = %q", got)
	}
}

func TestUsageRecordedOnlyWithUsage(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{"file_path":"."}`),
			Usage: providers.Usage{InputTokens: 10, OutputTokens: 5, CacheReadTokens: 3, CacheWriteTokens: 2}},
		fake.TextStep{Chunks: []string{"no usage here"}},
	)
	if _, err := env.loop(f, DefaultConfig()).Run(context.Background(), env.turn("trn_u")); err != nil {
		t.Fatal(err)
	}
	u := env.store.durableOf(event.UsageRecorded)
	if len(u) != 1 {
		t.Fatalf("usage.recorded count = %d", len(u))
	}
	p := u[0].payload
	if p["turn_id"] != "trn_u" || p["iteration"] != 1 || p["provider"] != "fake" || p["model"] != "fake-1" ||
		p["input_tokens"] != int64(10) || p["output_tokens"] != int64(5) ||
		p["cache_read_tokens"] != int64(3) || p["cache_write_tokens"] != int64(2) ||
		p["stop_reason"] != providers.StopToolUse {
		t.Fatalf("payload = %+v", p)
	}
	if _, ok := p["duration_ms"].(int64); !ok {
		t.Fatalf("duration_ms missing: %+v", p)
	}
}

func TestDeltaAndThinkingCorrelateWithItem(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1", fake.ScriptStep{Reasoning: []string{"hmm ", "ok"}, Text: []string{"hel", "lo"}})
	if _, err := env.loop(f, DefaultConfig()).Run(context.Background(), env.turn("trn_d")); err != nil {
		t.Fatal(err)
	}
	items := env.store.snapshot()
	if len(items) != 1 || items[0].Type != conversation.AssistantMessage {
		t.Fatalf("items = %+v", items)
	}
	id := items[0].ID
	deltas := env.store.ephemeralOf(event.MessageDelta)
	thinking := env.store.ephemeralOf(event.AgentThinking)
	if len(deltas) != 2 || len(thinking) != 2 {
		t.Fatalf("deltas=%d thinking=%d", len(deltas), len(thinking))
	}
	for i, d := range deltas {
		if d.payload["item_id"] != id || d.payload["index"] != i || d.payload["iteration"] != 1 || d.payload["turn_id"] != "trn_d" {
			t.Fatalf("delta %d = %+v (item %s)", i, d.payload, id)
		}
	}
	if deltas[0].payload["delta"] != "hel" || deltas[1].payload["delta"] != "lo" {
		t.Fatalf("delta text wrong: %+v", deltas)
	}
	for i, th := range thinking {
		if th.payload["item_id"] != id || th.payload["index"] != i {
			t.Fatalf("thinking %d = %+v", i, th.payload)
		}
	}
}

func TestToolFilterBlocksCalls(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.ToolCallStep{CallID: "s1", Tool: "Bash", Args: json.RawMessage(`{"command":"touch nope.txt"}`)},
		fake.TextStep{Chunks: []string{"ok"}},
	)
	noShell := func(_ context.Context, _ TurnInfo, defs []tools.Definition) []tools.Definition {
		out := defs[:0:0]
		for _, d := range defs {
			if !d.HasEffect(tools.EffectShell) {
				out = append(out, d)
			}
		}
		return out
	}
	loop := env.loop(f, Config{Hooks: &Hooks{ToolFilters: []ToolFilter{noShell}}})
	if _, err := loop.Run(context.Background(), env.turn("trn_f")); err != nil {
		t.Fatal(err)
	}
	req := f.Requests()[0]
	for _, d := range req.Tools {
		if d.Name == "Bash" {
			t.Fatal("filtered tool offered to the model")
		}
	}
	if strings.Contains(req.System, "Bash") {
		t.Fatalf("system tool list not filtered: %q", req.System)
	}
	if _, err := os.Stat(filepath.Join(env.ws.Root(), "nope.txt")); !os.IsNotExist(err) {
		t.Fatal("filtered tool executed")
	}
	var res string
	for _, it := range env.store.snapshot() {
		if it.Type == conversation.ToolResult {
			res = string(it.Content)
		}
	}
	if !strings.Contains(res, `No such tool available: Bash\u003c/tool_use_error`) || !strings.Contains(res, `"is_error":true`) {
		t.Fatalf("result = %s", res)
	}
}

func TestItemMapperFeedsHistory(t *testing.T) {
	env := newP0Env(t)
	env.store.addUser(t, "trn_m", "start")
	steer, _ := conversation.New("ses_p0", "trn_m", conversation.Steer, json.RawMessage(`{"text":"steer me"}`))
	env.store.items = append(env.store.items, *steer)
	f := fake.New("fake-1", fake.TextStep{Chunks: []string{"ok"}})
	mapper := func(it conversation.Item) ([]providers.Message, bool) {
		var c struct {
			Text string `json:"text"`
		}
		if it.Decode(&c) != nil {
			return nil, false
		}
		return []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "[steer] " + c.Text}}}}, true
	}
	loop := env.loop(f, Config{Hooks: &Hooks{ItemMappers: map[conversation.ItemType]ItemMapper{conversation.Steer: mapper}}})
	if _, err := loop.Run(context.Background(), env.turn("trn_m")); err != nil {
		t.Fatal(err)
	}
	msgs := f.Requests()[0].Messages
	if len(msgs) != 2 || msgs[1].Text() != "[steer] steer me" {
		t.Fatalf("mapped history = %+v", msgs)
	}
	// Without a mapper the extension item is skipped.
	if got := HistoryToMessages(env.store.snapshot()[:2]); len(got) != 1 {
		t.Fatalf("unmapped steer must be skipped: %+v", got)
	}
}

// Cancelling mid-response still leaves a result for every persisted call,
// including the call that was running when the turn was cancelled (an
// approval answered "No, and tell sxh what to do differently" denies the
// call and cancels the turn): the store refuses a cancelled context.
func TestCancelledTurnKeepsHistoryWellFormed(t *testing.T) {
	env := newP0Env(t)
	env.store.honorCtx = true
	f := fake.New("fake-1", fake.MultiToolCallStep{Calls: []fake.ToolCall{
		{ID: "c1", Name: "Read", Args: json.RawMessage(`{"file_path":"."}`)},
		{ID: "c2", Name: "Read", Args: json.RawMessage(`{"file_path":"."}`)},
	}})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var end TurnEnd
	loop := env.loop(f, Config{Hooks: &Hooks{
		AfterToolCall: []func(context.Context, *ToolCallInfo, *tools.Result){func(context.Context, *ToolCallInfo, *tools.Result) { cancel() }},
		OnTurnEnd:     []func(context.Context, TurnEnd){func(_ context.Context, e TurnEnd) { end = e }},
	}})
	_, err := loop.Run(ctx, env.turn("trn_c"))
	if !errors.Is(err, context.Canceled) || !errors.Is(end.Err, context.Canceled) {
		t.Fatalf("err=%v end=%v", err, end.Err)
	}
	results := map[string]string{}
	for _, it := range env.store.snapshot() {
		if it.Type == conversation.ToolResult {
			var c struct {
				CallID string `json:"call_id"`
			}
			_ = it.Decode(&c)
			results[c.CallID] = string(it.Content)
		}
	}
	// The two Reads run at the same time, so both had started when the
	// turn was cancelled: each has a result, and none says that it did
	// not run (Claude Code's marker for a call the system cut).
	if len(results) != 2 || !strings.Contains(results["c1"], "Tool call stopped while running") || !strings.Contains(results["c2"], "Tool call stopped while running") {
		t.Fatalf("results = %+v", results)
	}
	if len(env.store.durableOf(event.AgentFailed)) != 0 {
		t.Fatal("cancellation is not a failure")
	}
}

func TestHooksMerge(t *testing.T) {
	var order []string
	mk := func(name string) *Hooks {
		return &Hooks{
			ContextBuilders: []ContextBuilder{func(context.Context, TurnInfo) (string, error) {
				order = append(order, name)
				return name, nil
			}},
			ItemMappers: map[conversation.ItemType]ItemMapper{conversation.Steer: func(conversation.Item) ([]providers.Message, bool) {
				return []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: name}}}}, true
			}},
		}
	}
	m := mk("a").Merge(mk("b"))
	secs, err := m.contextSections(context.Background(), TurnInfo{})
	if err != nil || len(secs) != 2 || secs[0].Text+","+secs[1].Text != "a,b" || strings.Join(order, ",") != "a,b" {
		t.Fatalf("merge order: %v %v", secs, order)
	}
	msgs, _ := m.ItemMappers[conversation.Steer](conversation.Item{})
	if msgs[0].Text() != "b" {
		t.Fatal("later mapper must win")
	}
	var nilHooks *Hooks
	if got := nilHooks.Merge(nil); got == nil {
		t.Fatal("nil merge must return empty hooks")
	}
	if s, err := nilHooks.contextSections(context.Background(), TurnInfo{}); err != nil || s != nil {
		t.Fatal("nil hooks must be inert")
	}
}

func TestHistoryGroupingLegacyAndResponseIDs(t *testing.T) {
	sid, tid := "ses_g", "trn_g"
	mk := func(typ conversation.ItemType, content string) conversation.Item {
		it, err := conversation.New(sid, tid, typ, json.RawMessage(content))
		if err != nil {
			t.Fatal(err)
		}
		return *it
	}
	// Legacy rows: interleaved call/result, no response_id.
	legacy := []conversation.Item{
		mk(conversation.UserMessage, `{"text":"hi"}`),
		mk(conversation.AssistantMessage, `{"text":"working"}`),
		mk(conversation.ToolCall, `{"call_id":"c1","name":"Read","arguments":{}}`),
		mk(conversation.ToolResult, `{"call_id":"c1","output":{"output":"one","is_error":false},"is_error":false}`),
		mk(conversation.ToolCall, `{"call_id":"c2","name":"Read","arguments":{}}`),
		mk(conversation.ToolResult, `{"call_id":"c2","output":"two","is_error":false}`),
		mk(conversation.AssistantMessage, `{"text":"done"}`),
	}
	got := HistoryToMessages(legacy)
	roles := make([]string, 0, len(got))
	for _, m := range got {
		roles = append(roles, fmt.Sprintf("%s:%d", m.Role, len(m.Blocks)))
	}
	if strings.Join(roles, ",") != "user:1,assistant:2,tool:1,assistant:1,tool:1,assistant:1" {
		t.Fatalf("legacy grouping = %v", roles)
	}
	if got[2].Blocks[0].(providers.ToolResultBlock).Content != "one" || got[4].Blocks[0].(providers.ToolResultBlock).Content != "two" {
		t.Fatalf("result text not unwrapped: %+v", got)
	}

	// Response ids: a call of a different response starts a new message.
	asst := mk(conversation.AssistantMessage, `{"text":"A"}`)
	other := mk(conversation.ToolCall, `{"call_id":"z","name":"Read","arguments":{},"response_id":"itm_other"}`)
	got = HistoryToMessages([]conversation.Item{asst, other})
	if len(got) != 2 {
		t.Fatalf("different response must not merge: %+v", got)
	}
	same := mk(conversation.ToolCall, `{"call_id":"y","name":"Read","arguments":{},"response_id":"`+asst.ID+`"}`)
	got = HistoryToMessages([]conversation.Item{asst, same})
	if len(got) != 1 || len(got[0].Blocks) != 2 {
		t.Fatalf("same response must merge: %+v", got)
	}
}

// Claude Code 2.1.351 (parity harness parallel.stream-json): calls that
// run at the same time have their results recorded in the order they
// finish; the calls keep the response's order.
// fastRecorded reports whether the "fast" call's result is stored.
func fastRecorded(env *p0env) bool {
	for _, it := range env.store.snapshot() {
		if it.Type == "tool_result" && strings.Contains(string(it.Content), `"call_id":"fast"`) {
			return true
		}
	}
	return false
}

func TestLoopRecordsParallelResultsAsTheyFinish(t *testing.T) {
	env := newP0Env(t)
	if err := env.ws.WriteFile("a.txt", []byte("A\n")); err != nil {
		t.Fatal(err)
	}
	if err := env.ws.WriteFile("b.txt", []byte("B\n")); err != nil {
		t.Fatal(err)
	}
	f := fake.New("fake-1",
		fake.MultiToolCallStep{Calls: []fake.ToolCall{
			{ID: "slow", Name: "Read", Args: json.RawMessage(`{"file_path":"a.txt"}`)},
			{ID: "fast", Name: "Read", Args: json.RawMessage(`{"file_path":"b.txt"}`)},
		}},
		fake.TextStep{Chunks: []string{"finished"}},
	)
	fastDone := make(chan struct{})
	hooks := &Hooks{
		BeforeToolCall: []func(context.Context, *ToolCallInfo) (*tools.Result, error){func(_ context.Context, c *ToolCallInfo) (*tools.Result, error) {
			if c.CallID == "slow" {
				select {
				case <-fastDone:
				case <-time.After(5 * time.Second): // not run at the same time
				}
				// AfterToolCall runs before the result is recorded: wait
				// for the fast result to be in the store.
				for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
					if fastRecorded(env) {
						break
					}
				}
			}
			return nil, nil
		}},
		AfterToolCall: []func(context.Context, *ToolCallInfo, *tools.Result){func(_ context.Context, c *ToolCallInfo, _ *tools.Result) {
			if c.CallID == "fast" {
				close(fastDone)
			}
		}},
	}
	loop := env.loop(f, Config{Hooks: hooks})
	env.store.addUser(t, "trn_p", "go")
	if final, err := loop.Run(context.Background(), env.turn("trn_p")); err != nil || final != "finished" {
		t.Fatalf("run: %q %v", final, err)
	}
	var order []string
	for _, it := range env.store.snapshot() {
		if it.Type == "tool_call" || it.Type == "tool_result" {
			var c struct {
				CallID string `json:"call_id"`
			}
			_ = json.Unmarshal(it.Content, &c)
			order = append(order, string(it.Type)+":"+c.CallID)
		}
	}
	if got := strings.Join(order, ","); got != "tool_call:slow,tool_call:fast,tool_result:fast,tool_result:slow" {
		t.Fatalf("items = %s", got)
	}
	tool := f.Requests()[1].Messages[2]
	if len(tool.Blocks) != 2 || tool.Blocks[0].(providers.ToolResultBlock).CallID != "fast" {
		t.Fatalf("tool message = %+v", tool)
	}
}

// Claude Code 2.1.351 (live, knowledge/03-tools.md): the Bash calls of
// one response whose commands are read-only run at the same time, and
// their results come in the order they finish. A Bash call that writes
// runs alone, in the response's order.
func TestLoopRunsReadOnlyBashCallsSideBySide(t *testing.T) {
	env := newP0Env(t)
	f := fake.New("fake-1",
		fake.MultiToolCallStep{Calls: []fake.ToolCall{
			{ID: "slow", Name: "Bash", Args: json.RawMessage(`{"command":"echo two-a"}`)},
			{ID: "fast", Name: "Bash", Args: json.RawMessage(`{"command":"echo two-b"}`)},
			{ID: "write", Name: "Bash", Args: json.RawMessage(`{"command":"echo w > w.txt"}`)},
			{ID: "last", Name: "Bash", Args: json.RawMessage(`{"command":"echo two-c"}`)},
		}},
		fake.TextStep{Chunks: []string{"finished"}},
	)
	fastDone := make(chan struct{})
	var mu sync.Mutex
	var began []string
	hooks := &Hooks{
		BeforeToolCall: []func(context.Context, *ToolCallInfo) (*tools.Result, error){func(_ context.Context, c *ToolCallInfo) (*tools.Result, error) {
			mu.Lock()
			began = append(began, c.CallID)
			mu.Unlock()
			if c.CallID == "slow" {
				select {
				case <-fastDone:
				case <-time.After(5 * time.Second): // not run at the same time
				}
				for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(time.Millisecond) {
					if fastRecorded(env) {
						break
					}
				}
			}
			return nil, nil
		}},
		AfterToolCall: []func(context.Context, *ToolCallInfo, *tools.Result){func(_ context.Context, c *ToolCallInfo, _ *tools.Result) {
			if c.CallID == "fast" {
				close(fastDone)
			}
		}},
	}
	loop := env.loop(f, Config{Hooks: hooks})
	env.store.addUser(t, "trn_p", "go")
	start := time.Now()
	if final, err := loop.Run(context.Background(), env.turn("trn_p")); err != nil || final != "finished" {
		t.Fatalf("run: %q %v", final, err)
	}
	if d := time.Since(start); d > 4*time.Second {
		t.Fatalf("the read-only calls did not run at the same time (%s)", d)
	}
	var order []string
	for _, it := range env.store.snapshot() {
		if it.Type == "tool_result" {
			var c struct {
				CallID string `json:"call_id"`
			}
			_ = json.Unmarshal(it.Content, &c)
			order = append(order, c.CallID)
		}
	}
	if got := strings.Join(order, ","); got != "fast,slow,write,last" {
		t.Fatalf("results recorded as %s, want fast,slow,write,last", got)
	}
	// The write began only after both read-only calls, the last call
	// after the write.
	mu.Lock()
	defer mu.Unlock()
	if len(began) != 4 || began[2] != "write" || began[3] != "last" {
		t.Fatalf("calls began as %v", began)
	}
	tool := f.Requests()[1].Messages[2]
	if len(tool.Blocks) != 4 || tool.Blocks[0].(providers.ToolResultBlock).CallID != "fast" || tool.Blocks[0].(providers.ToolResultBlock).Content != "two-b" {
		t.Fatalf("tool message = %+v", tool)
	}
}
