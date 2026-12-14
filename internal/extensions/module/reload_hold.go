package extmodule

import (
	"sort"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/hooks"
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
// workspace would lose its cache, the plugin parts in effect stay (their
// MCP servers, commands, skills, hooks and agents; the user's and the
// project's own files keep the fresh ones) until extensions.reload is
// called with force, or without hold_on_cache_impact, or finds the
// impact gone. Claude Code 2.1.337 does not reload at all then: the
// interactive /reload-plugins returns the warning before
// refreshActivePlugins (`u9`), the SDK reload_plugins answers held after
// `holdReload()`, and while `reloadHeld` is set its background reloads
// (account plugins, headless MCP refresh) wait; the next reload that
// runs applies everything (OWN-061).
// The LSP part of Claude Code's check does not apply (no LSP in sxh).

// pluginMCPState is the plugin MCP server set in effect for one
// snapshot key, and what a held reload would change.
type pluginMCPState struct {
	applied []serverEntry
	// parts are the plugin parts in effect with applied; held is set
	// while a reload is held back.
	parts   pluginParts
	held    bool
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
// replaces the cached one. When replacing the plugin MCP servers would
// cost a session its prompt cache, the plugin parts in effect stay:
// their MCP servers, and also the plugins, their commands, skills,
// hooks and agents (OWN-061: Claude Code's held /reload-plugins
// changes nothing). Once held, a rescan keeps holding (Claude Code's
// reloadHeld stops its own background reloads); a reload (recheck:
// extensions.reload, a plugin auto-update) weighs the cache impact
// again, and releasePluginMCP lets the next snapshot apply everything.
func (m *Module) holdPluginMCP(key string, snap *snapshot, recheck bool) {
	if snap.off {
		return
	}
	fresh := pluginServers(snap.servers)
	m.mu.Lock()
	st := m.pluginMCP[key]
	m.mu.Unlock()
	apply := func() {
		m.setPluginMCP(key, &pluginMCPState{applied: fresh, parts: partsOf(snap)})
	}
	if st == nil {
		apply()
		return
	}
	added, removed := diffPluginServers(st.applied, fresh)
	sticky := st.held && !recheck
	if !sticky && (len(added)+len(removed) == 0 || !m.cacheImpact(key)) {
		apply()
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
	st.parts.applyTo(snap)
	snap.held = &heldReload{added: added, removed: removed}
	m.setPluginMCP(key, &pluginMCPState{applied: st.applied, parts: st.parts, held: true, added: added, removed: removed})
}

// pluginParts are the parts of a snapshot that its enabled plugins
// provide (besides their MCP servers): what a held reload keeps.
type pluginParts struct {
	plugins      []pluginEntry
	commands     []extensions.Command
	skills       []extensions.Skill
	hooks        []hooks.Hook
	heldHooks    []hooks.Hook
	heldPost     map[string]bool
	pluginErrors int
}

func partsOf(s *snapshot) pluginParts {
	p := pluginParts{plugins: s.plugins, heldHooks: s.heldHooks, heldPost: s.heldPost, pluginErrors: s.pluginErrors}
	for _, c := range s.commands {
		if pluginOf(c.Source) != "" {
			p.commands = append(p.commands, c)
		}
	}
	for _, sk := range s.skills {
		if pluginOf(sk.Source) != "" {
			p.skills = append(p.skills, sk)
		}
	}
	for _, h := range s.hooks {
		if h.Plugin != "" {
			p.hooks = append(p.hooks, h)
		}
	}
	return p
}

// applyTo puts the parts into a fresh snapshot in place of its own
// plugin parts.
func (p pluginParts) applyTo(s *snapshot) {
	commands := s.commands[:0:0]
	for _, c := range s.commands {
		if pluginOf(c.Source) == "" {
			commands = append(commands, c)
		}
	}
	s.commands = append(commands, p.commands...)
	sort.SliceStable(s.commands, func(i, j int) bool { return s.commands[i].Name < s.commands[j].Name })
	skills := s.skills[:0:0]
	for _, sk := range s.skills {
		if pluginOf(sk.Source) == "" {
			skills = append(skills, sk)
		}
	}
	s.skills = append(skills, p.skills...)
	sort.SliceStable(s.skills, func(i, j int) bool { return s.skills[i].Name < s.skills[j].Name })
	hs := s.hooks[:0:0]
	for _, h := range s.hooks {
		if h.Plugin == "" {
			hs = append(hs, h)
		}
	}
	s.hooks = append(hs, p.hooks...)
	s.plugins, s.heldHooks, s.heldPost, s.pluginErrors = p.plugins, p.heldHooks, p.heldPost, p.pluginErrors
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
