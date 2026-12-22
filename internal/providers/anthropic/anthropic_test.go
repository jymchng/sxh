package anthropic

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

const anthropicSSE = `event: message_start
data: {"type":"message_start","message":{"id":"msg_01abc","usage":{"input_tokens":21}}}

event: content_block_start
data: {"type":"content_block_start","index":0,"content_block":{"type":"text"}}

event: content_block_delta
data: {"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"plan"}}

event: content_block_stop
data: {"type":"content_block_stop","index":0}

event: content_block_start
data: {"type":"content_block_start","index":1,"content_block":{"type":"tool_use","id":"toolu_1","name":"git_status"}}

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"{\"repo\":\"sxh"}}

event: content_block_delta
data: {"type":"content_block_delta","index":1,"delta":{"type":"input_json_delta","partial_json":"\"}"}}

event: content_block_stop
data: {"type":"content_block_stop","index":1}

event: message_delta
data: {"type":"message_delta","delta":{"stop_reason":"tool_use"},"usage":{"output_tokens":13}}

event: message_stop
data: {"type":"message_stop"}

`

func TestAnthropicStreaming(t *testing.T) {
	var apiKey, version string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		apiKey = r.Header.Get("x-api-key")
		version = r.Header.Get("anthropic-version")
		if !strings.HasSuffix(r.URL.Path, "/v1/messages") {
			t.Errorf("path = %s", r.URL.Path)
		}
		var req anthropicRequest
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Errorf("body: %v", err)
		}
		// A request without Cache.On places no breakpoint.
		if len(req.System) != 1 || req.System[0].Text != "be helpful" || req.System[0].CacheControl != nil {
			t.Errorf("system = %+v", req.System)
		}
		if len(req.Tools) != 2 || req.Tools[0].Name != placeholderName || req.Tools[1].Name != "git_status" {
			t.Errorf("tools = %+v", req.Tools)
		}
		// Tool result must be mapped into a user turn.
		foundToolResult := false
		for _, m := range req.Messages {
			for _, b := range m.Content {
				if b.Type == "tool_result" {
					foundToolResult = true
				}
			}
		}
		if !foundToolResult {
			t.Errorf("tool_result not mapped: %+v", req.Messages)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("request-id", "req_011x")
		io.WriteString(w, anthropicSSE)
	}))
	defer srv.Close()

	a := New(Options{BaseURL: srv.URL, APIKey: "ak-test", Model: "claude-test", Client: srv.Client()})
	stream, err := a.CreateResponse(context.Background(), providers.Request{
		System: "be helpful",
		Messages: []providers.Message{
			{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "go"}}},
			{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{CallID: "toolu_1", Content: "clean"}}},
		},
		Tools: []providers.ToolDef{{Name: "git_status", InputSchema: []byte(`{"type":"object"}`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	if apiKey != "ak-test" || version != "2023-06-01" {
		t.Fatalf("headers wrong: %s %s", apiKey, version)
	}

	var deltas []string
	var msg *providers.Message
	var usage *providers.Usage
	started := false
	ctx := context.Background()
	for {
		ev, err := stream.Next(ctx)
		if err != nil {
			if err == providers.ErrStreamClosed {
				break
			}
			t.Fatalf("next: %v", err)
		}
		switch ev.Kind {
		case providers.EventMessageStart:
			if len(deltas) > 0 || ev.Message == nil || ev.Message.ID != "msg_01abc" || ev.Usage == nil || ev.Usage.InputTokens != 21 {
				t.Fatalf("message start: %+v %+v after %v", ev.Message, ev.Usage, deltas)
			}
			started = true
		case providers.EventDelta:
			deltas = append(deltas, ev.Delta)
		case providers.EventMessageComplete:
			msg, usage = ev.Message, ev.Usage
		}
	}
	if !started {
		t.Fatal("no message start")
	}
	if strings.Join(deltas, "") != "plan" {
		t.Fatalf("deltas = %v", deltas)
	}
	if msg == nil {
		t.Fatal("no completion")
	}
	uses := msg.ToolUses()
	if len(uses) != 1 || uses[0].Name != "git_status" || uses[0].CallID != "toolu_1" {
		t.Fatalf("tool uses: %+v", uses)
	}
	if string(uses[0].Input) != `{"repo":"sxh"}` {
		t.Fatalf("input json accumulation wrong: %s", uses[0].Input)
	}
	if usage == nil || usage.InputTokens != 21 || usage.OutputTokens != 13 {
		t.Fatalf("usage: %+v", usage)
	}
	// message_start's id and the request-id header (stream-json's
	// message.id and request_id).
	if msg.ID != "msg_01abc" || msg.RequestID != "req_011x" {
		t.Fatalf("ids: %q %q", msg.ID, msg.RequestID)
	}
	// message_start's usage, which Claude Code writes each assistant
	// message with (feature item_start_usage).
	if su := msg.StartUsage; su == nil || su.InputTokens != 21 || su.OutputTokens != 0 {
		t.Fatalf("start usage: %+v", su)
	}
}

func TestAnthropicErrorClassification(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		io.WriteString(w, `{"error":"key invalid"}`)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, Client: srv.Client()})
	_, err := a.CreateResponse(context.Background(), providers.Request{})
	pe, ok := providers.AsError(err)
	if !ok || pe.Kind != providers.ErrAuth || pe.Retryable {
		t.Fatalf("auth classification: %v", err)
	}
}

func TestAnthropicIdentity(t *testing.T) {
	a := New(Options{Model: "claude-x"})
	if a.Name() != "anthropic" || a.Models()[0] != "claude-x" {
		t.Fatal("identity")
	}
	_ = block{}
	_ = sseData{}
	_ = anthropicTool{}
}
