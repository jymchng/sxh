package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

func effortReq(effort, mode string) providers.Request {
	r := userReq(effort)
	r.Thinking = mode
	return r
}

func TestAnthropicAdaptiveEffortMapping(t *testing.T) {
	for _, effort := range providers.EffortLevels() {
		var body map[string]any
		req := effortReq(effort, providers.ThinkingAdaptive)
		req.Temperature = 0.7
		runStream(t, serveSSE(t, stopFixture("end_turn"), &body), req)
		th, _ := body["thinking"].(map[string]any)
		// A headless call: Claude Code's display "omitted".
		if th["type"] != "adaptive" || th["display"] != "omitted" {
			t.Fatalf("effort %s: thinking = %v", effort, body["thinking"])
		}
		if _, has := th["budget_tokens"]; has {
			t.Fatalf("effort %s: adaptive thinking must not carry budget_tokens", effort)
		}
		oc, _ := body["output_config"].(map[string]any)
		if oc["effort"] != effort {
			t.Fatalf("effort %s: output_config = %v", effort, body["output_config"])
		}
		if _, has := body["temperature"]; has {
			t.Fatalf("effort %s: temperature must be dropped with thinking", effort)
		}
	}
	// The default mode ("" from callers that know nothing about the
	// model) is adaptive.
	var body map[string]any
	runStream(t, serveSSE(t, stopFixture("end_turn"), &body), effortReq("high", ""))
	if th, _ := body["thinking"].(map[string]any); th["type"] != "adaptive" {
		t.Fatalf("default mode: %v", body)
	}
}

func TestAnthropicBudgetEffortMapping(t *testing.T) {
	// Claude Code's clamp: max(1024, min(max_tokens - 1, budget)), with
	// max_tokens (32000 here) left as it is.
	want := map[string]float64{"low": 2048, "medium": 8192, "high": 16384, "xhigh": 31999, "max": 31999}
	for effort, budget := range want {
		var body map[string]any
		runStream(t, serveSSE(t, stopFixture("end_turn"), &body), effortReq(effort, providers.ThinkingBudget))
		th, _ := body["thinking"].(map[string]any)
		if th["type"] != "enabled" || th["budget_tokens"] != budget {
			t.Fatalf("effort %s: thinking = %v", effort, body["thinking"])
		}
		if _, has := body["output_config"]; has {
			t.Fatalf("effort %s: budget mode must not send output_config", effort)
		}
		if mt, _ := body["max_tokens"].(float64); mt <= budget {
			t.Fatalf("effort %s: max_tokens %v must exceed the budget %v", effort, mt, budget)
		}
	}
	// An explicit budget wins over the level.
	var body map[string]any
	req := effortReq("low", providers.ThinkingBudget)
	req.ThinkingBudget = 5000
	runStream(t, serveSSE(t, stopFixture("end_turn"), &body), req)
	if th, _ := body["thinking"].(map[string]any); th["budget_tokens"] != float64(5000) {
		t.Fatalf("explicit budget: %v", body["thinking"])
	}
	// The clamp's two ends, and the default budget (everything under
	// max_tokens) of a model that thinks without an effort.
	for _, c := range []struct {
		budget, maxTokens int
		effort            string
		want              float64
	}{
		{budget: 100, maxTokens: 8000, effort: "low", want: 1024},
		{budget: 50000, maxTokens: 8000, effort: "low", want: 7999},
		{budget: 0, maxTokens: 8000, effort: "", want: 7999},
	} {
		req := effortReq(c.effort, providers.ThinkingBudget)
		req.ThinkingBudget, req.MaxTokens, req.ThinkingAlways = c.budget, c.maxTokens, true
		body = nil
		runStream(t, serveSSE(t, stopFixture("end_turn"), &body), req)
		th, _ := body["thinking"].(map[string]any)
		if th["budget_tokens"] != c.want || body["max_tokens"] != float64(c.maxTokens) {
			t.Fatalf("clamp %+v: thinking %v max_tokens %v", c, th, body["max_tokens"])
		}
	}
}

const thinkingToolFixture = `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":10,"output_tokens":1}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":"","signature":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"let me "}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"think"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"SIG=="}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: content_block_start
data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"Read","input":{}}}

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"a\"}"}}

event: content_block_stop
data: {"type":"content_block_stop","index":1}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":20}}

event: message_stop
data: {"type":"message_stop"}

`

// twoCallServer answers the first request with a thinking+tool_use
// response and records every request body.
func twoCallServer(t *testing.T) (*httptest.Server, *[]map[string]any) {
	t.Helper()
	var (
		mu     sync.Mutex
		bodies []map[string]any
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		mu.Lock()
		bodies = append(bodies, b)
		n := len(bodies)
		mu.Unlock()
		w.Header().Set("Content-Type", "text/event-stream")
		if n == 1 {
			_, _ = io.WriteString(w, thinkingToolFixture)
			return
		}
		_, _ = io.WriteString(w, stopFixture("end_turn"))
	}))
	t.Cleanup(srv.Close)
	return srv, &bodies
}

func consume(t *testing.T, a *Adapter, req providers.Request) (reasoning string, starts []providers.StreamEvent, msg *providers.Message) {
	t.Helper()
	st, err := a.CreateResponse(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for {
		ev, err := st.Next(context.Background())
		if errors.Is(err, providers.ErrStreamClosed) {
			return
		}
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		switch ev.Kind {
		case providers.EventReasoningDelta:
			reasoning += ev.Delta
		case providers.EventToolUseStart:
			starts = append(starts, ev)
		case providers.EventMessageComplete:
			msg = ev.Message
		}
	}
}

func followUp(first *providers.Message) []providers.Message {
	return []providers.Message{
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hi"}}},
		{Role: providers.RoleAssistant, Blocks: first.Blocks},
		{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{CallID: "toolu_1", Content: "ok"}}},
	}
}

func TestAnthropicThinkingDeltasToolStartAndBudgetReplay(t *testing.T) {
	srv, bodies := twoCallServer(t)
	a := New(Options{BaseURL: srv.URL, Model: "claude-old", Client: srv.Client()})
	req := effortReq("high", providers.ThinkingBudget)
	reasoning, starts, msg := consume(t, a, req)
	if reasoning != "let me think" {
		t.Fatalf("reasoning = %q", reasoning)
	}
	if len(starts) != 1 || starts[0].CallID != "toolu_1" || starts[0].ToolName != "Read" {
		t.Fatalf("tool start events = %+v", starts)
	}
	if msg == nil || len(msg.ToolUses()) != 1 || msg.Text() != "" {
		t.Fatalf("message = %+v", msg)
	}

	// The follow-up replays the signed thinking block ahead of tool_use.
	req.Messages = followUp(msg)
	consume(t, a, req)
	second := (*bodies)[1]
	if th, _ := second["thinking"].(map[string]any); th["type"] != "enabled" {
		t.Fatalf("second request must keep thinking enabled: %v", second["thinking"])
	}
	msgs := second["messages"].([]any)
	content := msgs[1].(map[string]any)["content"].([]any)
	if len(content) != 2 {
		t.Fatalf("assistant content = %v", content)
	}
	th := content[0].(map[string]any)
	if th["type"] != "thinking" || th["thinking"] != "let me think" || th["signature"] != "SIG==" {
		t.Fatalf("replayed thinking block = %v", th)
	}
	if content[1].(map[string]any)["type"] != "tool_use" {
		t.Fatalf("tool_use must follow thinking: %v", content)
	}
}

func TestAnthropicBudgetWithoutReplayableThinkingDisablesIt(t *testing.T) {
	srv, bodies := twoCallServer(t)
	first := New(Options{BaseURL: srv.URL, Model: "claude-old", Client: srv.Client()})
	req := effortReq("high", providers.ThinkingBudget)
	_, _, msg := consume(t, first, req)

	// A fresh adapter (daemon restart) has no thinking blocks to replay:
	// thinking is left off for the continuation rather than sending a
	// request the API rejects.
	second := New(Options{BaseURL: srv.URL, Model: "claude-old", Client: srv.Client()})
	req.Messages = followUp(msg)
	consume(t, second, req)
	body := (*bodies)[1]
	if _, has := body["thinking"]; has {
		t.Fatalf("thinking must be off without replayable blocks: %v", body["thinking"])
	}
	content := body["messages"].([]any)[1].(map[string]any)["content"].([]any)
	if len(content) != 1 || content[0].(map[string]any)["type"] != "tool_use" {
		t.Fatalf("assistant content = %v", content)
	}
}

// D346-21: in adaptive mode the thinking blocks of earlier responses go
// back with their messages, as Claude Code replays them (capture
// prompts/112); another model's blocks, a request without thinking and
// an adapter that no longer has them send the history without.
func TestAnthropicAdaptiveReplaysThinking(t *testing.T) {
	assistant := func(body map[string]any) []any {
		return body["messages"].([]any)[1].(map[string]any)["content"].([]any)
	}
	srv, bodies := twoCallServer(t)
	a := New(Options{BaseURL: srv.URL, Model: "claude-new", Client: srv.Client()})
	req := effortReq("max", providers.ThinkingAdaptive)
	_, _, msg := consume(t, a, req)
	req.Messages = followUp(msg)
	consume(t, a, req)
	body := (*bodies)[1]
	if th, _ := body["thinking"].(map[string]any); th["type"] != "adaptive" {
		t.Fatalf("thinking = %v", body["thinking"])
	}
	content := assistant(body)
	if len(content) != 2 {
		t.Fatalf("assistant content = %v", content)
	}
	if th := content[0].(map[string]any); th["type"] != "thinking" || th["thinking"] != "let me think" || th["signature"] != "SIG==" {
		t.Fatalf("replayed thinking block = %v", th)
	}
	if content[1].(map[string]any)["type"] != "tool_use" {
		t.Fatalf("tool_use must follow thinking: %v", content)
	}

	// Another model never gets these blocks (its API would refuse the
	// signature), and neither does a request with thinking turned off.
	other := req
	other.Model = "claude-other"
	consume(t, a, other)
	if c := assistant((*bodies)[2]); len(c) != 1 {
		t.Fatalf("another model got the thinking blocks: %v", c)
	}
	off := req
	off.Thinking = providers.ThinkingDisabled
	consume(t, a, off)
	if c := assistant((*bodies)[3]); len(c) != 1 {
		t.Fatalf("a request without thinking got the blocks: %v", c)
	}
	// A fresh adapter (daemon restart) has nothing to replay.
	fresh := New(Options{BaseURL: srv.URL, Model: "claude-new", Client: srv.Client()})
	consume(t, fresh, req)
	if c := assistant((*bodies)[4]); len(c) != 1 {
		t.Fatalf("a fresh adapter replayed thinking: %v", c)
	}
}

// A refused thinking block is healed: the request goes again without
// the replayed blocks, which are forgotten.
func TestAnthropicReplayedThinkingRefusedIsStripped(t *testing.T) {
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]any
		_ = json.NewDecoder(r.Body).Decode(&b)
		bodies = append(bodies, b)
		if len(bodies) == 2 {
			w.WriteHeader(400)
			_, _ = io.WriteString(w, `{"type":"error","error":{"type":"invalid_request_error","message":"messages.1.content.0: Invalid `+"`signature`"+` in `+"`thinking`"+` block"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		if len(bodies) == 1 {
			_, _ = io.WriteString(w, thinkingToolFixture)
			return
		}
		_, _ = io.WriteString(w, stopFixture("end_turn"))
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Model: "claude-new", Client: srv.Client()})
	req := effortReq("high", providers.ThinkingAdaptive)
	_, _, msg := consume(t, a, req)
	req.Messages = followUp(msg)
	consume(t, a, req)
	if len(bodies) != 3 {
		t.Fatalf("%d requests, want the refused one and its retry", len(bodies))
	}
	content := func(i int) []any {
		return bodies[i]["messages"].([]any)[1].(map[string]any)["content"].([]any)
	}
	if len(content(1)) != 2 || len(content(2)) != 1 {
		t.Fatalf("refused request %v, retry %v", content(1), content(2))
	}
	consume(t, a, req)
	if len(content(3)) != 1 {
		t.Fatalf("the refused blocks were replayed again: %v", content(3))
	}
}

// A response without tool calls is keyed by its text; the cache drops
// the least recently used response first.
func TestThinkingCacheKeysAndEviction(t *testing.T) {
	text := []providers.ContentBlock{providers.TextBlock{Text: "an answer"}}
	if k := thinkKey(text); !strings.HasPrefix(k, "text:") || k != thinkKey(text) {
		t.Fatalf("text key = %q", k)
	}
	if k := thinkKey([]providers.ContentBlock{providers.TextBlock{Text: "x"}, providers.ToolUseBlock{CallID: "toolu_9"}}); k != "toolu_9" {
		t.Fatalf("tool key = %q", k)
	}
	if k := thinkKey(nil); k != "" {
		t.Fatalf("empty key = %q", k)
	}
	c := newThinkingCache(2)
	raw := []json.RawMessage{json.RawMessage(`{"type":"thinking"}`)}
	c.put("a", "m", raw)
	c.put("b", "m", raw)
	if c.get("a", "m") == nil { // touches a: b is now the oldest
		t.Fatal("a lost")
	}
	c.put("c", "m", raw)
	if c.get("b", "m") != nil || c.get("a", "m") == nil || c.get("c", "m") == nil {
		t.Fatal("the least recently used entry was not the one dropped")
	}
	if c.get("a", "other") != nil {
		t.Fatal("another model's blocks were returned")
	}
}

func TestAnthropicOverloadedClassification(t *testing.T) {
	// HTTP 529 before the stream starts.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(529)
		_, _ = io.WriteString(w, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Model: "m", Client: srv.Client()})
	_, err := a.CreateResponse(context.Background(), userReq(""))
	if !providers.IsOverloaded(err) {
		t.Fatalf("529 = %v", err)
	}
	if pe, _ := providers.AsError(err); !pe.Retryable {
		t.Fatal("overload must be retryable")
	}

	// overloaded_error delivered as an SSE error event mid-stream.
	mid := `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":1,"output_tokens":0}}}

event: error
data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}

`
	s2 := serveSSE(t, mid, nil)
	a = New(Options{BaseURL: s2.URL, Model: "m", Client: s2.Client()})
	st, err := a.CreateResponse(context.Background(), userReq(""))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	for {
		_, err = st.Next(context.Background())
		if err != nil {
			break
		}
	}
	if !providers.IsOverloaded(err) {
		t.Fatalf("stream overload = %v", err)
	}

	// Other stream error types keep their own kinds.
	if pe := streamError("p", `{"type":"error","error":{"type":"invalid_request_error","message":"x"}}`); pe.Kind != providers.ErrBadRequest || pe.Retryable {
		t.Fatalf("invalid_request_error = %+v", pe)
	}
	if pe := streamError("p", `garbage`); pe.Kind != providers.ErrNetwork || !pe.Retryable {
		t.Fatalf("unparseable error = %+v", pe)
	}
}
