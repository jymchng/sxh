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
	// Emit publishes an ephemeral event for this call (droppable, never
	// persisted). The executor adds session/turn/call/tool identifiers to
	// the payload. Never nil when installed by the executor.
	Emit func(eventType string, payload map[string]any)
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

// maxSummary bounds approval summaries.
const maxSummary = 512

// ResourceOf extracts the call's resource: the string value of the
// definition's ResourceKey (default "path").
func ResourceOf(def Definition, input json.RawMessage) string {
	key := def.ResourceKey
	if key == "" {
		key = "path"
	}
	var m map[string]json.RawMessage
	if json.Unmarshal(input, &m) != nil {
		return ""
	}
	raw, ok := m[key]
	if !ok {
		return ""
	}
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return s
}

// Summarize renders a one-line human description of a tool call: the
// tool's own Summary when it implements Summarizer, else the resource
// value (for execute_shell the command), else the compact input JSON.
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
