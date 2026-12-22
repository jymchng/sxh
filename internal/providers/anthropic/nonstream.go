package anthropic

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// Claude Code 2.1.353's non-streaming fallback (probes of 2026-12-21,
// docs/cc-parity/captures/cc-2.1.353/nonstreaming-fallback): when a
// response stream fails after the request was accepted (an error event,
// a broken connection), or a stream is refused with a 404, the same
// request goes again with "stream": false and max_tokens at most 64000.
// The adapter reads that answer, one JSON message, as the stream it
// would have been (messageEvents), so the rest of sxh sees one kind of
// response.

// messageEvents writes a Messages API response (a JSON message) as the
// server-sent events of the same answer streamed: message_start with
// its usage, each content block whole (a tool call's input in its
// content_block_start, text and thinking in one delta each),
// message_delta with the stop reason and usage, message_stop.
func messageEvents(raw []byte) ([]byte, error) {
	var m struct {
		ID           string            `json:"id"`
		Type         string            `json:"type"`
		Role         string            `json:"role"`
		Model        string            `json:"model"`
		Content      []json.RawMessage `json:"content"`
		StopReason   *string           `json:"stop_reason"`
		StopDetails  json.RawMessage   `json:"stop_details"`
		StopSequence *string           `json:"stop_sequence"`
		Usage        json.RawMessage   `json:"usage"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, fmt.Errorf("non-streaming response: %w", err)
	}
	if m.Type == "error" {
		return nil, fmt.Errorf("non-streaming response: %s", bytes.TrimSpace(raw))
	}
	var buf bytes.Buffer
	send := func(event string, data any) {
		b, _ := json.Marshal(data)
		fmt.Fprintf(&buf, "event: %s\ndata: %s\n\n", event, b)
	}
	usage := m.Usage
	if len(usage) == 0 {
		usage = json.RawMessage("null")
	}
	send("message_start", map[string]any{"type": "message_start", "message": map[string]any{
		"id": m.ID, "type": "message", "role": "assistant", "model": m.Model, "content": []any{},
		"stop_reason": nil, "stop_sequence": nil, "usage": usage,
	}})
	for i, c := range m.Content {
		var b struct {
			Type      string `json:"type"`
			Text      string `json:"text"`
			Thinking  string `json:"thinking"`
			Signature string `json:"signature"`
		}
		if err := json.Unmarshal(c, &b); err != nil {
			return nil, fmt.Errorf("non-streaming response: block %d: %w", i, err)
		}
		switch b.Type {
		case "text":
			send("content_block_start", map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{"type": "text", "text": ""}})
			if b.Text != "" {
				send("content_block_delta", map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "text_delta", "text": b.Text}})
			}
		case "thinking":
			send("content_block_start", map[string]any{"type": "content_block_start", "index": i, "content_block": map[string]any{"type": "thinking", "thinking": "", "signature": ""}})
			if b.Thinking != "" {
				send("content_block_delta", map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "thinking_delta", "thinking": b.Thinking}})
			}
			if b.Signature != "" {
				send("content_block_delta", map[string]any{"type": "content_block_delta", "index": i, "delta": map[string]any{"type": "signature_delta", "signature": b.Signature}})
			}
		default:
			// tool_use (its whole input in content_block_start, which
			// the stream reader takes as the call's input),
			// redacted_thinking and the server tools' blocks as they
			// are.
			send("content_block_start", map[string]any{"type": "content_block_start", "index": i, "content_block": c})
		}
		send("content_block_stop", map[string]any{"type": "content_block_stop", "index": i})
	}
	send("message_delta", map[string]any{"type": "message_delta",
		"delta": map[string]any{"stop_reason": m.StopReason, "stop_sequence": m.StopSequence, "stop_details": m.StopDetails}, "usage": usage})
	send("message_stop", map[string]any{"type": "message_stop"})
	return buf.Bytes(), nil
}
