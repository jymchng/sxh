package anthropic

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/providers"
)

// Deferred tool loading on the wire, as Claude Code 2.1.337 sends it to
// any Messages API endpoint (its "firstParty" provider, a custom base URL
// included) while tools are deferred behind ToolSearch:
//
//   - the tools of the request end with DeferredToolPlaceholder, a stub
//     with defer_loading: true, spliced in before the last tool (bundle:
//     U$o, gate tengu_deferred_stub_tool, default on; not sent under
//     CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS);
//   - a ToolSearch result is a list of tool_reference blocks, one per
//     tool found, and each tool so referenced travels with
//     defer_loading: true: the API expands it where it is referenced;
//   - the request carries the advanced-tool-use-2025-11-20 beta (hgn).
//
// A deferred MCP tool sent with defer_loading does not count as an inline
// MCP tool, so the system prompt keeps its global cache scope (CACHE-18,
// Claude Code's skipGlobalCacheForSystemPrompt).
//
// A gateway that refuses this shape (HTTP 400 naming defer_loading,
// tool_reference, the placeholder or the beta) gets one retry in sxh's
// own shape (ToolSearch results as text, loaded tools inline, no
// placeholder), and the provider keeps that shape from then on, like the
// context_management fallback.

const (
	placeholderName        = "DeferredToolPlaceholder"
	placeholderDescription = "Reserved placeholder that keeps deferred tool loading active; never call this tool."
	toolSearchName         = "ToolSearch"
	// betaAdvancedToolUse is Claude Code's tool search beta for the
	// Messages API (hgn: firstParty, Bedrock, Foundry).
	betaAdvancedToolUse = "advanced-tool-use-2025-11-20"
)

// deferWire reports whether the request goes out in the deferred-loading
// shape: tools are deferred (ToolSearch is offered), experimental betas
// are allowed, and the provider never refused the shape.
func (a *Adapter) deferWire(req providers.Request) bool {
	if a.deferRefused.Load() || req.Cache.NoBetas {
		return false
	}
	for _, t := range req.Tools {
		if t.Name == toolSearchName {
			return true
		}
	}
	return false
}

// functionLineRE finds the name of each <function> line of a ToolSearch
// result (the module's functionJSON).
var functionLineRE = regexp.MustCompile(`<function>(\{.*\})</function>`)

// toolReferences parses a ToolSearch result into the names of the tools
// it loaded and the text that follows the <functions> list ("Not
// found: ..."). ok is false for any other text.
func toolReferences(text string) (names []string, rest string, ok bool) {
	if !strings.HasPrefix(text, "<functions>") {
		return nil, "", false
	}
	end := strings.Index(text, "</functions>")
	if end < 0 {
		return nil, "", false
	}
	for _, m := range functionLineRE.FindAllStringSubmatch(text[:end], -1) {
		var f struct {
			Name string `json:"name"`
		}
		if json.Unmarshal([]byte(m[1]), &f) == nil && f.Name != "" {
			names = append(names, f.Name)
		}
	}
	return names, strings.TrimSpace(text[end+len("</functions>"):]), len(names) > 0
}

// deferUndo restores sxh's own shape when the deferred-loading shape is
// refused.
type deferUndo struct {
	results []*block
	tools   []anthropicTool
}

// applyDeferWire rewrites a built body into the deferred-loading shape:
// ToolSearch results become tool_reference blocks, the referenced
// deferred tools get defer_loading, and the placeholder goes before the
// last tool. It returns the tool list as the cache layout sees it and
// the undo record.
func applyDeferWire(body *anthropicRequest, req providers.Request, toolNames map[string]string) ([]providers.ToolDef, *deferUndo) {
	undo := &deferUndo{tools: append([]anthropicTool(nil), body.Tools...)}
	referenced := map[string]bool{}
	for mi := range body.Messages {
		content := body.Messages[mi].Content
		for bi := range content {
			b := &content[bi]
			if b.Type != "tool_result" || b.IsError || len(b.Blocks) > 0 || toolNames[b.ToolUseID] != toolSearchName {
				continue
			}
			names, rest, ok := toolReferences(b.Content)
			if !ok {
				continue
			}
			for _, n := range names {
				b.Blocks = append(b.Blocks, block{Type: "tool_reference", ToolName: n})
				referenced[n] = true
			}
			if rest != "" {
				b.Blocks = append(b.Blocks, block{Type: "text", Text: rest})
			}
			undo.results = append(undo.results, b)
		}
	}
	layout := make([]providers.ToolDef, 0, len(req.Tools))
	for i, t := range req.Tools {
		deferred := t.Deferred && referenced[t.Name]
		if deferred && i < len(body.Tools) && body.Tools[i].Name == t.Name {
			body.Tools[i].DeferLoading = true
		}
		t.Deferred = deferred
		layout = append(layout, t)
	}
	stub := anthropicTool{Name: placeholderName, Description: placeholderDescription,
		InputSchema: json.RawMessage(`{"type":"object","properties":{}}`), DeferLoading: true}
	at := max(len(body.Tools)-1, 0)
	body.Tools = append(body.Tools[:at:at], append([]anthropicTool{stub}, body.Tools[at:]...)...)
	return layout, undo
}

// restore puts the body back in sxh's own shape.
func (u *deferUndo) restore(body *anthropicRequest) {
	for _, b := range u.results {
		b.Blocks = nil
	}
	body.Tools = u.tools
}

// refusesDeferWire reports whether an error answer refuses the
// deferred-loading shape.
func refusesDeferWire(status int, body []byte) bool {
	if status != http.StatusBadRequest {
		return false
	}
	t := string(body)
	for _, s := range []string{"defer_loading", "tool_reference", placeholderName, betaAdvancedToolUse} {
		if strings.Contains(t, s) {
			return true
		}
	}
	return false
}

// refuseDeferWire records the refusal for the provider's later requests.
func (a *Adapter) refuseDeferWire(name string) {
	a.deferRefused.Store(true)
	slog.Warn("anthropic: the API refused deferred tool loading (defer_loading, tool_reference); retrying with loaded tools inline and keeping that shape for this provider",
		"provider", name)
}
