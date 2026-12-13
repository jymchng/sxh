package extmodule

import (
	"sort"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// The prompt-cache gate of /reload-plugins (Claude Code 2.1.337 `uAe`,
// `ne`, `C6l`): a reload that adds or removes plugin MCP servers
// changes the tools of the next request, so a conversation whose
// requests carry every tool definition (tool search off) would be read
// again in full. Claude Code then leaves the change pending and says
//
//	This reload changes MCP tools (<server>|N MCP servers) — your next
//	message will re-read the whole conversation instead of using the
//	cache. Run /reload-plugins --force to apply.
//
// sxh re-reads extension files on its own, so the gate sits where a
// workspace's snapshot is replaced: when the fresh snapshot's plugin
// MCP servers differ from the ones in effect and a session of the
// workspace would lose its cache, the servers in effect stay (the rest
// of the snapshot is the fresh one) until extensions.reload is called
// with force, or without hold_on_cache_impact. Skills, hooks, agents
// and commands never change the tool definitions and apply at once.
// The LSP part of Claude Code's check does not apply (no LSP in sxh).

// pluginMCPState is the plugin MCP server set in effect for one
// snapshot key, and what a held reload would change.
type pluginMCPState struct {
	applied []serverEntry
	added   []string
	removed []string
}

// heldReload is what a snapshot holds back.
type heldReload struct {
	added, removed []string
}

func pluginServers(all []serverEntry) []serverEntry {
	var out []serverEntry
	for _, e := range all {
		if e.cfg.Scope == mcp.ScopePlugin {
			out = append(out, e)
		}
	}
	return out
}

// pluginServerLabel is the server's own name, without the plugin
// prefix of its pooled name (Claude Code shows the part after
// "plugin:<plugin>:").
func pluginServerLabel(e serverEntry) string {
	if rest, ok := strings.CutPrefix(e.cfg.Name, "plugin_"+e.cfg.Plugin+"_"); ok && rest != "" {
		return rest
	}
	return e.cfg.Name
}

func diffPluginServers(old, cur []serverEntry) (added, removed []string) {
	in := func(list []serverEntry, name string) bool {
		for _, e := range list {
			if e.cfg.Name == name {
				return true
			}
		}
		return false
	}
	for _, e := range cur {
		if !in(old, e.cfg.Name) {
			added = append(added, pluginServerLabel(e))
		}
	}
	for _, e := range old {
		if !in(cur, e.cfg.Name) {
			removed = append(removed, pluginServerLabel(e))
		}
	}
	sort.Strings(added)
	sort.Strings(removed)
	return added, removed
}

// cacheImpact reports whether a session of the snapshot key sends its
// tool definitions in full and has made a request: its latch says its
// requests did not declare ToolSearch (mcp_toolsearch.go). A session
// that has made no request has no cache to lose.
func (m *Module) cacheImpact(key string) bool {
	for _, sid := range m.sessionsOf(key) {
		if declared, known := m.search.declared(sid); known && !declared {
			return true
		}
	}
	return false
}

// holdPluginMCP is called with a freshly loaded snapshot before it
// replaces the cached one. It keeps the plugin MCP servers in effect
// when replacing them would cost a session its prompt cache.
func (m *Module) holdPluginMCP(key string, snap *snapshot) {
	if snap.off {
		return
	}
	fresh := pluginServers(snap.servers)
	m.mu.Lock()
	st := m.pluginMCP[key]
	m.mu.Unlock()
	if st == nil {
		m.setPluginMCP(key, &pluginMCPState{applied: fresh})
		return
	}
	added, removed := diffPluginServers(st.applied, fresh)
	if len(added)+len(removed) == 0 || !m.cacheImpact(key) {
		m.setPluginMCP(key, &pluginMCPState{applied: fresh})
		return
	}
	var servers []serverEntry
	for _, e := range snap.servers {
		if e.cfg.Scope != mcp.ScopePlugin {
			servers = append(servers, e)
		}
	}
	servers = append(servers, st.applied...)
	sort.SliceStable(servers, func(i, j int) bool { return servers[i].cfg.Name < servers[j].cfg.Name })
	snap.servers = servers
	snap.held = &heldReload{added: added, removed: removed}
	m.setPluginMCP(key, &pluginMCPState{applied: st.applied, added: added, removed: removed})
}

func (m *Module) setPluginMCP(key string, st *pluginMCPState) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.pluginMCP == nil {
		m.pluginMCP = map[string]*pluginMCPState{}
	}
	m.pluginMCP[key] = st
}

// releasePluginMCP forgets the set in effect: the next snapshot of the
// key takes the plugin MCP servers as they are on disk.
func (m *Module) releasePluginMCP(key string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.pluginMCP, key)
}

// ReloadCacheWarning is Claude Code's sentence for a held reload
// (2.1.337 `C6l`; the LSP clause is not applicable).
func ReloadCacheWarning(added, removed []string) string {
	all := append(append([]string{}, added...), removed...)
	if len(all) == 0 {
		return ""
	}
	what := strconv.Itoa(len(all)) + " MCP servers"
	if len(all) == 1 {
		what = all[0]
	}
	return "This reload changes MCP tools (" + what + ") — your next message will re-read the whole conversation instead of using the cache. Run /reload-plugins --force to apply."
}

func cacheImpactOf(h *heldReload) *dto.ExtCacheImpact {
	if h == nil {
		return nil
	}
	ci := &dto.ExtCacheImpact{MCPServersAdded: h.added, MCPServersRemoved: h.removed}
	if ci.MCPServersAdded == nil {
		ci.MCPServersAdded = []string{}
	}
	if ci.MCPServersRemoved == nil {
		ci.MCPServersRemoved = []string{}
	}
	return ci
}
