// Package conversation defines the typed conversation items that make up
// a session's history: user and assistant messages, tool calls and results,
// system messages and provider-dependent reasoning metadata. Streaming
// deltas are deliberately absent from this model: they are ephemeral
// signals (see internal/domain/event) and only completed logical messages
// become durable items.
package conversation

import (
	"encoding/json"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
)

// ItemType enumerates the supported conversation item kinds. Provider
// adapters map their native message structures onto these types; the
// domain never assumes all providers expose identical structures.
type ItemType string

const (
	UserMessage      ItemType = "user_message"
	AssistantMessage ItemType = "assistant_message"
	ToolCall         ItemType = "tool_call"
	ToolResult       ItemType = "tool_result"
	System           ItemType = "system"
	Reasoning        ItemType = "reasoning"
)

// Item types reserved for later workstreams (Phase 0 pre-registration so
// item.go never has to be edited again). Their content shapes are owned
// by the workstream that produces them; the agent loop skips them unless
// an ItemMapper is registered (internal/runtime/agent Hooks.ItemMappers).
const (
	UserShell      ItemType = "user_shell"      // user "!" command: {command, output, exit_code}
	Question       ItemType = "question"        // ask_user_question interaction
	Plan           ItemType = "plan"            // exit_plan_mode interaction
	TodoList       ItemType = "todo_list"       // full todo snapshot
	Compaction     ItemType = "compaction"      // {summary, through_seq, ...}
	InboundMessage ItemType = "inbound_message" // inter-session message delivery
	Subagent       ItemType = "subagent"        // child session reference/result
	Steer          ItemType = "steer"           // input injected into a running turn
	Context        ItemType = "context"         // extra model context for a turn: {text, source}
)

var (
	typesMu sync.RWMutex
	types   = map[ItemType]bool{
		UserMessage: true, AssistantMessage: true, ToolCall: true, ToolResult: true,
		System: true, Reasoning: true,
		UserShell: true, Question: true, Plan: true, TodoList: true,
		Compaction: true, InboundMessage: true, Subagent: true, Steer: true,
		Context: true,
	}
)

// RegisterItemType declares an additional item type as valid. Call it from
// an init() of the package that owns the type.
func RegisterItemType(t ItemType) {
	if t == "" {
		return
	}
	typesMu.Lock()
	defer typesMu.Unlock()
	types[t] = true
}

// KnownType reports whether t is a registered item type.
func KnownType(t ItemType) bool {
	typesMu.RLock()
	defer typesMu.RUnlock()
	return types[t]
}

// Types lists the registered item types, sorted.
func Types() []ItemType {
	typesMu.RLock()
	defer typesMu.RUnlock()
	out := make([]ItemType, 0, len(types))
	for t := range types {
		out = append(out, t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}

// Item is one durable conversation entry.
type Item struct {
	ID        string
	SessionID string
	TurnID    string
	Type      ItemType
	Content   json.RawMessage
	Seq       int64
	CreatedAt time.Time
}

// New creates an item of the given type. Content must be valid JSON.
func New(sessionID, turnID string, typ ItemType, content json.RawMessage) (*Item, error) {
	if !json.Valid(content) {
		return nil, fmt.Errorf("conversation: content for %s item must be valid JSON", typ)
	}
	return &Item{
		ID:        domain.NewItemID(),
		SessionID: sessionID,
		TurnID:    turnID,
		Type:      typ,
		Content:   content,
		CreatedAt: time.Now().UTC(),
	}, nil
}

// NewContext stores extra model context attached to a turn (for example
// turn-start hook output). The agent loop appends its text to the
// preceding user message.
func NewContext(sessionID, turnID, text, source string) (*Item, error) {
	return New(sessionID, turnID, Context, mustJSON(map[string]string{"text": text, "source": source}))
}

// NewUserMessage stores a plain user text message.
func NewUserMessage(sessionID, turnID, text string) (*Item, error) {
	return New(sessionID, turnID, UserMessage, mustJSON(map[string]string{"text": text}))
}

// NewAssistantMessage stores assistant text output.
func NewAssistantMessage(sessionID, turnID, text string) (*Item, error) {
	return New(sessionID, turnID, AssistantMessage, mustJSON(map[string]string{"text": text}))
}

// NewToolCall stores a model-initiated tool invocation.
func NewToolCall(sessionID, turnID, callID, name string, args json.RawMessage) (*Item, error) {
	return New(sessionID, turnID, ToolCall, mustJSON(map[string]any{
		"call_id": callID, "name": name, "arguments": args,
	}))
}

// NewToolResult stores the outcome of a tool execution.
func NewToolResult(sessionID, turnID, callID string, output json.RawMessage, isError bool) (*Item, error) {
	return New(sessionID, turnID, ToolResult, mustJSON(map[string]any{
		"call_id": callID, "output": output, "is_error": isError,
	}))
}

// NewSystem stores a system-level message.
func NewSystem(sessionID, turnID, text string) (*Item, error) {
	return New(sessionID, turnID, System, mustJSON(map[string]string{"text": text}))
}

// NewReasoning stores provider reasoning metadata, subject to provider
// capability and disclosure policy.
func NewReasoning(sessionID, turnID, summary string) (*Item, error) {
	return New(sessionID, turnID, Reasoning, mustJSON(map[string]string{"summary": summary}))
}

// Validate checks identifiers and content.
func (i *Item) Validate() error {
	if err := domain.ValidID(domain.PrefixItem, i.ID); err != nil {
		return err
	}
	if err := domain.ValidID(domain.PrefixSession, i.SessionID); err != nil {
		return err
	}
	if !KnownType(i.Type) {
		return fmt.Errorf("conversation: unknown item type %q", i.Type)
	}
	if !json.Valid(i.Content) {
		return fmt.Errorf("conversation: item content must be valid JSON")
	}
	return nil
}

// Decode maps item content onto a typed destination.
func (i *Item) Decode(dst any) error { return json.Unmarshal(i.Content, dst) }

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("conversation: marshal: %v", err))
	}
	return b
}
