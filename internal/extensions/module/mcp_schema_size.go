package extmodule

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// Oversized MCP tool definitions (Claude Code 2.1.346, strings S346-05;
// knowledge 08-mcp). When the MCP tool definitions of a request are over
// the model's context window, Claude Code resends the request with the
// largest of them cut down: the model then sees the tool's description,
// its parameters' names and types, and the start of its schema as text
// in the description, and can still call it. The cut lasts for the
// conversation, and the person is told once per tool. Claude Code does
// this when the Anthropic API refuses the request for it (its retry
// "tool-schema-too-large"); sxh, which serves providers that send no
// such refusal, measures the definitions before each model call
// (docs/differences-from-cc.md).

const (
	// EventMCPToolSchemaReduced (durable): an MCP tool's definition was
	// cut down. Payload: {server, tool, tokens, context_window, message}.
	EventMCPToolSchemaReduced = "mcp.tool_schema_reduced"
	// schemaReducedPrefix is Claude Code's line before the schema text.
	schemaReducedPrefix = "Parameters of this tool, as a JSON schema (the API does not check calls against it):\n"
	// schemaReducedHead is how much of the schema the description keeps
	// (sxh's bound: Claude Code's is not in its string table).
	schemaReducedHead = 2000
	// schemaReducedNotice is Claude Code's text ("Claude" reads "sxh").
	schemaReducedNotice = "%q: the MCP tool definitions in this request are over the context limit of %d tokens, and this one is among the largest, at about %d tokens. " +
		"sxh can still call the tool in this conversation, but sees only its description, its parameters' names and types, and the start of its schema. " +
		"Make the schema smaller on the MCP server, then start a new conversation."
)

// schemaCuts holds, by session, the MCP tools whose definitions are cut.
type schemaCuts struct {
	mu        sync.Mutex
	bySession map[string]map[string]bool
}

var schemaCutStates sync.Map // *Module -> *schemaCuts

func (m *Module) schemaCuts() *schemaCuts {
	s, _ := schemaCutStates.LoadOrStore(m, &schemaCuts{bySession: map[string]map[string]bool{}})
	return s.(*schemaCuts)
}

// defTokens estimates a definition's tokens (4 bytes a token, as sxh's
// other estimates).
func defTokens(d tools.Definition) int64 {
	return int64(len(d.Name)+len(d.Description)+len(d.InputSchema)+3) / 4
}

// contextWindowOf is the model's context window (0: unknown).
func (m *Module) contextWindowOf(ctx context.Context, provider, model string) int64 {
	if m.app == nil {
		return 0
	}
	cw, ok := m.app.Module("history").(interface {
		ContextWindow(ctx context.Context, provider, model string) int64
	})
	if !ok {
		return 0
	}
	return cw.ContextWindow(ctx, provider, model)
}

// cutDefinition is a definition that keeps the description, the
// parameters' names and types, and the start of the schema as text.
func cutDefinition(d tools.Definition) tools.Definition {
	var full struct {
		Properties map[string]json.RawMessage `json:"properties"`
		Required   []string                   `json:"required"`
	}
	_ = json.Unmarshal(d.InputSchema, &full)
	props := map[string]any{}
	for name, raw := range full.Properties {
		var p struct {
			Type json.RawMessage `json:"type"`
		}
		_ = json.Unmarshal(raw, &p)
		entry := map[string]any{}
		if len(p.Type) > 0 {
			entry["type"] = p.Type
		}
		props[name] = entry
	}
	schema := map[string]any{"type": "object", "properties": props}
	if len(full.Required) > 0 {
		schema["required"] = full.Required
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(schema)
	head := string(d.InputSchema)
	if len(head) > schemaReducedHead {
		cut := schemaReducedHead
		for cut > 0 && !utf8.RuneStart(head[cut]) {
			cut--
		}
		head = head[:cut] + "…"
	}
	out := d
	out.InputSchema = json.RawMessage(bytes.TrimSpace(b.Bytes()))
	if out.Description != "" {
		out.Description += "\n\n"
	}
	out.Description += schemaReducedPrefix + head
	return out
}

// schemaCut is one definition cut down, with its tokens before.
type schemaCut struct {
	name   string
	tokens int64
}

// apply cuts the session's definitions: those cut before, then, while
// the MCP tool definitions are over window tokens, the largest one not
// cut yet. It returns the definitions and the tools cut now, largest
// first.
func (st *schemaCuts) apply(sessionID string, defs []tools.Definition, window int64) ([]tools.Definition, []schemaCut) {
	st.mu.Lock()
	defer st.mu.Unlock()
	cut := st.bySession[sessionID]
	var total int64
	hasMCP := false
	for _, d := range defs {
		if isMCPDef(d) {
			hasMCP = true
			total += defTokens(d)
		}
	}
	if !hasMCP {
		return defs, nil
	}
	out := append([]tools.Definition(nil), defs...)
	for i, d := range out {
		if isMCPDef(d) && cut[d.Name] {
			out[i] = cutDefinition(d)
			total += defTokens(out[i]) - defTokens(d)
		}
	}
	var now []schemaCut
	for window > 0 && total > window {
		best := -1
		for i, d := range out {
			if isMCPDef(d) && !cut[d.Name] && (best < 0 || defTokens(d) > defTokens(out[best])) {
				best = i
			}
		}
		if best < 0 {
			break
		}
		if cut == nil {
			cut = map[string]bool{}
			st.bySession[sessionID] = cut
		}
		before := defTokens(out[best])
		cut[out[best].Name] = true
		now = append(now, schemaCut{out[best].Name, before})
		out[best] = cutDefinition(out[best])
		total += defTokens(out[best]) - before
	}
	return out, now
}

// filterOversizedSchemas is a final ToolFilter: it cuts down the MCP
// tool definitions of a call that are over the model's context window
// (schemaCuts.apply) and tells the person once per tool
// (mcp.tool_schema_reduced).
func (m *Module) filterOversizedSchemas(ctx context.Context, info agent.TurnInfo, defs []tools.Definition) []tools.Definition {
	if info.SessionID == "" {
		return defs
	}
	window := m.contextWindowOf(ctx, info.ProviderName, info.Model)
	out, now := m.schemaCuts().apply(info.SessionID, defs, window)
	for _, f := range now {
		server, tool, _ := strings.Cut(strings.TrimPrefix(f.name, MCPToolPrefix), "__")
		msg := fmt.Sprintf(schemaReducedNotice, f.name, window, f.tokens)
		m.app.Logger().Warn("extensions: MCP tool definition cut down: "+msg, "session", info.SessionID)
		if err := m.app.Events().Durable(context.WithoutCancel(ctx), info.SessionID, EventMCPToolSchemaReduced, map[string]any{
			"server": server, "tool": tool, "tokens": f.tokens, "context_window": window, "message": msg,
		}); err != nil {
			m.app.Logger().Warn("extensions: mcp.tool_schema_reduced not recorded", "err", err)
		}
	}
	return out
}
