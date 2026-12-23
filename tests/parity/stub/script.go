// Package stub is a recording stand-in for Anthropic's Messages API,
// used by the side-by-side parity harness (docs/cc-parity/harness-report.md).
//
// It serves POST /v1/messages (streaming and not), POST
// /v1/messages/count_tokens and GET /v1/models on a local address,
// records every request it receives (headers with secrets masked) as
// JSON lines, and answers /v1/messages from a Script: text, thinking,
// tool calls, or an API error. Both Claude Code and sxh are pointed at
// it with ANTHROPIC_BASE_URL, so the same scenario drives both.
package stub

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// Script decides the answers. Rules are tried in order; the first rule
// whose Match accepts the request and whose Times is not used up
// answers. Without a matching rule the Default reply answers (a short
// text when Default is empty).
type Script struct {
	Rules   []Rule `json:"rules"`
	Default *Reply `json:"default,omitempty"`
	// CountTokensStatus, when 400 or more, fails POST
	// /v1/messages/count_tokens with that status (an endpoint without
	// token counting); otherwise it answers 1000 + body bytes / 4.
	CountTokensStatus int `json:"count_tokens_status,omitempty"`
}

// Rule is one scripted answer.
type Rule struct {
	Name  string `json:"name"`
	Match Match  `json:"match"`
	// Times limits how often the rule answers (0: no limit). An error
	// rule with Times 2 fails twice and then lets the next rule answer,
	// which is how retries are observed.
	Times int   `json:"times,omitempty"`
	Reply Reply `json:"reply"`
}

// Match selects requests. Empty fields match anything.
type Match struct {
	// Prompt is a substring of the text of the first user message.
	Prompt string `json:"prompt,omitempty"`
	// Last is a substring of the text of the last user message (its
	// text blocks and tool results).
	Last string `json:"last,omitempty"`
	// NotLast excludes requests whose last user message contains it.
	NotLast string `json:"not_last,omitempty"`
	// Step is the number of assistant messages already in the request
	// (0: the first call of a turn). -1 or absent: any.
	Step *int `json:"step,omitempty"`
	// Tools: true matches requests that carry tools, false those that
	// carry none.
	Tools *bool `json:"tools,omitempty"`
	// Model and System are substrings of the model id and of the
	// system prompt's text.
	Model  string `json:"model,omitempty"`
	System string `json:"system,omitempty"`
	// Stream: true matches streaming requests only, false the others.
	Stream *bool `json:"stream,omitempty"`
}

// Reply is a Messages API answer: content blocks, or an error.
type Reply struct {
	Content []Block `json:"content,omitempty"`
	// StopReason defaults to tool_use when the content has a tool call,
	// end_turn otherwise.
	StopReason string `json:"stop_reason,omitempty"`
	// StopDetails is sent beside the stop reason: what the API says of a
	// "refusal", for example {"type":"refusal","category":"cyber",
	// "explanation":"..."}.
	StopDetails json.RawMessage `json:"stop_details,omitempty"`
	// Status, when 400 or more, answers with Claude's error body
	// {"type":"error","error":{"type":ErrorType,"message":Message}}.
	Status    int    `json:"status,omitempty"`
	ErrorType string `json:"error_type,omitempty"`
	Message   string `json:"message,omitempty"`
	// StreamError sends the error as an SSE "error" event after
	// message_start (an overload in the middle of a stream).
	StreamError bool `json:"stream_error,omitempty"`
	// Headers are added to the response (retry-after, ...).
	Headers map[string]string `json:"headers,omitempty"`
	// InputTokens and OutputTokens fill the usage (defaults 100, 10).
	InputTokens  int `json:"input_tokens,omitempty"`
	OutputTokens int `json:"output_tokens,omitempty"`
	// DelayMS holds the answer this long before it is sent (a slow
	// subagent, so the screen shows what happens while it runs).
	DelayMS int `json:"delay_ms,omitempty"`
	// ChunkDelayMS streams text blocks in pieces of ChunkChars bytes
	// (default 40) with this pause between them, so the screen shows an
	// answer while it streams.
	ChunkDelayMS int `json:"chunk_delay_ms,omitempty"`
	ChunkChars   int `json:"chunk_chars,omitempty"`
	// SafeguardResults is sent as the response's safeguard_results (in
	// the message_delta of a stream): the verdicts of Claude Code's
	// server-side auto mode check, which the request asks for with its
	// safeguards field, for example
	// [{"type":"dangerous_tool_use","status":{"type":"available","tool_uses":
	// {"toolu_1":{"type":"evaluated","outcome":"flagged","reason":"..."}}}}]
	// (format read from Claude Code 2.1.337's source).
	SafeguardResults json.RawMessage `json:"safeguard_results,omitempty"`
}

// Block is one content block of a reply.
type Block struct {
	Type string `json:"type"` // text, thinking, tool_use
	Text string `json:"text,omitempty"`
	// Thinking text of a thinking block.
	Thinking string `json:"thinking,omitempty"`
	// Tool call: Name and Input; ID defaults to toolu_stub_<n>. A
	// "{{expression}}" in Input is taken from the request (foundRE).
	ID    string          `json:"id,omitempty"`
	Name  string          `json:"name,omitempty"`
	Input json.RawMessage `json:"input,omitempty"`
	// Repeat repeats Text this many times (long outputs).
	Repeat int `json:"repeat,omitempty"`
}

// LoadScript reads a script file.
func LoadScript(path string) (*Script, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	return ParseScript(b)
}

// ParseScript parses a script document.
func ParseScript(b []byte) (*Script, error) {
	var s Script
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return nil, fmt.Errorf("script: %w", err)
	}
	return &s, nil
}

// Errors of the Messages API, as Anthropic sends them.
var knownErrors = map[int]struct{ typ, msg string }{
	400: {"invalid_request_error", "Your credit balance is too low to access the Anthropic API. Please go to Plans & Billing to upgrade or purchase credits."},
	401: {"authentication_error", "invalid x-api-key"},
	403: {"permission_error", "Your API key does not have permission to use the specified resource."},
	404: {"not_found_error", "model: not-a-model"},
	413: {"request_too_large", "Request exceeds the maximum allowed number of bytes."},
	429: {"rate_limit_error", "Number of request tokens has exceeded your per-minute rate limit (https://docs.claude.com/en/api/rate-limits); see the response headers for current usage. Please reduce the prompt length or the maximum tokens requested, or try again later. You may also contact sales at https://www.anthropic.com/contact-sales to discuss your options for a rate limit increase."},
	500: {"api_error", "Internal server error"},
	529: {"overloaded_error", "Overloaded"},
}

// errorBody returns the error type and message of an error reply.
func (r Reply) errorBody() (string, string) {
	typ, msg := r.ErrorType, r.Message
	if k, ok := knownErrors[r.Status]; ok {
		if typ == "" {
			typ = k.typ
		}
		if msg == "" {
			msg = k.msg
		}
	}
	if typ == "" {
		typ = "api_error"
	}
	if msg == "" {
		msg = "error"
	}
	return typ, msg
}
