package anthropic

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// streamInputs answers one request with the SSE and returns the inputs
// of the tool calls of the completed message, by call id.
func streamInputs(t *testing.T, sse string) map[string]string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, sse)
	}))
	defer srv.Close()
	a := New(Options{BaseURL: srv.URL, APIKey: "ak-test", Model: "claude-test", Client: srv.Client()})
	stream, err := a.CreateResponse(context.Background(), providers.Request{
		Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "go"}}}},
		Tools:    []providers.ToolDef{{Name: "Read", InputSchema: []byte(`{"type":"object"}`)}},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Close()
	out := map[string]string{}
	for {
		ev, err := stream.Next(context.Background())
		if err != nil {
			if err == providers.ErrStreamClosed {
				return out
			}
			t.Fatalf("next: %v", err)
		}
		if ev.Kind == providers.EventMessageComplete {
			for _, u := range ev.Message.ToolUses() {
				out[u.CallID] = string(u.Input)
			}
		}
	}
}

// Claude Code 2.1.352 (D352-25, #117301): "Tool calls failed with a
// missing parameter behind gateways that send a call's whole input at
// once instead of in pieces". The input content_block_start carries is
// the call's input when no input_json_delta follows; pieces, when they
// come, are the input (Anthropic's own streams start with {}).
func TestToolInputCarriedByContentBlockStart(t *testing.T) {
	const head = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"usage\":{\"input_tokens\":1}}}\n\n"
	const tail = "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"tool_use\"},\"usage\":{\"output_tokens\":1}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	start := func(idx, id, input string) string {
		return "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":" + idx +
			",\"content_block\":{\"type\":\"tool_use\",\"id\":\"" + id + "\",\"name\":\"Read\",\"input\":" + input + "}}\n\n"
	}
	delta := func(idx, piece string) string {
		return "event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":" + idx +
			",\"delta\":{\"type\":\"input_json_delta\",\"partial_json\":" + piece + "}}\n\n"
	}
	stop := func(idx string) string {
		return "event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":" + idx + "}\n\n"
	}
	got := streamInputs(t, head+
		// The whole input at the start, no piece.
		start("0", "whole", `{"file_path":"/a.txt","limit":3}`)+stop("0")+
		// Anthropic's shape: {} then pieces.
		start("1", "pieces", `{}`)+delta("1", `"{\"file_path\":"`)+delta("1", `"\"/b.txt\"}"`)+stop("1")+
		// Both: the pieces are the input.
		start("2", "both", `{"file_path":"/old.txt"}`)+delta("2", `"{\"file_path\":\"/c.txt\"}"`)+stop("2")+
		// The whole input as a JSON string.
		start("3", "text", `"{\"file_path\":\"/d.txt\"}"`)+stop("3")+
		// Nothing at all.
		start("4", "none", `null`)+stop("4")+
		tail)
	want := map[string]string{
		"whole":  `{"file_path":"/a.txt","limit":3}`,
		"pieces": `{"file_path":"/b.txt"}`,
		"both":   `{"file_path":"/c.txt"}`,
		"text":   `{"file_path":"/d.txt"}`,
		"none":   `{}`,
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("input of %s = %s, want %s", id, got[id], w)
		}
	}
}

// Claude Code 2.1.353's -p result of a reply of text, thinking, text is
// "Before.\n\nAfter."; two text blocks in a row are joined as they are
// and text before a final thinking block is kept (D352-16; probes of
// 2026-12-20).
func TestTextBlocksAroundThinking(t *testing.T) {
	const head = "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"msg_1\",\"usage\":{\"input_tokens\":1}}}\n\n"
	const tail = "event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n" +
		"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n"
	text := func(idx, s string) string {
		return "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":" + idx + ",\"content_block\":{\"type\":\"text\",\"text\":\"\"}}\n\n" +
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":" + idx + ",\"delta\":{\"type\":\"text_delta\",\"text\":\"" + s + "\"}}\n\n" +
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":" + idx + "}\n\n"
	}
	think := func(idx string) string {
		return "event: content_block_start\ndata: {\"type\":\"content_block_start\",\"index\":" + idx + ",\"content_block\":{\"type\":\"thinking\",\"thinking\":\"\"}}\n\n" +
			"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":" + idx + ",\"delta\":{\"type\":\"thinking_delta\",\"thinking\":\"hm\"}}\n\n" +
			"event: content_block_stop\ndata: {\"type\":\"content_block_stop\",\"index\":" + idx + "}\n\n"
	}
	for _, c := range []struct{ name, sse, want string }{
		{"text thinking text", text("0", "Before.") + think("1") + text("2", "After."), "Before.\n\nAfter."},
		{"two texts", text("0", "First block.") + text("1", "Second block."), "First block.Second block."},
		{"thinking last", text("0", "Answer.") + think("1"), "Answer."},
		{"thinking first", think("0") + text("1", "Answer."), "Answer."},
	} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = io.WriteString(w, head+c.sse+tail)
		}))
		a := New(Options{BaseURL: srv.URL, APIKey: "ak-test", Model: "claude-test", Client: srv.Client()})
		stream, err := a.CreateResponse(context.Background(), providers.Request{
			Messages: []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: "go"}}}},
		})
		if err != nil {
			t.Fatal(err)
		}
		got, deltas := "", ""
		for {
			ev, err := stream.Next(context.Background())
			if err != nil {
				break
			}
			switch ev.Kind {
			case providers.EventDelta:
				deltas += ev.Delta
			case providers.EventMessageComplete:
				for _, b := range ev.Message.Blocks {
					if tb, ok := b.(providers.TextBlock); ok {
						got += tb.Text
					}
				}
			}
		}
		stream.Close()
		srv.Close()
		if got != c.want || deltas != c.want {
			t.Errorf("%s: text %q, deltas %q, want %q", c.name, got, deltas, c.want)
		}
	}
}
