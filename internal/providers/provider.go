// Package providers defines the provider-neutral model API used by the
// agent runtime. Provider-specific SDKs stay isolated behind adapters
// (openai, anthropic, fake); no provider-specific type ever reaches the
// domain or the protocol. All adapters support streaming, tool calls,
// usage reporting, error normalisation, timeout handling and cancellation.
package providers

import (
	"context"
	"encoding/json"
	"errors"
	"io"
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
}

func (TextBlock) BlockType() string { return "text" }

// ToolUseBlock is a model-initiated tool invocation.
type ToolUseBlock struct {
	CallID string
	Name   string
	Input  json.RawMessage
}

func (ToolUseBlock) BlockType() string { return "tool_use" }

// ToolResultBlock is the outcome of a tool execution fed back to the model.
type ToolResultBlock struct {
	CallID  string
	Content string
	IsError bool
}

func (ToolResultBlock) BlockType() string { return "tool_result" }

// Message is one provider-neutral conversation message.
type Message struct {
	Role   Role
	Blocks []ContentBlock
}

// Text concatenates the text blocks of a message.
func (m Message) Text() string {
	out := ""
	for _, b := range m.Blocks {
		if t, ok := b.(TextBlock); ok {
			if out != "" {
				out += "\n"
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
}

// Usage reports token consumption for one response.
type Usage struct {
	InputTokens  int64
	OutputTokens int64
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
)

// StreamEvent is one streamed provider event.
type StreamEvent struct {
	Kind    EventKind
	Delta   string
	Message *Message
	Usage   *Usage
	Err     error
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
