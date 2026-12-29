package providers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
)

// Role labels a message author.
type Role string

const (
	RoleUser      Role = "user"
	RoleAssistant Role = "assistant"
	RoleSystem    Role = "system"
	RoleTool      Role = "tool"
)

// ContentBlock is one typed chunk of a message.
type ContentBlock interface {
	BlockType() string
}

// TextBlock is plain text content.
type TextBlock struct {
	Text string
	// CacheBreakpoint ends a prompt cache breakpoint with this block. A
	// request with any such block places its message breakpoints itself:
	// the provider adds none (cache.go). Only the user messages of a
	// caller that lays out its own cache prefix set it.
	CacheBreakpoint bool
	// Apart marks a note of a mid-conversation system message that is
	// sent with this request only: the anthropic adapter sends it as a
	// block of its own after the message's text, and the message's
	// cache breakpoint stays on the text before it (Claude Code
	// 2.1.351's "First privately list what you need next; …" after
	// tool results, ccprompt.ParallelNudge).
	Apart bool
}

func (TextBlock) BlockType() string { return "text" }

// ImageBlock is an image of a user message (a pasted image): MediaType
// image/png, image/jpeg, image/gif or image/webp, Data base64.
type ImageBlock struct {
	MediaType string
	Data      string
}

func (ImageBlock) BlockType() string { return "image" }

// ToolUseBlock is a model-initiated tool invocation.
type ToolUseBlock struct {
	CallID string
	Name   string
	Input  json.RawMessage
	// CalledAs and CalledInput are the name and input the model used
	// when it called the tool by an older name (KillShell for
	// TaskStop): Name and Input are then the tool that runs. The
	// conversation sent back names the call as the model made it.
	CalledAs    string
	CalledInput json.RawMessage
}

func (ToolUseBlock) BlockType() string { return "tool_use" }

// ToolResultBlock is the outcome of a tool execution fed back to the model.
type ToolResultBlock struct {
	CallID  string
	Content string
	IsError bool
	// Parts, when set, is the result's content as blocks (text, image,
	// document), in order; Content is then its text. Adapters that
	// cannot put images in a tool result send them in a user message
	// right after the results (see the openai adapter).
	Parts []ResultPart
	// Notes are the reminders LegacyReminders added to the end of
	// Content, each after a blank line: a result that is sent as text
	// blocks has them as blocks of their own.
	Notes []string
}

// ResultPart is one content block of a tool result.
type ResultPart struct {
	// Type is "text", "image" or "document".
	Type string
	Text string
	// MediaType and Data (base64) describe an image (image/png, ...) or
	// a document (application/pdf).
	MediaType string
	Data      string
}

// HasMedia reports whether the result carries an image or a document.
func (b ToolResultBlock) HasMedia() bool {
	for _, p := range b.Parts {
		if p.Type != "text" {
			return true
		}
	}
	return false
}

// PartsText is the text of the result's text parts.
func (b ToolResultBlock) PartsText() string {
	var texts []string
	for _, p := range b.Parts {
		if p.Type == "text" && strings.TrimSpace(p.Text) != "" {
			texts = append(texts, p.Text)
		}
	}
	return strings.Join(texts, "\n")
}

// SendParts reports whether the parts are what the model gets and not
// Content alone: they carry media, or they say something else, as the
// text in the place of a picture that was removed or is damaged does.
func (b ToolResultBlock) SendParts() bool {
	if b.HasMedia() {
		return true
	}
	t := b.PartsText()
	return t != "" && t != b.Content
}

func (ToolResultBlock) BlockType() string { return "tool_result" }

// Stop reasons reported on assistant messages (Message.StopReason).
// Adapters map their native values onto these; an empty value means the
// provider did not report one.
const (
	StopEndTurn   = "end_turn"
	StopToolUse   = "tool_use"
	StopMaxTokens = "max_tokens"
	StopSequence  = "stop_sequence"
	StopRefusal   = "refusal"
)

// Message is one provider-neutral conversation message.
type Message struct {
	Role   Role
	Blocks []ContentBlock
	// Apart keeps a user message from joining the user message after
	// it on the wire: the first reminder of a prompt's "@" mentions,
	// which Claude Code 2.1.358 sends as a message of its own (live,
	// parity runs oddcli/at-file, oddcli2/at-two, at-dir, at-file-tui).
	Apart bool
	// StopReason is set on completed assistant messages (see the Stop*
	// constants); empty when the provider did not report one.
	StopReason string
	// ID is the provider's id of a completed assistant message (the
	// Messages API's msg_…, a chat completion's id), "" when unknown.
	// RequestID is the server's request id of the response (request-id
	// or x-request-id). Claude Code's stream-json carries both
	// (message.id, request_id).
	ID, RequestID string
	// StopDetails is the Messages API's stop_details of a response that
	// stopped with StopRefusal (ParseStopDetails), nil when none came.
	StopDetails json.RawMessage
	// StartUsage is the usage the response's first event reported
	// (Anthropic message_start: the input figures and the output tokens
	// so far, usually 1), nil when none was. Claude Code's stream-json
	// writes each assistant message with it, as streamed.
	StartUsage *Usage
	// Thinking holds the signed thinking blocks of a completed assistant
	// message, for replay with it on later requests (nil = none). The
	// session history stores them with the message, so they survive a
	// daemon restart, as Claude Code reads them back from its transcript
	// (knowledge 01:113, D346-21).
	Thinking *ThinkingReplay
	// ImagesRefusedBy is the model that refused the conversation's images
	// right after this message; ImagesLeftOutFor, on an assistant message,
	// the model whose request had its images left out (LeaveOutImages).
	// Neither is sent.
	ImagesRefusedBy, ImagesLeftOutFor string
}

// ThinkingReplay is the signed thinking of an assistant message: the
// provider's own wire blocks (Anthropic thinking and redacted_thinking,
// with their signatures) and the model that wrote them. A provider
// replays them only to that model.
type ThinkingReplay struct {
	Model  string            `json:"model"`
	Blocks []json.RawMessage `json:"blocks"`
}

// Text concatenates the text blocks of a message: on separate lines, or
// for a system message (one block per announcement) with
// SystemSeparator.
func (m Message) Text() string {
	out := ""
	sep := "\n"
	if m.Role == RoleSystem {
		sep = SystemSeparator
	}
	for _, b := range m.Blocks {
		if t, ok := b.(TextBlock); ok {
			if out != "" {
				out += sep
			}
			out += t.Text
		}
	}
	return out
}

// ToolUses lists the tool-call blocks of a message.
func (m Message) ToolUses() []ToolUseBlock {
	var out []ToolUseBlock
	for _, b := range m.Blocks {
		if t, ok := b.(ToolUseBlock); ok {
			out = append(out, t)
		}
	}
	return out
}

// ToolDef advertises one tool to the provider.
type ToolDef struct {
	Name        string
	Description string
	InputSchema json.RawMessage
	// Deferred: the tool is deferred behind ToolSearch and was loaded
	// (tools.Definition.Deferred). An MCP tool so marked does not count
	// as an inline MCP tool for the global cache scope.
	Deferred bool
}

// Request is a provider-neutral model request. Context assembly is the
// caller's job (internal/runtime/agent); providers never touch storage.
type Request struct {
	Model       string
	System      string
	Messages    []Message
	Tools       []ToolDef
	MaxTokens   int
	Temperature float64
	// Effort is the reasoning effort for this call: "" (provider
	// default) or one of EffortLevels (low|medium|high|xhigh|max).
	// Adapters map it to their native knob. The caller clears it for
	// models that take no effort (ModelInfo.SupportsEffort).
	Effort string
	// Thinking selects how reasoning is requested when Effort is set
	// (ThinkingAdaptive, ThinkingBudget or "" for the adapter default).
	// Only the Anthropic adapter distinguishes the modes.
	// ThinkingDisabled turns reasoning off whatever Effort says.
	Thinking string
	// ThinkingAlways asks for reasoning even when Effort is empty, as
	// Claude Code thinks by default on models that support it
	// (alwaysThinkingEnabled absent or true; adaptive models only).
	ThinkingAlways bool
	// ThinkingBudget overrides the reasoning token budget derived from
	// Effort in ThinkingBudget mode (0 = derive).
	ThinkingBudget int
	// Betas are extra Anthropic beta feature names for this call (Claude
	// Code's --betas): the Anthropic adapter adds them to the
	// anthropic-beta header; other adapters ignore them.
	Betas []string
	// ThinkingDisplay is the explicit display of thinking content:
	// "summarized" or "omitted" (Claude Code's --thinking-display), ""
	// when none was asked for. Only the Anthropic adapter sends a
	// display; it decides the default from Interactive and
	// ThinkingSummaries as Claude Code does (anthropic/betas.go).
	ThinkingDisplay string
	// ThinkingSummaries: the showThinkingSummaries setting is true.
	ThinkingSummaries bool
	// Interactive: the session is driven from the terminal UI (not
	// Claude Code's -p). The Anthropic adapter's thinking display and
	// betas follow it.
	Interactive bool
	// Subagent: the call belongs to a subagent, not to the main
	// conversation.
	Subagent bool
	// Helper: a one-prompt helper request of Claude Code's (the session
	// title, a name): the Anthropic adapter sends it as Claude Code
	// 2.1.351 sends a side query: without the claude-code beta, the
	// prompt as an array of blocks and an empty tools list (parity
	// harness plain.tui, 2026-12-17).
	Helper bool
	// ExtraGeoOnly: of CLAUDE_CODE_EXTRA_BODY the Anthropic adapter adds
	// inference_geo alone (a background session's status summary and
	// name; Claude Code 2.1.354, D354-135).
	ExtraGeoOnly bool
	// NonStreaming asks for the answer in one JSON response instead of a
	// stream (stream:false, max_tokens at most NonStreamingMaxTokens):
	// Claude Code's non-streaming fallback after a stream that failed
	// (Error.NonStreamingFallback). Adapters without it ignore it.
	NonStreaming bool
	// AutoMode: the session is in auto permission mode. Claude Code sends
	// dangerous-tool-use-2026-09-03 only then (parity harness, 2026-12-10).
	AutoMode bool
	// Simple: the session is in simple mode (--bare). Claude Code sends
	// neither the deferred tool placeholder nor the
	// mid-conversation-tool-changes beta then (2.1.354, live).
	Simple bool
	// NoToolSearch: tool search is switched off (ENABLE_TOOL_SEARCH=false).
	// Claude Code then sends neither the placeholder nor the
	// advanced-tool-use beta (2.1.354, live, zsys_nosearch).
	NoToolSearch bool
	// Compaction: the call summarizes the conversation (a compaction).
	// The Anthropic adapter adds Claude Code's fallback-credit beta.
	Compaction bool
	// Fork: the call is a side question (/btw), a fork of the main
	// conversation's request. The Anthropic adapter sends it as Claude
	// Code 2.1.353 does: the fallback-credit beta as for a compaction,
	// and in auto mode the safeguards field without the afk-mode beta.
	Fork bool
	// SystemBlocks cuts System into the blocks a provider with explicit
	// cache breakpoints sends (cache.go). It is used only when the blocks
	// add up to System; otherwise System is one block.
	SystemBlocks []SystemBlock
	// Cache is the request's prompt cache use (cache.go). The zero value
	// places no breakpoint. Adapters without explicit breakpoints ignore
	// it.
	Cache PromptCache
	// OutputSchema asks for a JSON answer that fits this JSON schema
	// (Claude Code's outputFormat {type: "json_schema"}): the Anthropic
	// adapter sends output_config.format with the structured-outputs
	// beta, the OpenAI-compatible one response_format.
	OutputSchema json.RawMessage
	// DeferredTools are the definitions of the tools deferred behind
	// ToolSearch that are not loaded (not in Tools). Claude Code 2.1.339
	// sends them inline, without ToolSearch, from the third attempt of a
	// blind heal on (the Anthropic adapter's blindHeal); other adapters
	// ignore them.
	DeferredTools []ToolDef
	// Metadata is what the Anthropic adapter writes into
	// metadata.user_id for a request that goes through an LLM gateway
	// (extrabody.go); nil sends none of sxh's own.
	Metadata *Metadata
	// Safeguards is the auto-mode context of the call (Claude Code's
	// classifier_context, a JSON object). The Anthropic adapter sends
	// it as `safeguards: [{type: "dangerous_tool_use",
	// classifier_context}]` with the afk-mode beta on a main
	// conversation call in auto mode; nil sends neither.
	Safeguards json.RawMessage
	// Speed is SpeedFast when the session is in fast mode (fastmode.go):
	// the Anthropic adapter sends "speed" with BetaFastMode, the
	// OpenAI-compatible one the priority service tier.
	Speed string
}

// BetaStructuredOutputs is the Anthropic beta of OutputSchema.
const BetaStructuredOutputs = "structured-outputs-2025-12-15"

// ThinkingOmitted asks for reasoning without its summary text.
const ThinkingOmitted = "omitted"

// ThinkingUpdates is the display of a headless session whose output
// shows thinking (Claude Code 2.1.339's -p --output-format stream-json):
// thinking.display "updates" with the thinking-display-updates beta.
const ThinkingUpdates = "updates"

// Usage reports token consumption for one response. Cache figures are
// zero when the provider does not report them.
//
// The three input figures are disjoint (Anthropic semantics) on every
// adapter: the total prompt size is
// InputTokens + CacheReadTokens + CacheWriteTokens. Adapters whose wire
// format reports a total that includes cached tokens (OpenAI-compatible
// prompt_tokens) subtract the cached part from InputTokens.
type Usage struct {
	// InputTokens counts uncached prompt tokens (neither read from nor
	// written to the prompt cache).
	InputTokens int64
	// OutputTokens counts generated tokens, reasoning included.
	OutputTokens int64
	// CacheReadTokens counts prompt tokens served from the provider's
	// prompt cache (Anthropic cache_read_input_tokens, OpenAI-compatible
	// prompt_tokens_details.cached_tokens or DeepSeek-style
	// prompt_cache_hit_tokens).
	CacheReadTokens int64
	// CacheWriteTokens counts prompt tokens written to the prompt cache
	// (Anthropic cache_creation_input_tokens).
	CacheWriteTokens int64
	// CacheWrite1hTokens is the part of CacheWriteTokens written with the
	// one-hour lifetime (Anthropic cache_creation.ephemeral_1h_input_tokens),
	// which costs twice the input price instead of 1.25 times.
	CacheWrite1hTokens int64
	// WebSearchRequests counts the web searches the provider ran for
	// the request (Anthropic usage.server_tool_use.web_search_requests):
	// Claude Code's modelUsage.webSearchRequests.
	WebSearchRequests int64
}

// IsZero reports whether no figure was reported at all.
func (u Usage) IsZero() bool {
	return u.InputTokens == 0 && u.OutputTokens == 0 && u.CacheReadTokens == 0 && u.CacheWriteTokens == 0
}

// EventKind enumerates stream event kinds.
type EventKind int

const (
	// EventDelta carries a text delta.
	EventDelta EventKind = iota
	// EventMessageComplete carries the final assembled message and usage.
	EventMessageComplete
	// EventError carries a normalised provider failure.
	EventError
	// EventReasoningDelta carries a reasoning ("thinking") text delta in
	// StreamEvent.Delta. Reasoning is never part of the answer text.
	EventReasoningDelta
	// EventToolUseStart reports that the model started a tool call, as
	// soon as its id and name are known and before its arguments are
	// complete (StreamEvent.CallID, StreamEvent.ToolName). It is
	// advisory: the authoritative calls are the ToolUseBlocks of the
	// EventMessageComplete message. Consumers may ignore it.
	EventToolUseStart
	// EventMessageStart reports the response's first event (Anthropic
	// message_start): StreamEvent.Message carries its ID, StreamEvent.Usage
	// the usage it reported. Advisory; consumers may ignore it.
	EventMessageStart
)

// StreamEvent is one streamed provider event.
type StreamEvent struct {
	Kind EventKind
	// Delta is the text of EventDelta and EventReasoningDelta events.
	Delta string
	// CallID and ToolName are set on EventToolUseStart.
	CallID   string
	ToolName string
	Message  *Message
	Usage    *Usage
	Err      error
}

// ErrStreamClosed is returned by Next after the stream is exhausted or
// closed. Callers treat it like io.EOF.
var ErrStreamClosed = errors.New("providers: stream closed")

// Stream is one model response stream. Next returns ErrStreamClosed after
// the final event; Close is idempotent and must release all resources.
type Stream interface {
	Next(ctx context.Context) (StreamEvent, error)
	Close() error
}

// Provider is the replaceable model backend interface. Adapters must be
// safe for concurrent use.
type Provider interface {
	Name() string
	Models() []string
	CreateResponse(ctx context.Context, req Request) (Stream, error)
}

// Compile-time check that ErrStreamClosed behaves like an EOF marker.
var _ = io.EOF
