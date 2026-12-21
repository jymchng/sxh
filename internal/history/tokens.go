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

// EstimateText estimates the token count of s the way Claude Code 2.1.353
// does when the provider gave no count (see tokens_estimate.go): by
// character class and run, so code, upper case, line ends, punctuation
// and non-Latin text count for more than plain words. It is an estimate:
// callers must label numbers derived from it as estimated and prefer
// provider-reported usage when available.
func EstimateText(s string) int64 {
	return estimateWith(&estimateNew, s)
}

// EstimateTextModel is EstimateText for a named model: the Claude models
// before Opus 4.7 split text into fewer tokens, and Claude Code keeps a
// second set of weights for them.
func EstimateTextModel(model, s string) int64 {
	if olderTokenizer(model) {
		return estimateWith(&estimateOld, s)
	}
	return estimateWith(&estimateNew, s)
}

// imageTokens estimates an image block: Claude bills about
// width*height/750 tokens, at most about 1600 for an image within its
// size limits.
const imageTokens = 1600

// EstimateMessage estimates one provider message.
func EstimateMessage(m providers.Message) int64 {
	return estimateMessage(&estimateNew, m)
}

func estimateMessage(t *estimateTable, m providers.Message) int64 {
	n := int64(perMessageOverhead)
	for _, b := range m.Blocks {
		switch v := b.(type) {
		case providers.TextBlock:
			n += estimateWith(t, v.Text)
		case providers.ImageBlock:
			n += imageTokens
		case providers.ToolUseBlock:
			n += estimateWith(t, v.Name) + estimateWith(t, string(v.Input)) + perMessageOverhead
		case providers.ToolResultBlock:
			n += estimateWith(t, v.Content) + perMessageOverhead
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
	return estimateTools(&estimateNew, defs)
}

func estimateTools(t *estimateTable, defs []providers.ToolDef) int64 {
	var n int64
	for _, d := range defs {
		n += estimateWith(t, d.Name) + estimateWith(t, d.Description) + estimateWith(t, string(d.InputSchema)) + perMessageOverhead
	}
	return n
}

// EstimateRequest estimates a whole request (system prompt, tool
// definitions, messages) with the weights of its model
// (EstimateTextModel).
func EstimateRequest(req *providers.Request) int64 {
	if req == nil {
		return 0
	}
	t := &estimateNew
	if olderTokenizer(req.Model) {
		t = &estimateOld
	}
	n := estimateWith(t, req.System) + estimateTools(t, req.Tools)
	for _, m := range req.Messages {
		n += estimateMessage(t, m)
	}
	return n
}

// Breakdown splits a context estimate by origin. Every figure is an
// estimate (EstimateText). The fields from MCPTools on are Claude
// Code's /context categories (feature context_categories): Tools counts
// the built-in tools only and Messages excludes the notices counted as
// Skills, CustomAgents and MCPInstructions. The two deferred figures are
// tool definitions that are not loaded: they are not part of the total.
type Breakdown struct {
	System            int64 `json:"system"`
	Instructions      int64 `json:"instructions"`
	Tools             int64 `json:"tools"`
	Messages          int64 `json:"messages"`
	CompactionSummary int64 `json:"compaction_summary"`
	Memory            int64 `json:"memory"`

	MCPTools            int64 `json:"mcp_tools"`
	MCPInstructions     int64 `json:"mcp_instructions"`
	CustomAgents        int64 `json:"custom_agents"`
	Skills              int64 `json:"skills"`
	MCPToolsDeferred    int64 `json:"mcp_tools_deferred"`
	SystemToolsDeferred int64 `json:"system_tools_deferred"`
}

// Total sums the breakdown (the deferred figures are not in it).
func (b Breakdown) Total() int64 {
	return b.System + b.Instructions + b.Tools + b.Messages + b.CompactionSummary + b.Memory +
		b.MCPTools + b.MCPInstructions + b.CustomAgents + b.Skills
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
