package extmodule

import (
	"context"
	"sync"

	"github.com/sxh-io/sxh/internal/agents"
)

// agentDefsCache holds the plugin agent definitions of each session
// tree as read at its first use (OWN-059). Claude Code 2.1.337 keeps a
// plugin's agent files as read at start-up (`vTt`: `d.agents ??=` the
// load, in the process's plugin registry) and reads them again only when
// that is cleared (`Fpr`): by /reload-plugins (refreshActivePlugins
// clears every plugin cache), and so by what runs it for the user (the
// /plugin menu closing after a switch, an install that activates, an
// in-session plugin auto-update). A file edited or deleted meanwhile
// takes effect only then. sxh re-reads the other plugin parts on its
// workspace snapshot (snapshotTTL); only the agent definitions are held
// here. The tree's root session owns the entry (a subagent sees what its
// main session read, as Claude Code's subagents share the process).
type agentDefsCache struct {
	mu sync.Mutex
	// by owner (root session id), then by list key (workspace or
	// session plugins).
	byOwner map[string]map[string][]agents.Definition
	// onChange is told after every change (the prompt state, PERF-DMN-10).
	onChange func()
}

func (c *agentDefsCache) changed() {
	if c.onChange != nil {
		c.onChange()
	}
}

// get returns the definitions owner holds under key, reading them with
// read the first time. owner "" (no session) reads them every time.
func (c *agentDefsCache) get(owner, key string, read func() []agents.Definition) []agents.Definition {
	if owner == "" {
		return read()
	}
	c.mu.Lock()
	if defs, ok := c.byOwner[owner][key]; ok {
		c.mu.Unlock()
		return defs
	}
	c.mu.Unlock()
	defs := read()
	c.mu.Lock()
	defer c.mu.Unlock()
	if held, ok := c.byOwner[owner][key]; ok {
		return held // read meanwhile by another caller: the first stands
	}
	if c.byOwner == nil {
		c.byOwner = map[string]map[string][]agents.Definition{}
	}
	if c.byOwner[owner] == nil {
		c.byOwner[owner] = map[string][]agents.Definition{}
	}
	c.byOwner[owner][key] = defs
	defer c.changed()
	return defs
}

// drop forgets what owner holds: its next use reads the files again.
func (c *agentDefsCache) drop(owner string) {
	defer c.changed()
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.byOwner, owner)
}

// agentDefsOwner is the session tree a session's plugin agents are held
// for: its root session ("" without a session).
func (m *Module) agentDefsOwner(ctx context.Context, sessionID string) string {
	if sessionID == "" {
		return ""
	}
	return m.mcpOwner(ctx, sessionID)
}

// reloadPluginAgents makes a session tree read its plugin agents again
// (/reload-plugins, an applied plugin auto-update).
func (m *Module) reloadPluginAgents(ctx context.Context, sessionID string) {
	if owner := m.agentDefsOwner(ctx, sessionID); owner != "" {
		m.agentDefs.drop(owner)
	}
}
