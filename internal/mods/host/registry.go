package host

import (
	"context"
	"sync"

	"github.com/sxh-io/sxh/internal/plugins"
)

// Sources lists where a root session's hooks modules come from, in
// load order (Claude Code: installed plugins, then --plugin-dir and
// CLAUDE_CODE_PLUGIN_DIRS folders, skills folders, then the session's
// dev-mods folder).
type Sources struct {
	Installed  []*plugins.Plugin // enabled installed plugins
	PluginDirs []string          // --plugin-dir folders, then plugins.EnvPluginDirs
	SkillsDirs []*plugins.Plugin // <config>/skills/<name>, <project>/.claude/skills/<name>
	ConfigDir  string            // for the dev-mods folder
	SessionID  string
	// Interactive sessions hot-reload --plugin-dir folders (and draw
	// their rows); headless ones only with CLAUDE_CODE_PLUGIN_DIR_WATCH.
	Interactive bool
	// Prepend and Append are the managed settings prependPlugins and
	// appendPlugins (names or ids).
	Prepend, Append []string
	// Options are the settings' pluginConfigs[<plugin>].options.
	Options map[string]map[string]any
	// Safe is --bare / --safe-mode: no plugin code loads (built-ins
	// still do).
	Safe    bool
	Builtin []*plugins.Plugin
}

// Collect lists the specs of every hooks module of a session, a plugin
// name loading once (the first source wins, as a --plugin-dir plugin
// replaces an installed one of the same name: later sources replace
// earlier ones).
func Collect(src Sources) ([]ModSpec, []plugins.Problem) {
	var refs []plugins.ModuleRef
	var probs []plugins.Problem
	add := func(r []plugins.ModuleRef, p []plugins.Problem) {
		refs = append(refs, r...)
		probs = append(probs, p...)
	}
	add(plugins.ModuleRefs(src.Builtin, plugins.ModuleBuiltin, false))
	if !src.Safe {
		add(plugins.ModuleRefs(src.Installed, plugins.ModuleInstalled, false))
		watch := src.Interactive || plugins.PluginDirWatch()
		for _, d := range src.PluginDirs {
			list, p := plugins.PluginDirPlugins(d, "session")
			probs = append(probs, p...)
			add(plugins.ModuleRefs(list, plugins.ModulePluginDir, watch))
		}
		add(plugins.ModuleRefs(src.SkillsDirs, plugins.ModuleSkillsDir, true))
		add(plugins.DevMods(src.ConfigDir, src.SessionID))
	}
	byName := map[string]int{}
	var out []ModSpec
	for _, r := range refs {
		s := SpecFrom(r, plugins.ModuleTier(r, src.Prepend, src.Append))
		if r.Plugin != nil {
			opts, err := plugins.ModuleOptions(r.Plugin, src.Options[r.Name])
			if err != nil {
				probs = append(probs, plugins.Problem{Path: r.Root, Message: r.Name + ": hooks module did not load: " + err.Error()})
				continue
			}
			s.Options = opts
		}
		if i, ok := byName[r.Name]; ok {
			out[i] = s
			continue
		}
		byName[r.Name] = len(out)
		out = append(out, s)
	}
	return out, probs
}

// Registry holds the mod host of each root session (subagent sessions
// raise their events into the root's host, with agentId).
type Registry struct {
	mu    sync.Mutex
	hosts map[string]*Host
}

// Sessions is the daemon's registry.
var Sessions = &Registry{hosts: map[string]*Host{}}

// Open makes the host of a root session, loads specs and returns it with
// the mods that did not load. An open host is returned as is.
func (r *Registry) Open(ctx context.Context, sessionID string, cfg Config, specs []ModSpec) (*Host, []*LoadError) {
	r.mu.Lock()
	if h, ok := r.hosts[sessionID]; ok {
		r.mu.Unlock()
		return h, nil
	}
	h := New(cfg)
	r.hosts[sessionID] = h
	r.mu.Unlock()
	return h, h.Load(ctx, specs)
}

// Get is a root session's host, nil when it has none.
func (r *Registry) Get(sessionID string) *Host {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.hosts[sessionID]
}

// Move gives an open host to another session id (/clear: the mods stay
// loaded; the caller runs session.end and resets $.state first).
func (r *Registry) Move(from, to string, s SessionInfo) *Host {
	r.mu.Lock()
	h := r.hosts[from]
	if h != nil {
		delete(r.hosts, from)
		r.hosts[to] = h
	}
	r.mu.Unlock()
	if h != nil {
		h.SetSession(s)
	}
	return h
}

// Close runs session.end and drops the host.
func (r *Registry) Close(ctx context.Context, sessionID, reason string) {
	r.mu.Lock()
	h := r.hosts[sessionID]
	delete(r.hosts, sessionID)
	r.mu.Unlock()
	if h != nil {
		h.End(ctx, reason)
		h.Close()
	}
}
