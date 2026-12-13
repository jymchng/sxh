package fake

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

	"github.com/sxh-io/sxh/internal/providers"
)

// result is the drained outcome of one stream.
type result struct {
	reasoning string
	text      string
	deltas    int
	msg       *providers.Message
	usage     *providers.Usage
	err       error
}

func drain(ctx context.Context, s providers.Stream) result {
	var r result
	for {
		ev, err := s.Next(ctx)
		if err != nil {
			if !errors.Is(err, providers.ErrStreamClosed) {
				r.err = err
			}
			return r
		}
		switch ev.Kind {
		case providers.EventReasoningDelta:
			r.reasoning += ev.Delta
		case providers.EventDelta:
			r.text += ev.Delta
			r.deltas++
		case providers.EventMessageComplete:
			r.msg, r.usage = ev.Message, ev.Usage
		}
	}
}

func call(t *testing.T, f *Fake, req providers.Request) result {
	t.Helper()
	s, err := f.CreateResponse(context.Background(), req)
	if err != nil {
		return result{err: err}
	}
	defer s.Close()
	return drain(context.Background(), s)
}

func userMsg(text string) providers.Message {
	return providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}}}
}

func asstMsg() providers.Message {
	return providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{
		providers.ToolUseBlock{CallID: "c", Name: "t", Input: json.RawMessage(`{}`)}}}
}

func toolMsg(content string, isErr bool) providers.Message {
	return providers.Message{Role: providers.RoleTool, Blocks: []providers.ContentBlock{
		providers.ToolResultBlock{CallID: "c", Content: content, IsError: isErr}}}
}

// turnReq builds a request for turn input after n completed model calls,
// each followed by a tool result with the given content.
func turnReq(input string, n int, toolContent string) providers.Request {
	msgs := []providers.Message{userMsg("earlier turn"), {Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "old"}}}, userMsg(input)}
	for i := 0; i < n; i++ {
		msgs = append(msgs, asstMsg(), toolMsg(toolContent, false))
	}
	return providers.Request{Model: "m1", Messages: msgs}
}

func mustScript(t *testing.T, js string) *Script {
	t.Helper()
	s, err := ParseScript([]byte(js))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return s
}

func TestScriptRuleMatchingAndFallback(t *testing.T) {
	f := New("m1")
	f.SetScript(mustScript(t, `{
		"rules": [
			{"name": "hello", "match": "^hello", "steps": [{"text": ["Hel", "lo"]}]},
			{"name": "sys", "match_system": "(?i)summari[sz]e", "steps": [{"text": ["summary"]}]},
			{"name": "model", "match_model": "^big$", "steps": [{"text": ["big model"]}]}
		],
		"fallback": {"steps": [{"text": ["(fb) {{input}} {{model}} {{n}}"]}]}
	}`))
	if r := call(t, f, turnReq("hello world", 0, "")); r.err != nil || r.text != "Hello" || r.msg.Text() != "Hello" {
		t.Fatalf("hello rule: %+v", r)
	}
	req := turnReq("anything", 0, "")
	req.System = "Please summarise the history"
	if r := call(t, f, req); r.text != "summary" {
		t.Fatalf("system rule: %+v", r)
	}
	req = turnReq("anything", 0, "")
	req.Model = "big"
	if r := call(t, f, req); r.text != "big model" {
		t.Fatalf("model rule: %+v", r)
	}
	if r := call(t, f, turnReq("other", 0, "")); r.text != "(fb) other m1 1" {
		t.Fatalf("fallback: %+v", r)
	}
	if len(f.RequestsFor("hello")) != 1 || len(f.RequestsFor("fallback")) != 1 || len(f.Requests()) != 4 {
		t.Fatalf("request accounting: hello=%d fallback=%d all=%d", len(f.RequestsFor("hello")), len(f.RequestsFor("fallback")), len(f.Requests()))
	}
	if r := call(t, f, turnReq("hello again", 1, "ok")); r.err == nil || !strings.Contains(r.err.Error(), "rule hello has no step 1") {
		t.Fatalf("positions exhausted must fail: %+v", r)
	}
}

func TestScriptStatelessIndexConcurrent(t *testing.T) {
	f := New("m1")
	f.SetScript(mustScript(t, `{"rules": [{"name": "seq", "steps": [
		{"text": ["s1 {{input}}"]}, {"text": ["s2 {{input}}"]}, {"text": ["s3 {{input}}"]}
	]}]}`))
	var wg sync.WaitGroup
	errs := make(chan error, 50)
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			input := fmt.Sprintf("session-%d", i)
			idx := i % 3
			s, err := f.CreateResponse(context.Background(), turnReq(input, idx, "ok"))
			if err != nil {
				errs <- err
				return
			}
			defer s.Close()
			r := drain(context.Background(), s)
			if want := fmt.Sprintf("s%d %s", idx+1, input); r.text != want {
				errs <- fmt.Errorf("goroutine %d: got %q want %q", i, r.text, want)
			}
		}(i)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}
}

func TestScriptGateHoldReleaseAndCancel(t *testing.T) {
	f := New("m1")
	f.SetScript(mustScript(t, `{"rules": [{"name": "g", "steps": [{"text": ["a", "b", "c"], "hold": "g1", "hold_at": 1}]}]}`))
	s, err := f.CreateResponse(context.Background(), turnReq("x", 0, ""))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	evs := make(chan providers.StreamEvent, 16)
	done := make(chan error, 1)
	go func() {
		for {
			ev, err := s.Next(context.Background())
			if err != nil {
				if errors.Is(err, providers.ErrStreamClosed) {
					err = nil
				}
				done <- err
				return
			}
			evs <- ev
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := f.WaitHeld(ctx, "g1"); err != nil {
		t.Fatalf("wait held: %v", err)
	}
	if len(evs) != 1 {
		t.Fatalf("exactly one chunk must precede the hold, got %d", len(evs))
	}
	if ev := <-evs; ev.Delta != "a" {
		t.Fatalf("first chunk = %q", ev.Delta)
	}
	f.Release("g1")
	if err := <-done; err != nil {
		t.Fatalf("stream after release: %v", err)
	}
	if len(evs) != 3 { // b, c, complete
		t.Fatalf("events after release = %d", len(evs))
	}

	// Releases are sticky: a later stream on g1 passes without parking.
	if r := call(t, f, turnReq("y", 0, "")); r.err != nil || r.text != "abc" {
		t.Fatalf("sticky release: %+v", r)
	}

	// ctx cancellation unblocks a held stream.
	f2 := New("m1")
	f2.SetScript(mustScript(t, `{"rules": [{"steps": [{"text": ["a"], "hold": "g2"}]}]}`))
	s2, _ := f2.CreateResponse(context.Background(), turnReq("x", 0, ""))
	defer s2.Close()
	cctx, ccancel := context.WithCancel(context.Background())
	errc := make(chan error, 1)
	go func() { _, err := s2.Next(cctx); errc <- err }()
	if err := f2.WaitHeld(ctx, "g2"); err != nil {
		t.Fatal(err)
	}
	ccancel()
	if err := <-errc; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel must unblock the hold: %v", err)
	}
	if f2.Cancelled() != 1 {
		t.Fatalf("cancelled = %d", f2.Cancelled())
	}

	// ReleaseAll opens every gate, present and future.
	f3 := New("m1")
	f3.SetScript(mustScript(t, `{"rules": [{"steps": [{"text": ["z"], "hold": "never"}]}]}`))
	f3.ReleaseAll()
	if r := call(t, f3, turnReq("x", 0, "")); r.text != "z" {
		t.Fatalf("release all: %+v", r)
	}
}

func TestScriptFileGates(t *testing.T) {
	dir := t.TempDir()
	t.Setenv(GateDirEnv, dir)
	f := New("m1")
	f.SetScript(mustScript(t, `{"rules": [{"steps": [{"text": ["done"], "hold": "fg"}]}]}`))
	s, _ := f.CreateResponse(context.Background(), turnReq("x", 0, ""))
	defer s.Close()
	res := make(chan result, 1)
	go func() { res <- drain(context.Background(), s) }()
	held := filepath.Join(dir, "fg.held")
	waitCond(t, "held file", func() bool { _, err := os.Stat(held); return err == nil })
	if err := os.WriteFile(filepath.Join(dir, "fg"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r := <-res
	if r.err != nil || r.text != "done" {
		t.Fatalf("file gate release: %+v", r)
	}
	if _, err := os.Stat(held); !os.IsNotExist(err) {
		t.Fatalf("held file must be removed: %v", err)
	}
}

func waitCond(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if fn() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for %s", what)
}

func TestScriptDelaysHonourCtx(t *testing.T) {
	f := New("m1")
	f.SetScript(mustScript(t, `{"rules": [{"steps": [{"text": ["a", "b"], "chunk_delay_ms": 60000}]}]}`))
	s, _ := f.CreateResponse(context.Background(), turnReq("x", 0, ""))
	defer s.Close()
	ctx, cancel := context.WithCancel(context.Background())
	ev, err := s.Next(ctx)
	if err != nil || ev.Delta != "a" {
		t.Fatalf("first chunk: %v %v", ev, err)
	}
	errc := make(chan error, 1)
	go func() { _, err := s.Next(ctx); errc <- err }()
	cancel()
	select {
	case err := <-errc:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("delay must honour ctx: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("delay ignored cancellation")
	}

	// First-token delay with a deadline; Close also unblocks.
	f2 := New("m1")
	f2.SetScript(mustScript(t, `{"rules": [{"steps": [{"text": ["a"], "first_token_delay_ms": 60000}]}]}`))
	s2, _ := f2.CreateResponse(context.Background(), turnReq("x", 0, ""))
	tctx, tcancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer tcancel()
	if _, err := s2.Next(tctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("first token delay: %v", err)
	}
	go func() { time.Sleep(10 * time.Millisecond); s2.Close() }()
	if _, err := s2.Next(context.Background()); !errors.Is(err, providers.ErrStreamClosed) {
		t.Fatalf("close must unblock a delay: %v", err)
	}

	// Short delays complete normally.
	f3 := New("m1")
	f3.SetScript(mustScript(t, `{"rules": [{"steps": [{"text": ["a", "b"], "chunk_delay_ms": 1, "first_token_delay_ms": 1}]}]}`))
	if r := call(t, f3, turnReq("x", 0, "")); r.text != "ab" {
		t.Fatalf("delayed stream: %+v", r)
	}
}

func TestScriptErrorAfterChunksOnAttempt(t *testing.T) {
	f := New("m1")
	f.SetScript(mustScript(t, `{"rules": [{"name": "flaky", "steps": [{"text": ["x", "y"],
		"error": {"kind": "rate_limit", "retryable": true, "after_chunks": 1, "on_attempt": 1}}]}]}`))
	req := turnReq("go", 0, "")
	r := call(t, f, req)
	pe, ok := providers.AsError(r.err)
	if !ok || pe.Kind != providers.ErrRateLimit || !pe.Retryable || r.text != "x" || r.msg != nil {
		t.Fatalf("attempt 1 must fail after one chunk: %+v (%v)", r, r.err)
	}
	r = call(t, f, req) // retry of the same request
	if r.err != nil || r.text != "xy" || r.msg == nil {
		t.Fatalf("attempt 2 must succeed: %+v", r)
	}

	// Every kind maps onto a typed error; on_attempt 0 fires always.
	for kind, want := range map[string]providers.ErrorKind{
		"overloaded": providers.ErrOverloaded, "auth": providers.ErrAuth, "context_length": providers.ErrBadRequest,
		"network": providers.ErrNetwork, "timeout": providers.ErrTimeout, "server": providers.ErrServer,
		"bad_request": providers.ErrBadRequest, "other": providers.ErrUnknown,
	} {
		g := New("m1")
		g.SetScript(mustScript(t, `{"rules": [{"steps": [{"error": {"kind": "`+kind+`", "message": "boom"}}]}]}`))
		for i := 0; i < 2; i++ {
			r := call(t, g, req)
			pe, ok := providers.AsError(r.err)
			if !ok || pe.Kind != want || pe.Msg != "boom" || pe.Retryable {
				t.Fatalf("%s attempt %d: %+v", kind, i, r.err)
			}
		}
	}
}

func TestScriptExpectations(t *testing.T) {
	f := New("m1")
	f.SetScript(mustScript(t, `{"rules": [{"steps": [{"text": ["ok"], "expect": {
		"system_contains": "MEMORY", "system_not_contains": "FORBIDDEN", "tools_include": ["Read"],
		"model": "m1", "messages_min": 3, "last_user_contains": "please"}}]}]}`))
	good := turnReq("please do", 0, "")
	good.System = "MEMORY: x"
	good.Tools = []providers.ToolDef{{Name: "Read"}}
	if r := call(t, f, good); r.err != nil || r.text != "ok" {
		t.Fatalf("satisfied expectation: %+v", r)
	}
	cases := map[string]func(*providers.Request){
		"system prompt does not contain": func(r *providers.Request) { r.System = "nothing" },
		"system prompt contains":         func(r *providers.Request) { r.System = "MEMORY FORBIDDEN" },
		"not offered":                    func(r *providers.Request) { r.Tools = nil },
		"model is":                       func(r *providers.Request) { r.Model = "m2" },
		"messages, want at least":        func(r *providers.Request) { r.Messages = r.Messages[2:] },
	}
	for want, mutate := range cases {
		req := good
		req.Messages = append([]providers.Message(nil), good.Messages...)
		mutate(&req)
		r := call(t, f, req)
		if r.err == nil || !strings.HasPrefix(r.err.Error(), "fake: expectation failed: ") || !strings.Contains(r.err.Error(), want) {
			t.Fatalf("%s: %v", want, r.err)
		}
		if _, ok := providers.AsError(r.err); ok {
			t.Fatal("expectation failures must not be retryable provider errors")
		}
	}
	bad := good
	bad.Messages = append(append([]providers.Message(nil), good.Messages[:2]...), userMsg("nope"))
	if r := call(t, f, bad); r.err == nil || !strings.Contains(r.err.Error(), "turn input") {
		t.Fatalf("last_user_contains: %v", r.err)
	}
}

// conversation_contains / conversation_not_contains read the user and
// assistant messages of the request (tests/tui's cancel-rewind scenario:
// a prompt cancelled before any output is not sent again).
func TestScriptConversationExpectations(t *testing.T) {
	f := New("m1")
	f.SetScript(mustScript(t, `{"rules": [
		{"match": "^has", "steps": [{"text": ["ok"], "expect": {"conversation_contains": "earlier prompt"}}]},
		{"match": "^lacks", "steps": [{"text": ["ok"], "expect": {"conversation_not_contains": "earlier prompt"}}]}]}`))
	with := providers.Request{Model: "m1", System: "earlier prompt in the system text does not count", Messages: []providers.Message{userMsg("earlier prompt"), userMsg("has it")}}
	without := providers.Request{Model: "m1", System: "earlier prompt in the system text does not count", Messages: []providers.Message{userMsg("has it")}}
	if r := call(t, f, with); r.err != nil || r.text != "ok" {
		t.Fatalf("conversation_contains satisfied: %+v", r)
	}
	if r := call(t, f, without); r.err == nil || !strings.Contains(r.err.Error(), `fake: expectation failed: the conversation does not contain "earlier prompt"`) {
		t.Fatalf("conversation_contains: %v", r.err)
	}
	with.Messages[1], without.Messages[0] = userMsg("lacks it"), userMsg("lacks it")
	if r := call(t, f, without); r.err != nil || r.text != "ok" {
		t.Fatalf("conversation_not_contains satisfied: %+v", r)
	}
	if r := call(t, f, with); r.err == nil || !strings.Contains(r.err.Error(), `fake: expectation failed: the conversation contains "earlier prompt"`) {
		t.Fatalf("conversation_not_contains: %v", r.err)
	}
}

func TestScriptJSONRoundTrip(t *testing.T) {
	full := &Script{
		Models: []string{"sxh-fake-1", "sxh-fake-large"},
		Steps:  []ScriptStep{{Text: []string{"queued"}}},
		Rules: []Rule{{
			Name: "all", Match: "^go", MatchSystem: "sys", MatchModel: "m", Then: "repeat_last",
			Steps: []ScriptStep{
				{
					Reasoning: []string{"think"}, Text: []string{"a", "b"},
					ToolCalls:  []ToolCall{{ID: "c1", Name: "Write", Args: json.RawMessage(`{"path":"a"}`)}},
					Usage:      &UsageSpec{Input: 1, Output: 2, CacheRead: 3, CacheWrite: 4},
					StopReason: "max_tokens", FirstTokenDelayMS: 5, ChunkDelayMS: 6, Hold: "g", HoldAt: 1,
					Error:  &ErrorSpec{Kind: "rate_limit", Retryable: true, Message: "m", AfterChunks: 1, OnAttempt: 2},
					Expect: &Expect{SystemContains: "a", SystemNotContains: "b", ToolsInclude: []string{"t"}, Model: "m", MessagesMin: 2, LastUserContains: "u"},
				},
				{MatchToolResult: "denied", Text: []string{"no"}},
				{Text: []string{"yes"}},
			},
		}},
		Fallback:    &Rule{Name: "fb", Steps: []ScriptStep{{Text: []string{"fb"}}}},
		OnExhausted: "echo",
	}
	raw, err := json.Marshal(full)
	if err != nil {
		t.Fatal(err)
	}
	back, err := ParseScript(raw)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if !reflect.DeepEqual(full, back) {
		t.Fatalf("round trip mismatch:\n%+v\n%+v", full, back)
	}
	for name, js := range map[string]string{
		"unknown field":      `{"rules": [], "bogus": 1}`,
		"bad regexp":         `{"rules": [{"match": "(", "steps": []}]}`,
		"bad guard":          `{"rules": [{"steps": [{"match_tool_result": "("}]}]}`,
		"bad kind":           `{"rules": [{"steps": [{"error": {"kind": "weird"}}]}]}`,
		"bad on_exhausted":   `{"on_exhausted": "panic"}`,
		"bad then":           `{"rules": [{"then": "loop", "steps": []}]}`,
		"tool without name":  `{"rules": [{"steps": [{"tool_calls": [{"id": "x"}]}]}]}`,
		"negative delay":     `{"rules": [{"steps": [{"chunk_delay_ms": -1}]}]}`,
		"unknown step field": `{"steps": [{"txt": ["x"]}]}`,
	} {
		if _, err := ParseScript([]byte(js)); err == nil {
			t.Errorf("%s: must be rejected", name)
		}
	}
	// An invalid Go-constructed script surfaces its error per request.
	f := New("m1")
	f.SetScript(&Script{Rules: []Rule{{Match: "("}}})
	if r := call(t, f, turnReq("x", 0, "")); r.err == nil || !strings.Contains(r.err.Error(), "invalid script") {
		t.Fatalf("invalid script: %v", r.err)
	}
}

func TestScriptFileReload(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "script.json")
	write := func(js string, mod time.Time) {
		t.Helper()
		if err := os.WriteFile(path, []byte(js), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, mod, mod); err != nil {
			t.Fatal(err)
		}
	}
	base := time.Now().Add(-time.Hour)
	write(`{"rules": [{"steps": [{"text": ["v1"]}]}]}`, base)
	f := New("m1")
	if err := f.SetScriptPath(path); err != nil {
		t.Fatal(err)
	}
	if r := call(t, f, turnReq("x", 0, "")); r.text != "v1" {
		t.Fatalf("v1: %+v", r)
	}
	write(`{"rules": [{"steps": [{"text": ["v2"]}]}]}`, base.Add(time.Minute))
	if r := call(t, f, turnReq("x", 0, "")); r.text != "v2" {
		t.Fatalf("reload on mtime change: %+v", r)
	}
	// A broken rewrite keeps the previous script.
	write(`{"rules": [`, base.Add(2*time.Minute))
	if r := call(t, f, turnReq("x", 0, "")); r.text != "v2" {
		t.Fatalf("broken reload must keep v2: %+v", r)
	}
	if err := f.SetScriptPath(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("missing script must fail")
	}
	if _, err := LoadScript(path); err == nil {
		t.Fatal("LoadScript must reject the broken file")
	}
}

func TestSetStepsQueueKeepsPriority(t *testing.T) {
	f := New("m1")
	f.SetScript(mustScript(t, `{"rules": [{"steps": [{"text": ["rule"]}], "then": "repeat_last"}]}`))
	f.SetSteps(TextStep{Chunks: []string{"queued"}})
	if r := call(t, f, turnReq("x", 0, "")); r.text != "queued" {
		t.Fatalf("queue must win: %+v", r)
	}
	if r := call(t, f, turnReq("x", 0, "")); r.text != "rule" {
		t.Fatalf("rules after queue: %+v", r)
	}
	if r := call(t, f, turnReq("x", 4, "ok")); r.text != "rule" {
		t.Fatalf("repeat_last: %+v", r)
	}
	// Top-level script steps load into the queue; rich ScriptSteps work
	// in SetSteps too.
	f.SetScript(mustScript(t, `{"steps": [{"text": ["s{{n}}"], "usage": {"input": 7}}], "rules": [{"steps": [{"text": ["rule"]}]}]}`))
	r := call(t, f, turnReq("x", 0, ""))
	if r.text != "s1" || r.usage == nil || r.usage.InputTokens != 7 {
		t.Fatalf("script steps queue: %+v", r)
	}
	f.SetSteps(ScriptStep{Reasoning: []string{"hmm"}, Text: []string{"rich"}})
	if r := call(t, f, turnReq("x", 0, "")); r.text != "rich" || r.reasoning != "hmm" {
		t.Fatalf("ScriptStep in queue: %+v", r)
	}
	if f.Remaining() != 0 {
		t.Fatalf("remaining = %d", f.Remaining())
	}
}

func TestOnExhaustedModes(t *testing.T) {
	f := New("m1")
	r := call(t, f, turnReq("hi", 0, ""))
	if r.err == nil || !strings.HasPrefix(r.err.Error(), "fake: script exhausted") {
		t.Fatalf("default must error: %v", r.err)
	}
	f.SetOnExhausted("echo")
	if r := call(t, f, turnReq("hi there", 0, "")); r.err != nil || r.text != "(fake) hi there" || r.msg.StopReason != providers.StopEndTurn {
		t.Fatalf("echo: %+v", r)
	}
	g := New("m1")
	g.SetScript(mustScript(t, `{"on_exhausted": "echo", "rules": [{"match": "^never$", "steps": [{"text": ["x"]}]}]}`))
	if r := call(t, g, turnReq("ping", 0, "")); r.text != "(fake) ping" {
		t.Fatalf("script echo: %+v", r)
	}
}

func TestNewNamedAndModels(t *testing.T) {
	f := NewNamed("alt-fake", "m1")
	if f.Name() != "alt-fake" || !reflect.DeepEqual(f.Models(), []string{"m1"}) {
		t.Fatalf("identity: %s %v", f.Name(), f.Models())
	}
	f.SetScript(mustScript(t, `{"models": ["sxh-fake-1", "sxh-fake-large"]}`))
	if !reflect.DeepEqual(f.Models(), []string{"sxh-fake-1", "sxh-fake-large"}) {
		t.Fatalf("script models: %v", f.Models())
	}
	if New("").Models()[0] != "sxh-fake-1" || NewNamed("", "x").Name() != "fake" {
		t.Fatal("defaults")
	}
}

func TestMatchToolResultAlternatives(t *testing.T) {
	f := New("m1")
	f.SetScript(mustScript(t, `{"rules": [{"name": "shell", "match": "run echo", "steps": [
		{"text": ["I'll run it."], "tool_calls": [{"id": "c1", "name": "Bash", "args": {"command": "echo hi"}}]},
		{"match_tool_result": "denied|rejected", "text": ["OK, I won't run it."]},
		{"match_tool_result": "is_error", "text": ["It failed."]},
		{"match_tool_result": "^exit 3", "text": ["Exit three."]},
		{"text": ["It printed hi."]},
		{"match_tool_result": "never", "text": ["only guarded"]}
	]}]}`))
	r := call(t, f, turnReq("please run echo", 0, ""))
	if r.msg == nil || len(r.msg.ToolUses()) != 1 || r.msg.StopReason != providers.StopToolUse || r.text != "I'll run it." {
		t.Fatalf("position 0: %+v", r)
	}
	if r := call(t, f, turnReq("please run echo", 1, "denied by permission policy: x")); r.text != "OK, I won't run it." {
		t.Fatalf("denied alternative: %+v", r)
	}
	req := turnReq("please run echo", 0, "")
	req.Messages = append(req.Messages, asstMsg(), toolMsg("boom", true))
	if r := call(t, f, req); r.text != "It failed." {
		t.Fatalf("is_error alternative: %+v", r)
	}
	if r := call(t, f, turnReq("please run echo", 1, "exit 3")); r.text != "Exit three." {
		t.Fatalf("regexp alternative: %+v", r)
	}
	if r := call(t, f, turnReq("please run echo", 1, "hi")); r.text != "It printed hi." {
		t.Fatalf("default alternative: %+v", r)
	}
	if r := call(t, f, turnReq("please run echo", 2, "hi")); r.err == nil || !strings.Contains(r.err.Error(), "no match_tool_result alternative") {
		t.Fatalf("guard-only position without match: %+v", r)
	}
}

func TestScriptToolCallsUsageAndReasoning(t *testing.T) {
	f := New("m1")
	f.SetScript(mustScript(t, `{"rules": [{"steps": [{
		"reasoning": ["think ", "hard"], "text": ["on {{model}}"],
		"tool_calls": [{"id": "a", "name": "Read", "args": {"path": "x"}}, {"name": "list_directory"}],
		"usage": {"input": 1200, "output": 9, "cache_read": 1000, "cache_write": 50}
	}, {"text": ["done"], "stop_reason": "max_tokens"}]}]}`))
	r := call(t, f, turnReq("go", 0, ""))
	if r.reasoning != "think hard" || r.text != "on m1" {
		t.Fatalf("deltas: %+v", r)
	}
	uses := r.msg.ToolUses()
	if len(uses) != 2 || uses[0].CallID != "a" || uses[1].CallID != "call_1_2" || string(uses[1].Input) != "{}" || r.msg.StopReason != providers.StopToolUse {
		t.Fatalf("parallel calls: %+v", r.msg)
	}
	if r.msg.Text() != "on m1" {
		t.Fatalf("message text must exclude reasoning: %q", r.msg.Text())
	}
	if u := r.usage; u == nil || u.InputTokens != 1200 || u.OutputTokens != 9 || u.CacheReadTokens != 1000 || u.CacheWriteTokens != 50 {
		t.Fatalf("usage: %+v", r.usage)
	}
	r = call(t, f, turnReq("go", 1, "ok"))
	if r.usage != nil || r.msg.StopReason != providers.StopMaxTokens || r.text != "done" {
		t.Fatalf("no usage must stay nil; explicit stop reason: %+v", r)
	}

	// Legacy steps: zero usage is nil, Thinking is reasoning, stop reasons set.
	g := New("m1",
		ToolCallStep{CallID: "c1", Tool: "Read", Args: json.RawMessage(`{}`), Thinking: "hmm"},
		TextStep{Chunks: []string{"x"}},
		TextStep{Chunks: []string{"y"}, Usage: providers.Usage{OutputTokens: 1}},
		MultiToolCallStep{Reasoning: "r", Text: "t", Calls: []ToolCall{{ID: "p1", Name: "a"}, {Name: "b"}}, Usage: providers.Usage{InputTokens: 2}},
	)
	r = call(t, g, turnReq("go", 0, ""))
	if r.reasoning != "hmm" || r.text != "" || r.usage != nil || r.msg.StopReason != providers.StopToolUse {
		t.Fatalf("legacy tool call: %+v", r)
	}
	r = call(t, g, turnReq("go", 0, ""))
	if r.usage != nil || r.msg.StopReason != providers.StopEndTurn {
		t.Fatalf("legacy text: %+v", r)
	}
	if r = call(t, g, turnReq("go", 0, "")); r.usage == nil || r.usage.OutputTokens != 1 {
		t.Fatalf("legacy usage: %+v", r)
	}
	r = call(t, g, turnReq("go", 2, "ok"))
	if r.reasoning != "r" || r.text != "t" || len(r.msg.ToolUses()) != 2 || r.msg.ToolUses()[1].CallID != "call_3_2" || r.usage.InputTokens != 2 {
		t.Fatalf("multi tool call step: %+v", r)
	}
}

func TestLegacyErrorStepsWithoutError(t *testing.T) {
	f := New("m1", ErrorStep{}, StreamInterruptStep{Deltas: []string{"p"}})
	if r := call(t, f, turnReq("x", 0, "")); r.err == nil {
		t.Fatal("error step without error must still fail")
	}
	if r := call(t, f, turnReq("x", 0, "")); r.err == nil || r.text != "p" {
		t.Fatalf("interrupt without error: %+v", r)
	}
	// Next after an error keeps returning it; after Close, stream closed.
	g := New("m1", ErrorStep{Err: errors.New("boom")})
	s, _ := g.CreateResponse(context.Background(), turnReq("x", 0, ""))
	ctx := context.Background()
	_, err1 := s.Next(ctx)
	_, err2 := s.Next(ctx)
	if err1 == nil || err2 == nil || err1.Error() != "boom" || err2.Error() != "boom" {
		t.Fatalf("sticky error: %v %v", err1, err2)
	}
	_ = s.Close()
	if _, err := s.Next(ctx); !errors.Is(err, providers.ErrStreamClosed) {
		t.Fatalf("after close: %v", err)
	}
}
