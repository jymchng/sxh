package extmodule

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/plugins"
)

// Session plugins (Claude Code's --plugin-dir, --plugin-dir-no-mcp and
// --plugin-url): plugin directories given to one session, loaded for it
// and its subagents only, enabled without `sxh plugin enable`. A
// directory holding a plugin manifest is one plugin; any other
// directory is a folder of plugins (each child loads). The plugins of
// ConfigPluginDirsNoMCP load without their MCP servers. Feature
// "session_plugins".
const (
	// ConfigPluginDirs holds the directories, one absolute path per line.
	ConfigPluginDirs = "plugin_dirs"
	// ConfigPluginDirsNoMCP is the same, for plugins whose MCP servers
	// are left out.
	ConfigPluginDirsNoMCP = "plugin_dirs_no_mcp"
	// ScopeSession is the scope of a session plugin.
	ScopeSession = "session"
)

// splitDirs reads a ConfigPluginDirs value.
func splitDirs(v string) []string {
	var out []string
	for _, l := range strings.Split(v, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// validatePluginDirs vets a ConfigPluginDirs value: absolute paths of
// existing directories.
func validatePluginDirs(v string) error {
	for _, d := range splitDirs(v) {
		if !filepath.IsAbs(d) {
			return fmt.Errorf("plugin directory %q is not an absolute path", d)
		}
		if st, err := os.Stat(d); err != nil || !st.IsDir() {
			return fmt.Errorf("plugin directory %s does not exist", d)
		}
	}
	return nil
}

// loadPluginDir loads a plugin directory, or each plugin of a folder of
// plugins.
func loadPluginDir(dir string) ([]*plugins.Plugin, []plugins.Problem) {
	if hasManifest(dir) {
		p, err := plugins.Load(dir, ScopeSession)
		if err != nil {
			return nil, []plugins.Problem{{Path: dir, Message: err.Error()}}
		}
		return []*plugins.Plugin{p}, nil
	}
	list, probs := plugins.Discover(dir, ScopeSession)
	if len(list) == 0 && len(probs) == 0 {
		probs = append(probs, plugins.Problem{Path: dir, Message: "no plugin found (no " + plugins.ManifestName + ")"})
	}
	return list, probs
}

func hasManifest(dir string) bool {
	for _, p := range []string{filepath.Join(dir, plugins.ManifestName), filepath.Join(dir, ".claude-plugin", plugins.ManifestName)} {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return true
		}
	}
	return false
}

// sessionPlugins adds the selection's session plugins to the snapshot
// and to enabled; a session plugin replaces an enabled plugin of the
// same name.
func (m *Module) sessionPlugins(snap *snapshot, sel mcpSel, enabled []*plugins.Plugin, problem func(path, msg string)) []*plugins.Plugin {
	add := func(dirs []string, noMCP bool) {
		for _, d := range dirs {
			list, probs := loadPluginDir(d)
			for _, p := range probs {
				problem(p.Path, p.Message)
			}
			for _, p := range list {
				if noMCP {
					c := *p
					c.MCPServers = nil
					p = &c
				}
				for i, e := range enabled {
					if e.Name == p.Name {
						enabled = append(enabled[:i:i], enabled[i+1:]...)
						problem(e.Dir, "plugin "+p.Name+" is replaced by the session's --plugin-dir "+d)
						break
					}
				}
				for i := range snap.plugins {
					if snap.plugins[i].p.Name == p.Name && snap.plugins[i].status == "enabled" {
						snap.plugins[i].status = "disabled"
					}
				}
				enabled = append(enabled, p)
				snap.plugins = append(snap.plugins, pluginEntry{p: p, status: "enabled"})
			}
		}
	}
	add(splitDirs(sel.plugins), false)
	add(splitDirs(sel.pluginsNoMCP), true)
	return enabled
}

// sessionPluginAgents are the agents of a session's own plugins (the
// workspace's plugin agents come from pluginAgents).
func (m *Module) sessionPluginAgents(ctx context.Context, sessionID, workspaceRoot string) []agents.Definition {
	if sessionID == "" {
		return nil
	}
	// Held per session tree until /reload-plugins, as the workspace's
	// plugin agents (agentDefsCache).
	return m.agentDefs.get(m.agentDefsOwner(ctx, sessionID), "s\x00"+sessionID+"\x00"+workspaceRoot, func() []agents.Definition {
		return m.readSessionPluginAgents(ctx, sessionID, workspaceRoot)
	})
}

// readSessionPluginAgents reads the agent files of a session's own
// plugins.
func (m *Module) readSessionPluginAgents(ctx context.Context, sessionID, workspaceRoot string) []agents.Definition {
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil {
		return nil
	}
	sel := m.selection(ctx, sessionID, sess.Config)
	if sel.plugins == "" && sel.pluginsNoMCP == "" {
		return nil
	}
	snap := m.viewFor(ctx, sessionID, workspaceRoot, sess.Config, false)
	if snap.off {
		return nil
	}
	var out []agents.Definition
	for _, e := range snap.plugins {
		if e.status == "enabled" && e.p.Scope == ScopeSession {
			out = append(out, pluginAgentDefs(e.p, plugins.ContentOptions(e.p, m.pluginConfigs(ctx, workspaceRoot)))...)
		}
	}
	return out
}
