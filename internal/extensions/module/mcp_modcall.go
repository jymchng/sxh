package extmodule

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/tools"
)

// A mod's $.mcp.call (Claude Code 2.1.353): the result whole, and the
// tools a server keeps from the model for an app.

// mcpAppOnly reports whether the server marks the tool for an app alone:
// `_meta.ui.visibility` is a list without "model" (["app"]). Such a
// tool is left out of the model's tool list.
func mcpAppOnly(t mcp.Tool) bool {
	raw, ok := t.Meta["ui"]
	if !ok {
		return false
	}
	var ui struct {
		Visibility []string `json:"visibility"`
	}
	if json.Unmarshal(raw, &ui) != nil || len(ui.Visibility) == 0 {
		return false
	}
	for _, v := range ui.Visibility {
		if v == "model" {
			return false
		}
	}
	return true
}

// mcpWholeFieldMax is the size over which an optional field of a whole
// result is left out ("An optional field over a million characters may
// be left out").
const mcpWholeFieldMax = 1_000_000

// engineMetaKey reports whether a result's _meta key is addressed to
// the engine: a mod is not given those. Claude Code 2.1.353 withholds
// the keys that start with `anthropic/`, `claude/`, `claudecode/` or
// `com.anthropic/`, in that exact spelling, and no other (live probe
// of 60 keys, docs/cc-parity/captures/cc-2.1.353/mods-mcp-call):
// `anthropic.com/x`, `claude.ai/x`, `api.anthropic.com/x`,
// `claude-code/x`, `Anthropic/x`, `com.anthropic.claude/x` and a bare
// `anthropic` are all given.
func engineMetaKey(k string) bool {
	for _, p := range []string{"anthropic/", "claude/", "claudecode/", "com.anthropic/"} {
		if strings.HasPrefix(k, p) {
			return true
		}
	}
	return false
}

// CallSessionMCPToolWhole answers a mod's $.mcp.call
// (application.ModsMCPCaller). It returns the tools/call result as a
// mod reads it: `content`, `isError` and, when no hook may redact the
// result, `structuredContent`, `serverContent` and `_meta`, a long
// result whole. hooked says that a mod's hook may redact it; a
// PostToolUse hook that selects the tool does too. Then, and for an
// error, the result is the model's copy: no optional field, and a long
// one saved to a file.
//
// asApp reaches a tool its server keeps from the model
// (`_meta.ui.visibility: ["app"]`); without it such a tool is not
// found, as in the model's tool list. handled is false when the server
// or the tool is not among the session's connected ones.
func (m *Module) CallSessionMCPToolWhole(ctx context.Context, sessionID, server, tool string, args json.RawMessage, asApp, hooked bool) (result map[string]any, handled bool, err error) {
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return nil, false, nil
	}
	var mt *mcpTool
	for _, st := range m.pool.States(snap.key) {
		if st.Status != mcp.StatusConnected || (st.Name != server && toolNameRE.ReplaceAllString(st.Name, "_") != server) {
			continue
		}
		for _, t := range st.Tools {
			if t.Name == tool {
				mt = &mcpTool{m: m, workspace: snap.key, server: st.Name, tool: t, name: MCPName(st.Name, t.Name)}
			}
		}
	}
	if mt == nil {
		return nil, false, nil
	}
	if mcpAppOnly(mt.tool) && !asApp {
		// The wording of a tool that is not there (Claude Code 2.1.353, live).
		return nil, true, fmt.Errorf("no connected MCP tool %q on a server named %q", tool, server)
	}
	if len(hooks.Select(snap.hooks, hooks.PostToolUse, mt.name)) > 0 {
		hooked = true
	}
	cc, _ := tools.CallFrom(ctx)
	cc.SessionID = sessionID
	m.noteServerUsed(ctx, sessionID, mt.workspace, mt.server)
	ref := m.calls.begin(mt.workspace, mt.server, mt.tool.Name, cc)
	defer m.calls.end(ref)
	res, callErr := m.callSignedIn(ctx, mt, cc, ref, mt.spec(cc, args, 0))
	if callErr != nil && ctx.Err() != nil {
		return nil, true, ctx.Err()
	}
	if callErr != nil || res.IsError || hooked || (mcpHasMedia(res.Content) && mcpOverLimit(res, mt.tool)) {
		return mcpModelCopy(mt.limited(cc, callResultIn(mt.server, mt.tool.Name, mt.resultsDir(cc), res, callErr))), true, nil
	}
	return mcpWholeResult(res), true, nil
}

// mcpModelCopy is the result as the model would read it: text, and the
// error flag.
func mcpModelCopy(res tools.Result) map[string]any {
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": res.Output}}, "isError": res.IsError}
}

// mcpHasMedia reports whether a block is not text (an image, audio, a
// resource or a link to one).
func mcpHasMedia(content []mcp.Content) bool {
	for _, c := range content {
		if c.Type != "text" {
			return true
		}
	}
	return false
}

// mcpOverLimit reports whether the model's copy of the result would be
// cut or saved to a file.
func mcpOverLimit(res mcp.CallResult, t mcp.Tool) bool {
	out := mcp.ContentText(res.Content)
	if out == "" {
		out = string(res.StructuredContent)
	}
	size := utf16Units(out)
	if keep := mcpMaxResultSize(t); keep > 0 {
		return size > keep
	}
	return (size+mcpCharsPerToken/2)/mcpCharsPerToken > mcpOutputTokens() || size > mcpPersistChars
}

// mcpWholeResult is the server's result for a mod: its content blocks
// (a structured result's JSON is the last block, in place of the
// server's text blocks, which serverContent then keeps without their
// bytes), structuredContent, and _meta less the engine's keys.
func mcpWholeResult(res mcp.CallResult) map[string]any {
	blocks := func(skipText, noBytes bool) []any {
		out := []any{}
		for _, c := range res.Content {
			if skipText && c.Type == "text" {
				continue
			}
			if noBytes {
				c.Data = ""
				if c.Resource != nil {
					r := *c.Resource
					r.Blob = ""
					c.Resource = &r
				}
			}
			b, err := json.Marshal(c)
			if err != nil {
				continue
			}
			var v any
			if json.Unmarshal(b, &v) == nil {
				out = append(out, v)
			}
		}
		return out
	}
	out := map[string]any{"isError": false}
	structured := len(res.StructuredContent) > 0 && string(res.StructuredContent) != "null"
	if structured {
		out["content"] = append(blocks(true, false), map[string]any{"type": "text", "text": string(res.StructuredContent)})
		if len(res.StructuredContent) <= mcpWholeFieldMax {
			var v any
			if json.Unmarshal(res.StructuredContent, &v) == nil {
				out["structuredContent"] = v
			}
		}
		if sc := blocks(false, true); len(sc) > 0 {
			if b, _ := json.Marshal(sc); len(b) <= mcpWholeFieldMax {
				out["serverContent"] = sc
			}
		}
	} else {
		out["content"] = blocks(false, false)
	}
	meta := map[string]any{}
	size := 0
	for k, raw := range res.Meta {
		if engineMetaKey(k) {
			continue
		}
		var v any
		if json.Unmarshal(raw, &v) == nil {
			meta[k] = v
			size += len(k) + len(raw)
		}
	}
	if len(meta) > 0 && size <= mcpWholeFieldMax {
		out["_meta"] = meta
	}
	return out
}

// SessionMCPToolAppOnly reports whether name (mcp__<server>__<tool>) is
// a tool of a connected server of the session that its server keeps
// from the model for an app: a mod's $.tool.check says `deny` of it.
func (m *Module) SessionMCPToolAppOnly(ctx context.Context, sessionID, name string) bool {
	if !strings.HasPrefix(name, MCPToolPrefix) {
		return false
	}
	snap := m.sessionView(ctx, sessionID)
	if snap == nil || snap.off {
		return false
	}
	for _, st := range m.pool.States(snap.key) {
		if st.Status != mcp.StatusConnected {
			continue
		}
		for _, t := range st.Tools {
			if mcpAppOnly(t) && MCPName(st.Name, t.Name) == name {
				return true
			}
		}
	}
	return false
}
