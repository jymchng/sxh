package agent

import (
	"context"
	"encoding/json"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/tools"
)

// ModelSettings selects the provider, model and prompt for one model call.
type ModelSettings struct {
	// Provider serves the call; nil keeps the loop's constructor provider.
	Provider providers.Provider
	// ProviderName labels events; empty keeps the constructor name (or
	// Provider.Name() when Provider is set).
	ProviderName string
	// Model is sent as providers.Request.Model ("" = adapter default).
	Model string
	// System is the session/user part of the system prompt; the loop
	// still appends its base instructions and ContextBuilder sections.
	System string
	// Effort is sent as providers.Request.Effort.
	Effort string
}

// Resolver returns the settings for the next model call. The loop calls it
// exactly once before every model call (retries of the same call reuse the
// result), so a session.configure change applies from the next model
// call. When Config.Resolve is set its Model, System and Effort replace
// the TurnRequest values entirely (empty means empty, not "keep").
type Resolver func(ctx context.Context) (ModelSettings, error)

// TurnInfo identifies the turn and iteration a hook runs for.
type TurnInfo struct {
	SessionID     string
	TurnID        string
	WorkspacePath string
	// Iteration is the 1-based model-call number within the turn.
	Iteration    int
	ProviderName string
	Model        string
}

// ContextBuilder contributes a section appended to the system prompt of
// every model call ("" contributes nothing). An error aborts the turn.
type ContextBuilder func(ctx context.Context, info TurnInfo) (string, error)

// CallState is the mutable state of one model call. BeforeModelCall hooks
// may rewrite Request (messages, tools, system, model, effort, ...).
type CallState struct {
	TurnInfo
	Provider providers.Provider
	Request  *providers.Request
}

// ModelResult describes a completed model call.
type ModelResult struct {
	// ItemID is the pre-allocated id of the assistant item; message.delta
	// and agent.thinking events of this call carry it, and the persisted
	// assistant_message item (when the response has text) uses it.
	ItemID string
	// Message is the completed response. AfterModelCall hooks may modify
	// it before it is persisted and its tool calls are executed.
	Message    providers.Message
	Reasoning  string // concatenated reasoning deltas (not persisted)
	Usage      *providers.Usage
	StopReason string
	Duration   time.Duration // the successful attempt, request to stream end
	Attempts   int
}

// ToolCallInfo describes one tool call. BeforeToolCall hooks may rewrite
// Input (the rewritten input is what executes; the persisted tool_call
// item keeps the model's original arguments).
type ToolCallInfo struct {
	TurnInfo
	CallID string
	Name   string
	Input  json.RawMessage
	// Definition is the registry definition (zero when the tool is
	// unknown or filtered out).
	Definition tools.Definition
}

// TurnEnd reports how a turn's loop ended.
type TurnEnd struct {
	SessionID  string
	TurnID     string
	Iterations int
	FinalText  string
	// Err is nil on success; context.Canceled/DeadlineExceeded (possibly
	// wrapped) when the turn was cancelled.
	Err error
}

// ToolFilter narrows the tools offered to the model for one iteration
// (for example plan mode removing write/shell tools by Effects). Calls to
// a tool that is not in the filtered set are answered with an error
// result and never executed.
type ToolFilter func(ctx context.Context, info TurnInfo, defs []tools.Definition) []tools.Definition

// ItemMapper converts a stored conversation item into provider messages
// when history is rebuilt. ok=false skips the item.
type ItemMapper func(it conversation.Item) (msgs []providers.Message, ok bool)

// Hooks are the loop's extension points. Every field is optional and a
// nil *Hooks is valid. Slices run in order.
type Hooks struct {
	// ContextBuilders append system-prompt sections before every call.
	ContextBuilders []ContextBuilder
	// BeforeModelCall may mutate the request; an error aborts the turn.
	BeforeModelCall []func(ctx context.Context, cs *CallState) error
	// AfterModelCall observes (and may modify) a completed response,
	// including its Usage, before usage.recorded is emitted and the
	// response is persisted. (Use an event commit hook to enrich the
	// usage.recorded payload or write rows atomically with it.)
	AfterModelCall []func(ctx context.Context, cs *CallState, res *ModelResult)
	// BeforeToolCall runs before each tool execution. A non-nil result
	// short-circuits execution and is used as the tool's result (return
	// an IsError result to block the call); an error aborts the turn.
	BeforeToolCall []func(ctx context.Context, call *ToolCallInfo) (*tools.Result, error)
	// AfterToolCall observes (and may modify) each tool result before it
	// is persisted and fed back to the model.
	AfterToolCall []func(ctx context.Context, call *ToolCallInfo, res *tools.Result)
	// OnTurnEnd runs once when Run returns, on every path. Its context is
	// not cancelled even when the turn was.
	OnTurnEnd []func(ctx context.Context, end TurnEnd)
	// ToolFilters narrow the offered tool set each iteration.
	ToolFilters []ToolFilter
	// ItemMappers convert item types to provider messages in history.
	// A mapper for a built-in type replaces the built-in mapping.
	ItemMappers map[conversation.ItemType]ItemMapper
}

// Merge returns a new Hooks running h's hooks then o's. For ItemMappers o
// wins on conflicts. Either side may be nil.
func (h *Hooks) Merge(o *Hooks) *Hooks {
	out := &Hooks{}
	for _, x := range []*Hooks{h, o} {
		if x == nil {
			continue
		}
		out.ContextBuilders = append(out.ContextBuilders, x.ContextBuilders...)
		out.BeforeModelCall = append(out.BeforeModelCall, x.BeforeModelCall...)
		out.AfterModelCall = append(out.AfterModelCall, x.AfterModelCall...)
		out.BeforeToolCall = append(out.BeforeToolCall, x.BeforeToolCall...)
		out.AfterToolCall = append(out.AfterToolCall, x.AfterToolCall...)
		out.OnTurnEnd = append(out.OnTurnEnd, x.OnTurnEnd...)
		out.ToolFilters = append(out.ToolFilters, x.ToolFilters...)
		for k, v := range x.ItemMappers {
			if out.ItemMappers == nil {
				out.ItemMappers = map[conversation.ItemType]ItemMapper{}
			}
			out.ItemMappers[k] = v
		}
	}
	return out
}

func (h *Hooks) mappers() map[conversation.ItemType]ItemMapper {
	if h == nil {
		return nil
	}
	return h.ItemMappers
}

func (h *Hooks) contextSections(ctx context.Context, info TurnInfo) ([]string, error) {
	if h == nil {
		return nil, nil
	}
	var out []string
	for _, b := range h.ContextBuilders {
		if b == nil {
			continue
		}
		s, err := b(ctx, info)
		if err != nil {
			return nil, err
		}
		if s != "" {
			out = append(out, s)
		}
	}
	return out, nil
}

func (h *Hooks) filterTools(ctx context.Context, info TurnInfo, defs []tools.Definition) []tools.Definition {
	if h == nil {
		return defs
	}
	for _, f := range h.ToolFilters {
		if f != nil {
			defs = f(ctx, info, defs)
		}
	}
	return defs
}

func (h *Hooks) beforeModel(ctx context.Context, cs *CallState) error {
	if h == nil {
		return nil
	}
	for _, f := range h.BeforeModelCall {
		if f == nil {
			continue
		}
		if err := f(ctx, cs); err != nil {
			return err
		}
	}
	return nil
}

func (h *Hooks) afterModel(ctx context.Context, cs *CallState, res *ModelResult) {
	if h == nil {
		return
	}
	for _, f := range h.AfterModelCall {
		if f != nil {
			f(ctx, cs, res)
		}
	}
}

func (h *Hooks) beforeTool(ctx context.Context, call *ToolCallInfo) (*tools.Result, error) {
	if h == nil {
		return nil, nil
	}
	for _, f := range h.BeforeToolCall {
		if f == nil {
			continue
		}
		res, err := f(ctx, call)
		if err != nil || res != nil {
			return res, err
		}
	}
	return nil, nil
}

func (h *Hooks) afterTool(ctx context.Context, call *ToolCallInfo, res *tools.Result) {
	if h == nil {
		return
	}
	for _, f := range h.AfterToolCall {
		if f != nil {
			f(ctx, call, res)
		}
	}
}

func (h *Hooks) turnEnd(ctx context.Context, end TurnEnd) {
	if h == nil {
		return
	}
	for _, f := range h.OnTurnEnd {
		if f != nil {
			f(ctx, end)
		}
	}
}
