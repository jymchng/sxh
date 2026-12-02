package client

import (
	"context"
	"encoding/base64"
	"fmt"
)

// Turn control and streaming helpers (docs/protocol/turns.md).

// SteerResult is the turn.steer result. Outcome is "pending" (injected at
// the turn's next tool round) or "queued" (the turn was no longer active:
// the input became the queued turn QueuedTurnID).
type SteerResult struct {
	InputID      string `json:"input_id"`
	SessionID    string `json:"session_id"`
	TurnID       string `json:"turn_id"`
	Outcome      string `json:"outcome"`
	QueuedTurnID string `json:"queued_turn_id,omitempty"`
}

// TurnSteer sends input to a running turn ("send now"). Requires a
// controller attachment.
func (c *Client) TurnSteer(ctx context.Context, sessionID, turnID, input, idempotencyKey string) (*SteerResult, error) {
	var out SteerResult
	params := map[string]any{"session_id": sessionID, "turn_id": turnID, "input": input}
	if idempotencyKey != "" {
		params["idempotency_key"] = idempotencyKey
	}
	if err := c.Do(ctx, "turn.steer", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ToolOutputTail is the replayable end of a tool call's live output.
// Streams maps each stream to the offset just past its last chunk:
// skip later tool.output events of that stream with a smaller offset.
type ToolOutputTail struct {
	CallID  string           `json:"call_id"`
	TurnID  string           `json:"turn_id"`
	Tool    string           `json:"tool"`
	Data    string           `json:"data"`
	Offset  int64            `json:"offset"`
	Total   int64            `json:"total"`
	Done    bool             `json:"done"`
	Streams map[string]int64 `json:"streams,omitempty"`
}

// ToolOutputTailGet returns the live output tail of a tool call.
func (c *Client) ToolOutputTailGet(ctx context.Context, sessionID, callID string) (*ToolOutputTail, error) {
	var out ToolOutputTail
	if err := c.Do(ctx, "tool.output_tail", map[string]any{"session_id": sessionID, "call_id": callID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ArtifactPage is one artifact.get page. Use Bytes to decode Data.
type ArtifactPage struct {
	ArtifactID  string `json:"artifact_id"`
	SessionID   string `json:"session_id"`
	ContentType string `json:"content_type"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
	Offset      int64  `json:"offset"`
	Length      int64  `json:"length"`
	Encoding    string `json:"encoding"` // text | base64
	Data        string `json:"data"`
	EOF         bool   `json:"eof"`
}

// Bytes decodes the page data.
func (p *ArtifactPage) Bytes() ([]byte, error) {
	if p.Encoding == "base64" {
		return base64.StdEncoding.DecodeString(p.Data)
	}
	return []byte(p.Data), nil
}

// ArtifactGet reads one page of an artifact (maxBytes 0 = server default).
func (c *Client) ArtifactGet(ctx context.Context, artifactID string, offset, maxBytes int64) (*ArtifactPage, error) {
	params := map[string]any{"artifact_id": artifactID, "offset": offset}
	if maxBytes > 0 {
		params["max_bytes"] = maxBytes
	}
	var out ArtifactPage
	if err := c.Do(ctx, "artifact.get", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ArtifactReadAll pages through a whole artifact.
func (c *Client) ArtifactReadAll(ctx context.Context, artifactID string) ([]byte, error) {
	var out []byte
	var offset int64
	for {
		page, err := c.ArtifactGet(ctx, artifactID, offset, 0)
		if err != nil {
			return nil, err
		}
		b, err := page.Bytes()
		if err != nil {
			return nil, err
		}
		out = append(out, b...)
		if page.EOF {
			return out, nil
		}
		if page.Length <= 0 {
			return nil, fmt.Errorf("client: artifact %s: empty page before EOF", artifactID)
		}
		offset += page.Length
	}
}
