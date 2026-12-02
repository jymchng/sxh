package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// drained is everything one stream produced.
type drained struct {
	deltas    string
	reasoning string
	order     []providers.EventKind
	msg       *providers.Message
	usage     *providers.Usage
	completes int
}

// serveSSE starts a server that records the decoded request body and
// answers with the given SSE fixture.
func serveSSE(t *testing.T, fixture string, gotReq *map[string]any) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if gotReq != nil {
			if err := json.NewDecoder(r.Body).Decode(gotReq); err != nil {
				t.Errorf("decode body: %v", err)
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, fixture)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runStream(t *testing.T, srv *httptest.Server, req providers.Request) drained {
	t.Helper()
	a := New(Options{BaseURL: srv.URL, Model: "gpt-test", Client: srv.Client()})
	stream, err := a.CreateResponse(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	var d drained
	for {
		ev, err := stream.Next(context.Background())
		if errors.Is(err, providers.ErrStreamClosed) {
			return d
		}
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		d.order = append(d.order, ev.Kind)
		switch ev.Kind {
		case providers.EventDelta:
			d.deltas += ev.Delta
		case providers.EventReasoningDelta:
			d.reasoning += ev.Delta
		case providers.EventMessageComplete:
			d.completes++
			d.msg, d.usage = ev.Message, ev.Usage
		}
	}
}

func userReq(effort string) providers.Request {
	return providers.Request{
		Effort:   effort,
		Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "hi"}}}},
	}
}

func TestOpenAICachedTokensAreSplitOutOfInput(t *testing.T) {
	srv := serveSSE(t, `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}]}

data: {"choices":[],"usage":{"prompt_tokens":100,"completion_tokens":9,"prompt_tokens_details":{"cached_tokens":64}}}

data: [DONE]

`, nil)
	d := runStream(t, srv, userReq(""))
	if d.usage == nil {
		t.Fatal("usage missing")
	}
	want := providers.Usage{InputTokens: 36, OutputTokens: 9, CacheReadTokens: 64}
	if *d.usage != want {
		t.Fatalf("usage = %+v, want %+v", *d.usage, want)
	}
	if total := d.usage.InputTokens + d.usage.CacheReadTokens + d.usage.CacheWriteTokens; total != 100 {
		t.Fatalf("total prompt must equal prompt_tokens, got %d", total)
	}
	if d.msg.StopReason != providers.StopEndTurn {
		t.Fatalf("stop reason = %q", d.msg.StopReason)
	}
}

func TestOpenAIDeepSeekCacheHitTokens(t *testing.T) {
	srv := serveSSE(t, `data: {"choices":[{"delta":{"content":"ok"},"finish_reason":"stop"}],"usage":{"prompt_tokens":50,"completion_tokens":2,"prompt_cache_hit_tokens":40,"prompt_cache_miss_tokens":10}}

data: [DONE]

`, nil)
	d := runStream(t, srv, userReq(""))
	want := providers.Usage{InputTokens: 10, OutputTokens: 2, CacheReadTokens: 40}
	if d.usage == nil || *d.usage != want {
		t.Fatalf("usage = %+v, want %+v", d.usage, want)
	}
}

func TestOpenAIReasoningDeltas(t *testing.T) {
	srv := serveSSE(t, `data: {"choices":[{"delta":{"role":"assistant","reasoning_content":"think "}}]}

data: {"choices":[{"delta":{"reasoning_content":"hard"}}]}

data: {"choices":[{"delta":{"reasoning":"router"}}]}

data: {"choices":[{"delta":{"reasoning_content":"pref","reasoning":"dup"}}]}

data: {"choices":[{"delta":{"content":"answer"},"finish_reason":"stop"}]}

data: [DONE]

`, nil)
	d := runStream(t, srv, userReq(""))
	if d.reasoning != "think hardrouterpref" {
		t.Fatalf("reasoning = %q", d.reasoning)
	}
	if d.deltas != "answer" {
		t.Fatalf("reasoning must not leak into answer text: %q", d.deltas)
	}
	if d.msg == nil || d.msg.Text() != "answer" {
		t.Fatalf("final message = %+v", d.msg)
	}
	if d.order[0] != providers.EventReasoningDelta || d.order[len(d.order)-1] != providers.EventMessageComplete {
		t.Fatalf("event order = %v", d.order)
	}
}

func TestOpenAIStopReasonMapping(t *testing.T) {
	for finish, want := range map[string]string{
		"stop":           providers.StopEndTurn,
		"tool_calls":     providers.StopToolUse,
		"function_call":  providers.StopToolUse,
		"length":         providers.StopMaxTokens,
		"content_filter": providers.StopRefusal,
		"weird_vendor":   "weird_vendor",
	} {
		srv := serveSSE(t, `data: {"choices":[{"delta":{"content":"x"},"finish_reason":"`+finish+`"}]}

data: [DONE]

`, nil)
		d := runStream(t, srv, userReq(""))
		if d.msg == nil || d.msg.StopReason != want {
			t.Fatalf("finish_reason %q: stop reason = %+v, want %q", finish, d.msg, want)
		}
	}
	// No finish_reason reported: empty.
	srv := serveSSE(t, "data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\ndata: [DONE]\n\n", nil)
	if d := runStream(t, srv, userReq("")); d.msg.StopReason != "" {
		t.Fatalf("unreported stop reason must be empty, got %q", d.msg.StopReason)
	}
}

func TestOpenAIReasoningEffortOnlyWhenSet(t *testing.T) {
	fixture := "data: {\"choices\":[{\"delta\":{\"content\":\"x\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
	for effort, want := range map[string]any{"": nil, "low": "low", "medium": "medium", "high": "high", "xhigh": "xhigh", "max": "xhigh"} {
		var body map[string]any
		srv := serveSSE(t, fixture, &body)
		runStream(t, srv, userReq(effort))
		got, present := body["reasoning_effort"]
		if want == nil {
			if present {
				t.Fatalf("effort %q: reasoning_effort must be omitted, got %v", effort, got)
			}
			continue
		}
		if got != want {
			t.Fatalf("effort %q: reasoning_effort = %v, want %v", effort, got, want)
		}
		if so, ok := body["stream_options"].(map[string]any); !ok || so["include_usage"] != true {
			t.Fatalf("stream_options.include_usage must be requested: %v", body["stream_options"])
		}
	}
}

func TestOpenAIMissingAndZeroUsage(t *testing.T) {
	// No usage chunk at all (server ignores include_usage): nil usage.
	srv := serveSSE(t, "data: {\"choices\":[{\"delta\":{\"content\":\"x\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", nil)
	d := runStream(t, srv, userReq(""))
	if d.usage != nil || d.completes != 1 {
		t.Fatalf("missing usage chunk: usage=%+v completes=%d", d.usage, d.completes)
	}
	// Zero usage reported: a zero (non-nil) usage, no crash.
	srv = serveSSE(t, "data: {\"choices\":[{\"delta\":{\"content\":\"x\"},\"finish_reason\":\"stop\"}]}\n\ndata: {\"choices\":[],\"usage\":{\"prompt_tokens\":0,\"completion_tokens\":0}}\n\ndata: [DONE]\n\n", nil)
	d = runStream(t, srv, userReq(""))
	if d.usage == nil || !d.usage.IsZero() {
		t.Fatalf("zero usage = %+v", d.usage)
	}
	// Bogus cached_tokens larger than prompt_tokens is clamped.
	srv = serveSSE(t, "data: {\"choices\":[],\"usage\":{\"prompt_tokens\":5,\"completion_tokens\":1,\"prompt_tokens_details\":{\"cached_tokens\":9}}}\n\ndata: [DONE]\n\n", nil)
	d = runStream(t, srv, userReq(""))
	if d.usage == nil || d.usage.InputTokens != 0 || d.usage.CacheReadTokens != 5 {
		t.Fatalf("clamped usage = %+v", d.usage)
	}
	// Stream ending without [DONE] (EOF) still completes once.
	srv = serveSSE(t, "data: {\"choices\":[{\"delta\":{\"content\":\"x\"}}]}\n\n", nil)
	d = runStream(t, srv, userReq(""))
	if d.completes != 1 || d.usage != nil || d.msg.Text() != "x" {
		t.Fatalf("EOF completion: %+v", d)
	}
}

func TestOpenAIParallelToolCallsOrderedByIndex(t *testing.T) {
	// Indices that do not start at 0 and arrive out of order must all be
	// kept, ordered by index.
	srv := serveSSE(t, `data: {"choices":[{"delta":{"tool_calls":[{"index":3,"id":"c3","function":{"name":"b","arguments":"{}"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":1,"id":"c1","function":{"name":"a","arguments":"{\"x\":1}"}}]}}]}

data: {"choices":[{"delta":{},"finish_reason":"tool_calls"}]}

data: [DONE]

`, nil)
	d := runStream(t, srv, userReq(""))
	uses := d.msg.ToolUses()
	if len(uses) != 2 || uses[0].CallID != "c1" || uses[1].CallID != "c3" {
		t.Fatalf("tool uses = %+v", uses)
	}
	if d.msg.StopReason != providers.StopToolUse {
		t.Fatalf("stop reason = %q", d.msg.StopReason)
	}
	if !strings.Contains(string(uses[0].Input), `"x":1`) {
		t.Fatalf("args = %s", uses[0].Input)
	}
}
