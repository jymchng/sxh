package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
)

// Effect classifies what a tool can do. Permission modes and loop tool
// filters key on effects instead of tool names (plan mode hides or denies
// write/shell tools, acceptEdits auto-allows write tools, ...).
type Effect string

const (
	EffectRead    Effect = "read"    // observes the workspace only
	EffectWrite   Effect = "write"   // creates/modifies/deletes workspace files or VCS state
	EffectShell   Effect = "shell"   // runs arbitrary processes
	EffectNetwork Effect = "network" // reaches the network
	EffectAgent   Effect = "agent"   // drives other agents/sessions or asks the user
)

// HasEffect reports whether the definition declares e.
func (d Definition) HasEffect(e Effect) bool {
	for _, x := range d.Effects {
		if x == e {
			return true
		}
	}
	return false
}

// ReadOnly reports whether the tool declares only EffectRead (a tool with
// no declared effects is NOT read-only).
func (d Definition) ReadOnly() bool {
	if len(d.Effects) == 0 {
		return false
	}
	for _, x := range d.Effects {
		if x != EffectRead {
			return false
		}
	}
	return true
}

// CallContext identifies the tool call being executed and lets a tool
// publish live progress. The executor installs it on the context passed
// to Tool.Execute; tools read it with CallFrom.
type CallContext struct {
	SessionID string
	TurnID    string
	CallID    string
	Tool      string
	// Model is the model the call's turn runs on ("" when unknown).
	Model string
	// Emit publishes an ephemeral event for this call (droppable, never
	// persisted). The executor adds session/turn/call/tool identifiers to
	// the payload. Never nil when installed by the executor.
	Emit func(eventType string, payload map[string]any)
	// Gated is true when the call was authorised by the permission gate
	// (see Gated).
	Gated bool
	// AutoAllowed: the auto mode classifier allowed the call; ByPerson:
	// a person answered its prompt (Code Mode's script review).
	AutoAllowed, ByPerson bool
	// UserModified: the person who approved the call changed its input
	// (permission.approve updated_input, or the text saved in the
	// editor's diff) so that it does something else (InputComparer):
	// Claude Code's userModified, which Edit and Write tell the model.
	UserModified bool
}

type callCtxKey struct{}

// WithCall returns ctx carrying cc.
func WithCall(ctx context.Context, cc CallContext) context.Context {
	if cc.Emit == nil {
		cc.Emit = func(string, map[string]any) {}
	}
	return context.WithValue(ctx, callCtxKey{}, cc)
}

// CallFrom returns the call context installed by the executor. ok=false
// outside an executor-driven call (direct tool tests); the returned value
// then has a no-op Emit.
func CallFrom(ctx context.Context) (CallContext, bool) {
	cc, ok := ctx.Value(callCtxKey{}).(CallContext)
	if !ok || cc.Emit == nil {
		cc.Emit = func(string, map[string]any) {}
	}
	return cc, ok
}

// Summarizer is optionally implemented by tools that render a better
// one-line description of a call (approval prompts) than the default.
type Summarizer interface {
	Summary(input json.RawMessage) string
}

// Validator is optionally implemented by tools that refuse some calls
// before the permission check, as Claude Code's validateInput does
// (Edit and Write: a file the session has not read). The
// executor runs Validate with the call context installed (no Gated);
// a non-empty refusal ends the call with it as an error result, without
// asking the user. Validate must be cheap and must not change anything.
type Validator interface {
	Validate(ctx context.Context, input json.RawMessage) (refusal string)
}

// Previewer is optionally implemented by tools that can say, before a
// call runs, what it would do in a form clients render (Edit: the
// diff hunks with file line numbers). The executor publishes the value in
// an ephemeral tool.preview event before the permission check and attaches
// it to the result of a denied call. Preview must be cheap, read-only and
// return nil when it has nothing to show.
type Previewer interface {
	Preview(ctx context.Context, input json.RawMessage) map[string]any
}

// PreviewEvent is the ephemeral event type carrying a Previewer's value.
// Payload: {turn_id, call_id, tool, preview}.
const PreviewEvent = "tool.preview"

// maxSummary bounds approval summaries.
const maxSummary = 512

// ResourceOf extracts the call's resource: the string value of the
// definition's ResourceKey (default "path"). A ResourceKey may list
// alternative fields separated by "|" ("task_id|process_id", a tool that
// takes Claude Code's parameter name and its older sxh one): the first
// non-empty one is the resource.
func ResourceOf(def Definition, input json.RawMessage) string {
	key := def.ResourceKey
	if key == "" {
		key = "path"
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(input, &m) != nil {
		return ""
	}
	for _, k := range strings.Split(key, "|") {
		raw, ok := m[k]
		if !ok {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) == nil && s != "" {
			return s
		}
	}
	return ""
}

// IsPathResource reports whether a ResourceKey names a file path: its
// fields are file_path, notebook_path or path (the older spelling).
func IsPathResource(key string) bool {
	if key == "" {
		return true
	}
	for _, k := range strings.Split(key, "|") {
		switch k {
		case "file_path", "notebook_path", "path":
		default:
			return false
		}
	}
	return true
}

// Summarize renders a one-line human description of a tool call: the
// tool's own Summary when it implements Summarizer, else the resource
// value (for Bash the command), else the compact input JSON.
// The result is bounded to 512 bytes.
func Summarize(t Tool, input json.RawMessage) string {
	var out string
	if s, ok := t.(Summarizer); ok {
		out = s.Summary(input)
	} else if def := t.Definition(); def.ResourceKey != "" {
		out = ResourceOf(def, input)
	}
	if out == "" {
		name := t.Definition().Name
		var buf bytes.Buffer
		if err := json.Compact(&buf, input); err == nil && buf.Len() > 0 {
			out = name + " " + buf.String()
		} else {
			out = name
		}
	}
	out = strings.TrimSpace(out)
	if len(out) > maxSummary {
		out = out[:maxSummary] + "…"
	}
	return out
}

// TokenCounter counts the tokens of text as the session's model reads
// it (the provider's token counting, Anthropic's count_tokens). ok is
// false when it cannot: Claude Code's Read then uses its estimate.
type TokenCounter func(ctx context.Context, text string) (n int, ok bool)

type tokenCounterKey struct{}

// WithTokenCounter returns ctx carrying count for the tools of a call
// (the agent loop installs the turn's provider and model).
func WithTokenCounter(ctx context.Context, count TokenCounter) context.Context {
	if count == nil {
		return ctx
	}
	return context.WithValue(ctx, tokenCounterKey{}, count)
}

// TokenCounterFrom returns the counter installed on ctx (nil: none).
func TokenCounterFrom(ctx context.Context) TokenCounter {
	c, _ := ctx.Value(tokenCounterKey{}).(TokenCounter)
	return c
}
