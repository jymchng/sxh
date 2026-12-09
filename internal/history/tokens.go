// Package history holds the pure logic behind sxh's conversation history
// features: context accounting and compaction views, summarisation
// requests, transcript export, file pre-image snapshots with conflict-aware
// restore, rewind checkpoints, per-turn change listings and the replayable
// tail of live tool output. It performs no session-level orchestration:
// the application layer drives it and commits the durable state.
package history

import (
	"github.com/sxh-io/sxh/internal/providers"
)

// perMessageOverhead approximates the framing tokens of one message.
const perMessageOverhead = 4

// EstimateText estimates the token count of s with the usual 4 bytes per
// token rule. It is an estimate: callers must label numbers derived from
// it as estimated and prefer provider-reported usage when available.
func EstimateText(s string) int64 {
	if s == "" {
		return 0
	}
	return int64(len(s)+3) / 4
}

// imageTokens estimates an image block: Claude bills about
// width*height/750 tokens, at most about 1600 for an image within its
// size limits.
const imageTokens = 1600

// EstimateMessage estimates one provider message.
func EstimateMessage(m providers.Message) int64 {
	n := int64(perMessageOverhead)
	for _, b := range m.Blocks {
		switch v := b.(type) {
		case providers.TextBlock:
			n += EstimateText(v.Text)
		case providers.ImageBlock:
			n += imageTokens
		case providers.ToolUseBlock:
			n += EstimateText(v.Name) + EstimateText(string(v.Input)) + perMessageOverhead
		case providers.ToolResultBlock:
			n += EstimateText(v.Content) + perMessageOverhead
			for _, p := range v.Parts {
				switch p.Type {
				case "image":
					n += imageTokens
				case "document":
					// A PDF costs about its text and a picture per page;
					// its size is the only measure at hand.
					n += int64(len(p.Data)) / 50
				}
			}
		}
	}
	return n
}

// EstimateMessages estimates a message list.
func EstimateMessages(msgs []providers.Message) int64 {
	var n int64
	for _, m := range msgs {
		n += EstimateMessage(m)
	}
	return n
}

// EstimateTools estimates the tool definitions sent with a request.
func EstimateTools(defs []providers.ToolDef) int64 {
	var n int64
	for _, d := range defs {
		n += EstimateText(d.Name) + EstimateText(d.Description) + EstimateText(string(d.InputSchema)) + perMessageOverhead
	}
	return n
}

// Breakdown splits a context estimate by origin. Every figure is an
// estimate (4 bytes per token).
type Breakdown struct {
	System            int64 `json:"system"`
	Instructions      int64 `json:"instructions"`
	Tools             int64 `json:"tools"`
	Messages          int64 `json:"messages"`
	CompactionSummary int64 `json:"compaction_summary"`
	Memory            int64 `json:"memory"`
}

// Total sums the breakdown.
func (b Breakdown) Total() int64 {
	return b.System + b.Instructions + b.Tools + b.Messages + b.CompactionSummary + b.Memory
}

// ShouldCompact reports whether tokens crossed ratio of the context
// window. A non-positive window or ratio disables the check.
func ShouldCompact(tokens, window int64, ratio float64) bool {
	if window <= 0 || ratio <= 0 || tokens <= 0 {
		return false
	}
	return float64(tokens) >= float64(window)*ratio
}

// Threshold returns the token count at which auto-compaction triggers
// (0 when disabled).
func Threshold(window int64, ratio float64) int64 {
	if window <= 0 || ratio <= 0 {
		return 0
	}
	return int64(float64(window) * ratio)
}
