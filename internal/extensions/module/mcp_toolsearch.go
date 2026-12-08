package extmodule

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/events"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/tools/ccdefs"
)

// Deferred MCP tool definitions (EXT-10, Claude Code's tool search).
// With many MCP tools their schemas are left out of the model request:
// the model sees their names in a system-prompt section and loads the
// schemas it needs with the ToolSearch tool. A loaded tool is sent with
// its full definition from the next model call on, for the rest of the
// session (it survives compaction; after a daemon restart the loaded set
// is rebuilt from the session's ToolSearch results).
//
// Claude Code relies on the Anthropic API for this (tool_reference
// blocks, defer_loading); sxh's providers are OpenAI-compatible and
// others, so the daemon does the expansion itself.
//
// mcp.tool_search selects the mode, with Claude Code's values: "auto"
// (the default: defer when the MCP definitions take at least 10% of the
// model's context window, counted at 2.5 characters per token), "auto:N"
// (N percent), "true" (always) or "false" (never).
//
// The rarely used built-ins whose Claude Code counterparts are
// shouldDefer tools (DeferredBuiltins) are deferred too, whatever the
// MCP mode (TOOL-55); tools.defer_builtins false keeps them listed.

// ToolSearchName is the name of the tool search tool (Claude Code's).
const ToolSearchName = "ToolSearch"

// Tool search constants.
const (
	toolSearchDefaultResults = 5
	toolSearchMaxResults     = 50
	charsPerToken            = 2.5
	// unknownContextWindow is assumed when the model's window is unknown.
	unknownContextWindow = 128000
	deferredSectionKind  = "deferred_tools"
)

// ToolSearchDescription is the tool's description (Claude Code
// 2.1.337's text).
var ToolSearchDescription = ccdefs.Description(ToolSearchName)

// deferredHeader introduces the deferred tool names (Claude Code's text).
const deferredHeader = "The following deferred tools are now available via ToolSearch. Their schemas are NOT loaded — calling them directly will fail with InputValidationError. " +
	"Use ToolSearch with query \"select:<name>[,<name>...]\" to load tool schemas before calling them:"

// DeferredBuiltins are the built-in tools deferred behind ToolSearch:
// those Claude Code 2.1.337 sends with defer_loading (shouldDefer: true).
// A name that is not registered is ignored.
var DeferredBuiltins = []string{
	"CronCreate", "CronDelete", "CronList",
	"EnterPlanMode", "ExitPlanMode",
	"EnterWorktree", "ExitWorktree",
	"Monitor", "NotebookEdit", "SendMessage", "TaskStop",
	"TodoWrite",
	"WebFetch", "WebSearch",
}

var deferredBuiltin = func() map[string]bool {
	out := map[string]bool{}
	for _, n := range DeferredBuiltins {
		out[n] = true
	}
	return out
}()

// toolSearchState is the per-session state of tool search.
type toolSearchState struct {
	mu      sync.Mutex
	loaded  map[string]map[string]bool // session -> loaded tool names
	scanned map[string]bool            // session history scanned for loads
	pending map[string][]string        // session -> deferred names of the last request
	// defs are the deferred definitions of the session's last request
	// (what ToolSearch searches), unloaded the ones it left out.
	defs     map[string][]tools.Definition
	unloaded map[string]map[string]tools.Definition
	// dropped are the tools a compaction unloaded, to be named once
	// (Claude Code's note after a compaction).
	dropped map[string][]string
}

func (s *toolSearchState) init() {
	if s.loaded == nil {
		s.loaded = map[string]map[string]bool{}
		s.scanned = map[string]bool{}
		s.pending = map[string][]string{}
		s.defs = map[string][]tools.Definition{}
		s.unloaded = map[string]map[string]tools.Definition{}
	}
}

func (s *toolSearchState) markLoaded(sessionID string, names []string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	set := s.loaded[sessionID]
	if set == nil {
		set = map[string]bool{}
		s.loaded[sessionID] = set
	}
	for _, n := range names {
		set[n] = true
	}
}

// isMCPDef reports whether a definition is an MCP tool.
func isMCPDef(d tools.Definition) bool { return strings.HasPrefix(d.Name, MCPToolPrefix) }

// alwaysLoadServers names the servers of the session whose entry sets
// "alwaysLoad".
func (m *Module) alwaysLoadServers(ctx context.Context, sessionID string) map[string]bool {
	if sessionID == "" || m.app == nil {
		return nil
	}
	snap, err := m.view(ctx, sessionID, false)
	if err != nil || snap == nil {
		return nil
	}
	var out map[string]bool
	for _, e := range snap.servers {
		if e.cfg.AlwaysLoad {
			if out == nil {
				out = map[string]bool{}
			}
			out[e.cfg.Name] = true
		}
	}
	return out
}

// defChars is the size of a definition as the model sees it.
func defChars(d tools.Definition) int {
	return len(d.Name) + len(d.Description) + len(d.InputSchema)
}

// contextWindow is the model's window (0 = unknown), from the history
// module (looked up by name so the areas stay independent).
func (m *Module) contextWindow(ctx context.Context, provider, model string) int64 {
	type windower interface {
		ContextWindow(ctx context.Context, provider, model string) int64
	}
	if w, ok := m.app.Module("history").(windower); ok {
		return w.ContextWindow(ctx, provider, model)
	}
	return 0
}

// deferActive decides whether the MCP definitions are deferred for this
// model call.
func (m *Module) deferActive(ctx context.Context, info agent.TurnInfo, mcpDefs []tools.Definition) bool {
	mode, percent, _ := m.cfg.MCP.ToolSearchMode()
	switch mode {
	case "off":
		return false
	case "on":
		return true
	}
	chars := 0
	for _, d := range mcpDefs {
		chars += defChars(d)
	}
	window := m.contextWindow(ctx, info.ProviderName, info.Model)
	if window <= 0 {
		window = unknownContextWindow
	}
	threshold := float64(window) * float64(percent) / 100 * charsPerToken
	return float64(chars) >= threshold
}

// filterDeferred is the final ToolFilter of tool search: it drops the
// deferred definitions that are not loaded (the MCP tools when MCP
// deferral is active, and the DeferredBuiltins unless
// tools.defer_builtins is off), and offers ToolSearch only while
// something is deferred.
func (m *Module) filterDeferred(ctx context.Context, info agent.TurnInfo, defs []tools.Definition) []tools.Definition {
	var mcpDefs []tools.Definition
	hasSearch, builtins := false, false
	deferBuiltins := m.cfg.Tools.DeferBuiltinsOn()
	// The tools of a server with "alwaysLoad": true are never deferred
	// (Claude Code's entry key).
	always := m.alwaysLoadServers(ctx, info.SessionID)
	isMCPDef := func(d tools.Definition) bool {
		if !isMCPDef(d) {
			return false
		}
		if len(always) > 0 {
			server, _, _ := strings.Cut(strings.TrimPrefix(d.Name, MCPToolPrefix), "__")
			if always[server] {
				return false
			}
		}
		return true
	}
	for _, d := range defs {
		switch {
		case isMCPDef(d):
			mcpDefs = append(mcpDefs, d)
		case d.Name == ToolSearchName:
			hasSearch = true
		case deferBuiltins && deferredBuiltin[d.Name]:
			builtins = true
		}
	}
	deferMCP := len(mcpDefs) > 0 && m.deferActive(ctx, info, mcpDefs)
	if !hasSearch || (!deferMCP && !builtins) {
		m.search.setDeferred(info.SessionID, nil, nil)
		return dropNamed(defs, ToolSearchName)
	}
	loaded := m.loadedTools(ctx, info.SessionID)
	out := defs[:0:0]
	var deferred []tools.Definition
	unloaded := map[string]tools.Definition{}
	for _, d := range defs {
		if (deferMCP && isMCPDef(d)) || (deferBuiltins && deferredBuiltin[d.Name]) {
			deferred = append(deferred, d)
			if !loaded[d.Name] {
				unloaded[d.Name] = d
				continue
			}
		}
		out = append(out, d)
	}
	m.search.setDeferred(info.SessionID, deferred, unloaded)
	return out
}

// setDeferred records the deferred definitions of a session's request
// (nil: nothing deferred).
func (s *toolSearchState) setDeferred(sessionID string, deferred []tools.Definition, unloaded map[string]tools.Definition) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	if deferred == nil {
		delete(s.pending, sessionID)
		delete(s.defs, sessionID)
		delete(s.unloaded, sessionID)
		return
	}
	names := make([]string, 0, len(deferred))
	for _, d := range deferred {
		names = append(names, d.Name)
	}
	sort.Strings(names)
	s.pending[sessionID] = names
	s.defs[sessionID] = deferred
	s.unloaded[sessionID] = unloaded
}

// deferredDefs returns the deferred definitions of the session's last
// request.
func (s *toolSearchState) deferredDefs(sessionID string) []tools.Definition {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	return s.defs[sessionID]
}

// notLoadedText answers a call to a deferred tool that is not loaded with
// Claude Code's text (the hint it adds to the InputValidationError of
// such a call, with the tool's schema for reference).
func (m *Module) notLoadedText(_ context.Context, info agent.TurnInfo, name string) string {
	m.search.mu.Lock()
	m.search.init()
	d, ok := m.search.unloaded[info.SessionID][name]
	m.search.mu.Unlock()
	if !ok {
		return ""
	}
	return NotLoadedText(d)
}

// NotLoadedText is the error result of a call to the deferred tool d
// before ToolSearch loaded it.
func NotLoadedText(d tools.Definition) string {
	text := "InputValidationError: " + d.Name + " was called before its schema was loaded.\n\n" +
		"This tool's schema was not sent to the API — it was not in the discovered-tool set derived from message history. " +
		"Without the schema in your prompt, typed parameters (arrays, numbers, booleans) get emitted as strings and the client-side parser rejects them. " +
		"Load the tool first: call " + ToolSearchName + " with query \"select:" + d.Name + "\", then retry this call."
	if params := compactSchema(d.InputSchema); params != "" {
		text += " For reference, this tool's input schema is: " + params
	}
	return text
}

func dropNamed(defs []tools.Definition, name string) []tools.Definition {
	out := defs[:0:0]
	for _, d := range defs {
		if d.Name != name {
			out = append(out, d)
		}
	}
	return out
}

// deferredNotice announces the deferred tools as Claude Code's
// deferred_tools_delta does, in a mid-conversation system message: the
// names that became deferred since the last announcement, and those that
// are gone. The state is the announced list.
func (m *Module) deferredNotice(_ context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	m.search.mu.Lock()
	m.search.init()
	names := m.search.pending[info.SessionID]
	m.search.mu.Unlock()
	state := strings.Join(names, "\n")
	if state == announced {
		return "", announced, nil
	}
	had := map[string]bool{}
	for _, n := range strings.Split(announced, "\n") {
		if n != "" {
			had[n] = true
		}
	}
	now := map[string]bool{}
	var added, removed []string
	for _, n := range names {
		now[n] = true
		if !had[n] {
			added = append(added, n)
		}
	}
	for _, n := range strings.Split(announced, "\n") {
		if n != "" && !now[n] {
			removed = append(removed, n)
		}
	}
	var parts []string
	if len(added) > 0 {
		parts = append(parts, deferredHeader+"\n"+strings.Join(added, "\n"))
	}
	parts = append(parts, deferredRemoved(removed)...)
	return strings.Join(parts, "\n\n"), state, nil
}

// deferredRemoved words deferred tools that are gone, as Claude Code's
// deferred_tools_delta does: the MCP tools (their server disconnected;
// past 30 of a server, counted per server) and the others.
func deferredRemoved(removed []string) []string {
	const dontSearch = "Do not search for them \u2014 ToolSearch will return no match"
	var mcpNames, other []string
	for _, n := range removed {
		if strings.HasPrefix(n, "mcp__") {
			mcpNames = append(mcpNames, n)
		} else {
			other = append(other, n)
		}
	}
	var out []string
	switch {
	case len(mcpNames) > 30:
		out = append(out, fmt.Sprintf("%d deferred tools are no longer available (MCP server disconnected): %s. %s.", len(mcpNames), countByServer(mcpNames), dontSearch))
	case len(mcpNames) > 0:
		out = append(out, "The following deferred tools are no longer available (their MCP server disconnected). "+dontSearch+":\n"+strings.Join(mcpNames, "\n"))
	}
	if len(other) > 0 {
		out = append(out, "The following deferred tools are no longer available in this session. "+dontSearch+":\n"+strings.Join(other, "\n"))
	}
	return out
}

// countByServer is Claude Code's compact list of MCP tool names:
// "mcp__<server>__* (<n>)" per server, sorted.
func countByServer(names []string) string {
	counts := map[string]int{}
	for _, n := range names {
		key := n
		if parts := strings.SplitN(n, "__", 3); len(parts) == 3 {
			key = parts[0] + "__" + parts[1] + "__*"
		}
		counts[key]++
	}
	keys := make([]string, 0, len(counts))
	for k := range counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for i, k := range keys {
		if counts[k] > 1 {
			keys[i] = fmt.Sprintf("%s (%d)", k, counts[k])
		}
	}
	return strings.Join(keys, ", ")
}

// functionNameRE finds the tool names of a ToolSearch result.
var functionNameRE = regexp.MustCompile(`<function>\{"description": .*?, "name": ("(?:[^"\\]|\\.)*")`)

// loadedTools returns the session's loaded set, rebuilt from its
// ToolSearch results the first time after a daemon start.
func (m *Module) loadedTools(ctx context.Context, sessionID string) map[string]bool {
	m.search.mu.Lock()
	m.search.init()
	scanned := m.search.scanned[sessionID]
	m.search.scanned[sessionID] = true
	m.search.mu.Unlock()
	if !scanned {
		if items, err := m.app.Events().History(ctx, sessionID); err == nil {
			m.search.markLoaded(sessionID, namesFromHistory(items))
		}
	}
	m.search.mu.Lock()
	defer m.search.mu.Unlock()
	out := map[string]bool{}
	for n := range m.search.loaded[sessionID] {
		out[n] = true
	}
	return out
}

// namesFromHistory extracts the tools loaded by ToolSearch results.
func namesFromHistory(items []conversation.Item) []string {
	var names []string
	for _, it := range items {
		if it.Type != conversation.ToolResult {
			continue
		}
		var c struct {
			Output json.RawMessage `json:"output"`
		}
		if json.Unmarshal(it.Content, &c) != nil || len(c.Output) == 0 {
			continue
		}
		var out string
		if json.Unmarshal(c.Output, &out) != nil {
			var legacy struct {
				Output string `json:"output"`
			}
			if json.Unmarshal(c.Output, &legacy) != nil {
				continue
			}
			out = legacy.Output
		}
		if !strings.HasPrefix(out, "<functions>") {
			continue
		}
		for _, mm := range functionNameRE.FindAllStringSubmatch(out, -1) {
			var n string
			if json.Unmarshal([]byte(mm[1]), &n) == nil {
				names = append(names, n)
			}
		}
	}
	return names
}

// toolSearchTool is ToolSearch over the deferred tools of the session's
// request (the MCP tools of the turn's registry when it has none).
type toolSearchTool struct {
	m     *Module
	tools []*mcpTool
}

func (t *toolSearchTool) Definition() tools.Definition {
	return tools.Definition{
		Name:        ToolSearchName,
		Description: ToolSearchDescription,
		InputSchema: ccdefs.Schema(ToolSearchName),
		Effects:     []tools.Effect{tools.EffectRead},
		ResourceKey: "query",
	}
}

func (t *toolSearchTool) Execute(ctx context.Context, input json.RawMessage) (tools.Result, error) {
	var a struct {
		Query      string   `json:"query"`
		MaxResults *float64 `json:"max_results"`
	}
	if err := json.Unmarshal(input, &a); err != nil || strings.TrimSpace(a.Query) == "" {
		return tools.Result{Output: "ToolSearch needs a query", IsError: true}, nil
	}
	limit := toolSearchDefaultResults
	if a.MaxResults != nil && *a.MaxResults >= 1 {
		limit = min(int(*a.MaxResults), toolSearchMaxResults)
	}
	var defs []tools.Definition
	if cc, ok := tools.CallFrom(ctx); ok && cc.SessionID != "" {
		defs = t.m.search.deferredDefs(cc.SessionID)
	}
	if len(defs) == 0 {
		for _, mt := range t.tools {
			defs = append(defs, mt.Definition())
		}
	}
	matched, missing := searchTools(defs, a.Query, limit)
	data := map[string]any{"query": a.Query}
	if len(matched) == 0 {
		msg := "No matching deferred tools found."
		if len(missing) > 0 {
			msg = "No deferred tool named " + strings.Join(missing, ", ") + "."
		}
		data["loaded"] = []string{}
		return tools.Result{Output: msg, Data: data}, nil
	}
	names := make([]string, 0, len(matched))
	var b strings.Builder
	b.WriteString("<functions>\n")
	for _, d := range matched {
		names = append(names, d.Name)
		b.WriteString("<function>")
		b.WriteString(functionJSON(d))
		b.WriteString("</function>\n")
	}
	b.WriteString("</functions>")
	if len(missing) > 0 {
		fmt.Fprintf(&b, "\nNot found: %s", strings.Join(missing, ", "))
	}
	if cc, ok := tools.CallFrom(ctx); ok && cc.SessionID != "" {
		t.m.search.markLoaded(cc.SessionID, names)
	}
	data["loaded"] = names
	return tools.Result{Output: b.String(), Data: data}, nil
}

// functionJSON encodes a definition as Claude Code's function line:
// {"description": "...", "name": "...", "parameters": {...}}.
func functionJSON(d tools.Definition) string {
	desc, _ := json.Marshal(d.Description)
	name, _ := json.Marshal(d.Name)
	params := compactSchema(d.InputSchema)
	if params == "" {
		params = `{"type":"object","properties":{}}`
	}
	return fmt.Sprintf(`{"description": %s, "name": %s, "parameters": %s}`, desc, name, params)
}

// compactSchema is a schema on one line ("" when it is not JSON).
func compactSchema(schema json.RawMessage) string {
	var compact bytes.Buffer
	if json.Compact(&compact, []byte(strings.TrimSpace(string(schema)))) != nil {
		return ""
	}
	return compact.String()
}

// searchTools runs a ToolSearch query: "select:a,b" picks exact names
// (missing lists the unknown ones); otherwise keywords rank the tools,
// "+term" requiring the term in the name.
func searchTools(defs []tools.Definition, query string, limit int) (matched []tools.Definition, missing []string) {
	q := strings.TrimSpace(query)
	if rest, ok := strings.CutPrefix(q, "select:"); ok {
		byName := map[string]tools.Definition{}
		for _, d := range defs {
			byName[d.Name] = d
		}
		seen := map[string]bool{}
		for _, n := range strings.Split(rest, ",") {
			n = strings.TrimSpace(n)
			if n == "" || seen[n] {
				continue
			}
			seen[n] = true
			d, ok := byName[n]
			if !ok {
				// Claude Code's name of an sxh tool (TOOL-70).
				if t, isCC := builtin.ClaudeCodeTarget(n); isCC {
					d, ok = byName[t]
				}
			}
			if ok && !seen["\x00"+d.Name] {
				seen["\x00"+d.Name] = true
				matched = append(matched, d)
			} else if !ok {
				missing = append(missing, n)
			}
		}
		return matched, missing
	}
	var required, terms []string
	for _, f := range strings.Fields(strings.ToLower(q)) {
		if r, ok := strings.CutPrefix(f, "+"); ok && r != "" {
			required = append(required, r)
		} else {
			terms = append(terms, f)
		}
	}
	type scored struct {
		d     tools.Definition
		score int
	}
	var list []scored
	for _, d := range defs {
		name, desc := strings.ToLower(d.Name), strings.ToLower(d.Description)
		// Claude Code's names count as names (TOOL-70).
		for _, cc := range builtin.ClaudeCodeNames(d.Name) {
			name += " " + strings.ToLower(cc)
		}
		ok := true
		for _, r := range required {
			if !strings.Contains(name, r) {
				ok = false
			}
		}
		if !ok {
			continue
		}
		score := len(required)
		for _, tm := range terms {
			if strings.Contains(name, tm) {
				score += 3
			}
			if strings.Contains(desc, tm) {
				score++
			}
		}
		if score == 0 {
			continue
		}
		list = append(list, scored{d, score})
	}
	sort.SliceStable(list, func(i, j int) bool {
		if list[i].score != list[j].score {
			return list[i].score > list[j].score
		}
		return list[i].d.Name < list[j].d.Name
	})
	for i := 0; i < len(list) && i < limit; i++ {
		matched = append(matched, list[i].d)
	}
	return matched, nil
}

// onSessionCompacted unloads the tools ToolSearch loaded: as in Claude
// Code their schemas leave the context with the compacted messages, and
// the next request names them (unloadedToolsNotice).
func (m *Module) onSessionCompacted(_ context.Context, env events.Envelope) {
	m.search.mu.Lock()
	defer m.search.mu.Unlock()
	m.search.init()
	var names []string
	for n := range m.search.loaded[env.SessionID] {
		names = append(names, n)
	}
	if len(names) == 0 {
		return
	}
	sort.Strings(names)
	delete(m.search.loaded, env.SessionID)
	m.search.scanned[env.SessionID] = true
	if m.search.dropped == nil {
		m.search.dropped = map[string][]string{}
	}
	m.search.dropped[env.SessionID] = names
}

// unloadedToolsNotice names, once, the tools a compaction unloaded
// (Claude Code's text).
func (m *Module) unloadedToolsNotice(_ context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	m.search.mu.Lock()
	names := m.search.dropped[info.SessionID]
	delete(m.search.dropped, info.SessionID)
	m.search.mu.Unlock()
	if len(names) == 0 {
		return "", announced, nil
	}
	return "The following tools were loaded earlier in this conversation, but their schemas are no longer in your context. A call without the schema can have wrong or missing input. Before you call one of them, use " + ToolSearchName + " with query \"select:<name>[,<name>...]\" to load its schema. Load only the tools that you need. The tools are:\n" +
		strings.Join(names, "\n"), strings.Join(names, ","), nil
}
