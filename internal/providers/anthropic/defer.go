package anthropic

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/claudemodel"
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

// stubWire reports whether the placeholder goes out without ToolSearch:
// the main conversation of a session whose tools were restricted (an
// agent's `tools: Read, Grep`, --tools) keeps deferred loading open for
// tools added later (Claude Code's "tool_addition", 2.1.354: with the
// mid-conversation-tool-changes beta, not for a subagent, a helper or a
// request without tools; captures/cc-2.1.354/print/agent-tools.txt).
func (a *Adapter) stubWire(req providers.Request, toolChanges bool) bool {
	return toolChanges && !req.Simple && len(req.Tools) > 0 && !req.Subagent && !req.Helper &&
		!req.Cache.NoBetas && !a.deferRefused.Load() && !a.refused.has(betaMidConvToolChanges)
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

// toolLoadedText follows a ToolSearch result in its user message, as
// its own text block, and carries the message's cache breakpoint
// (Claude Code <=2.1.341 to 2.1.351, W-11:
// captures/cc-2.1.351/requests/p-toolsearch-2.1.351.json).
const toolLoadedText = "Tool loaded."

// saysToolLoaded: claude-fable-5-2, claude-mythos-5-2 and models Claude
// Code does not know get the tool_reference blocks alone (2.1.354, live,
// ztl).
func saysToolLoaded(model string) bool {
	m := claudemodel.Canonical(model)
	_, known := claudemodel.ClaudeContextWindows(m)
	return known && m != "claude-fable-5-2" && m != "claude-mythos-5-2"
}

// deferUndo restores sxh's own shape when the deferred-loading shape is
// refused.
type deferUndo struct {
	// msgs holds, per rewritten message, its content before the rewrite
	// and where the "Tool loaded." blocks went (indexes in the new
	// content).
	msgs  map[int]deferredMessage
	tools []anthropicTool
}

type deferredMessage struct {
	orig     []block
	inserted []int
}

// applyDeferWire rewrites a built body into the deferred-loading shape:
// ToolSearch results become tool_reference blocks followed by a
// "Tool loaded." text block, the referenced deferred tools get
// defer_loading, and the placeholder goes before the last tool. marked
// (the caller's cache breakpoints) is moved along with the inserted
// blocks. It returns the tool list as the cache layout sees it and the
// undo record.
func applyDeferWire(body *anthropicRequest, req providers.Request, toolNames map[string]string, marked [][2]int) ([]providers.ToolDef, *deferUndo) {
	undo := &deferUndo{tools: append([]anthropicTool(nil), body.Tools...), msgs: map[int]deferredMessage{}}
	referenced := map[string]bool{}
	for mi := range body.Messages {
		orig := body.Messages[mi].Content
		var out []block
		var inserted []int
		changed := false
		for _, b := range orig {
			if b.Type != "tool_result" || b.IsError || len(b.Blocks) > 0 || toolNames[b.ToolUseID] != toolSearchName {
				out = append(out, b)
				continue
			}
			names, rest, ok := toolReferences(b.Content)
			if !ok {
				out = append(out, b)
				continue
			}
			changed = true
			for _, n := range names {
				b.Blocks = append(b.Blocks, block{Type: "tool_reference", ToolName: n})
				referenced[n] = true
			}
			var added []block
			if saysToolLoaded(body.Model) {
				added = append(added, block{Type: "text", Text: toolLoadedText})
			}
			if strings.HasPrefix(rest, "<system-reminder>\n") {
				// The reminders of a model without mid-conversation system
				// messages follow "Tool loaded." (2.1.354, live,
				// claude-opus-4-6).
				for i, r := range strings.Split(rest, "\n\n<system-reminder>\n") {
					if i > 0 {
						r = "<system-reminder>\n" + r
					}
					added = append(added, block{Type: "text", Text: r})
				}
			} else if rest != "" {
				b.Blocks = append(b.Blocks, block{Type: "text", Text: rest})
			}
			out = append(out, b)
			k := len(out) - 1 // the result's index in the new content
			for i := range added {
				inserted = append(inserted, k+1+i)
			}
			out = append(out, added...)
			// The blocks after the result move; a breakpoint on the
			// result moves to the last block after it.
			for i := range marked {
				if marked[i][0] == mi && marked[i][1] >= k {
					marked[i][1] += len(added)
				}
			}
		}
		if changed {
			undo.msgs[mi] = deferredMessage{orig: orig, inserted: inserted}
			body.Messages[mi].Content = out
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

// restore puts the body back in sxh's own shape. A cache breakpoint on
// a "Tool loaded." block goes back to the ToolSearch result before it.
func (u *deferUndo) restore(body *anthropicRequest) {
	for mi, dm := range u.msgs {
		cur := body.Messages[mi].Content
		orig := append([]block(nil), dm.orig...)
		oi := 0
		for ci := range cur {
			if slices.Contains(dm.inserted, ci) {
				if cur[ci].CacheControl != nil && oi > 0 {
					orig[oi-1].CacheControl = cur[ci].CacheControl
				}
				continue
			}
			if oi < len(orig) {
				orig[oi].CacheControl = cur[ci].CacheControl
			}
			oi++
		}
		body.Messages[mi].Content = orig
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
