package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

type drained struct {
	deltas    string
	reasoning string
	msg       *providers.Message
	usage     *providers.Usage
	completes int
}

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
	a := New(Options{BaseURL: srv.URL, Model: "claude-test", Client: srv.Client()})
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

const thinkingSSE = `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":12,"output_tokens":1,"cache_read_input_tokens":2048,"cache_creation_input_tokens":512}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"thinking","thinking":""}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"let me "}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"thinking_delta","thinking":"think"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"signature_delta","signature":"EqQBCgIYAh"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: content_block_start
data: {"type":"content_block_start","index":1,"content_block":{"type":"redacted_thinking","data":"opaque"}}

event: content_block_stop
data: {"type":"content_block_stop","index":1}

event: content_block_start
data: {"type":"content_block_start","index":2,"content_block":{"type":"text","text":""}}

event: ping
data: {"type":"ping"}

event: content_block_delta
data: {"type":"content_block_delta","index":2,"delta":{"type":"text_delta","text":"done"}}

event: content_block_stop
data: {"type":"content_block_stop","index":2}

event: content_block_start
data: {"type":"content_block_start","index":3,"content_block":{"type":"tool_use","id":"toolu_7","name":"read_file"}}

event: content_block_delta
data: {"type":"content_block_delta","index":3,"delta":{"type":"input_json_delta","partial_json":"{\"path\":\"a\"}"}}

event: content_block_stop
data: {"type":"content_block_stop","index":3}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":20}}

event: message_delta
data: {"type":"message_delta","delta":{},"usage":{"output_tokens":42}}

event: message_stop
data: {"type":"message_stop"}

`

func TestAnthropicThinkingCacheUsageAndStopReason(t *testing.T) {
	srv := serveSSE(t, thinkingSSE, nil)
	d := runStream(t, srv, userReq(""))
	if d.reasoning != "let me think" {
		t.Fatalf("reasoning = %q", d.reasoning)
	}
	if d.deltas != "done" || d.msg.Text() != "done" {
		t.Fatalf("thinking/redacted/signature must not leak into text: deltas=%q text=%q", d.deltas, d.msg.Text())
	}
	uses := d.msg.ToolUses()
	if len(uses) != 1 || uses[0].CallID != "toolu_7" || string(uses[0].Input) != `{"path":"a"}` {
		t.Fatalf("tool uses = %+v", uses)
	}
	want := providers.Usage{InputTokens: 12, OutputTokens: 42, CacheReadTokens: 2048, CacheWriteTokens: 512}
	if d.usage == nil || *d.usage != want {
		t.Fatalf("usage = %+v, want %+v (output_tokens is cumulative: last value wins)", d.usage, want)
	}
	if d.msg.StopReason != providers.StopToolUse {
		t.Fatalf("stop reason = %q", d.msg.StopReason)
	}
	if d.completes != 1 {
		t.Fatalf("completes = %d", d.completes)
	}
}

func stopFixture(reason string) string {
	return `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":3}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"x"}}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"` + reason + `"},"usage":{"output_tokens":1}}

event: message_stop
data: {"type":"message_stop"}

`
}

func TestAnthropicStopReasonMapping(t *testing.T) {
	for reason, want := range map[string]string{
		"end_turn":      providers.StopEndTurn,
		"tool_use":      providers.StopToolUse,
		"max_tokens":    providers.StopMaxTokens,
		"stop_sequence": providers.StopSequence,
		"refusal":       providers.StopRefusal,
		"pause_turn":    "pause_turn",
	} {
		d := runStream(t, serveSSE(t, stopFixture(reason), nil), userReq(""))
		if d.msg == nil || d.msg.StopReason != want {
			t.Fatalf("stop_reason %q: got %+v, want %q", reason, d.msg, want)
		}
	}
}

func TestAnthropicMissingAndZeroUsage(t *testing.T) {
	// No usage anywhere: nil usage, single completion, no crash.
	noUsage := `event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"x"}}

event: message_stop
data: {"type":"message_stop"}

`
	d := runStream(t, serveSSE(t, noUsage, nil), userReq(""))
	if d.usage != nil || d.completes != 1 || d.msg.StopReason != "" {
		t.Fatalf("missing usage: usage=%+v completes=%d stop=%q", d.usage, d.completes, d.msg.StopReason)
	}
	// Zero usage reported: zero (non-nil) usage.
	zero := `event: message_start
data: {"type":"message_start","message":{"usage":{"input_tokens":0,"output_tokens":0}}}

event: message_stop
data: {"type":"message_stop"}

`
	d = runStream(t, serveSSE(t, zero, nil), userReq(""))
	if d.usage == nil || !d.usage.IsZero() {
		t.Fatalf("zero usage = %+v", d.usage)
	}
	// message_start without a usage object, stream cut before
	// message_stop (EOF): still completes once.
	cut := `event: message_start
data: {"type":"message_start","message":{}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"y"}}

`
	d = runStream(t, serveSSE(t, cut, nil), userReq(""))
	if d.completes != 1 || d.usage != nil || d.msg.Text() != "y" {
		t.Fatalf("cut stream: %+v", d)
	}
}

func TestAnthropicNoEffortSendsNoThinking(t *testing.T) {
	var body map[string]any
	runStream(t, serveSSE(t, stopFixture("end_turn"), &body), userReq(""))
	for _, k := range []string{"thinking", "output_config", "reasoning_effort", "effort"} {
		if _, ok := body[k]; ok {
			t.Fatalf("no effort must send no %q: %v", k, body)
		}
	}
}
