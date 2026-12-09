package extmodule

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/sxhhome"
)

// Plugin usage, as Claude Code 2.1.339 keeps it in its global state file:
// "pluginUsage": {"<name>@<marketplace>": {"usageCount": n,
// "lastUsedAt": <unix ms>, "lastUsedNumStartups": <numStartups then>}}.
// An entry is seeded (lastUsedAt now, usageCount unchanged) when the
// plugin is enabled and when an enabled plugin has none yet, and counted
// when one of its skills, commands, agents, hooks or MCP tools and
// resources runs. /plugin's Installed tab lists an enabled plugin under
// "Not used recently" when it was last used at least 14 days and 10
// starts of the terminal client ago (measured live on 2.1.339). A
// plugin outside a marketplace is keyed by its name.

const pluginUsageKey = "pluginUsage"

// PluginUsage is one plugin's entry.
type PluginUsage struct {
	UsageCount          int   `json:"usageCount"`
	LastUsedAt          int64 `json:"lastUsedAt"`
	LastUsedNumStartups int   `json:"lastUsedNumStartups"`
}

// pluginUsageID is the key of a plugin's entry.
func pluginUsageID(info dto.PluginInfo) string {
	if info.ID != "" {
		return info.ID
	}
	return info.Name
}

// updatePluginUsage changes the entries of ids: fn gets each entry (zero
// when absent) and whether it existed, and reports whether to keep the
// change. numStartups is the client's start count at that moment.
func (m *Module) updatePluginUsage(ids []string, fn func(u *PluginUsage, existed bool, numStartups int) bool) {
	if len(ids) == 0 || !m.Home.Valid() {
		return
	}
	err := m.Home.UpdateGlobal(func(g *sxhhome.Global) error {
		usage := map[string]PluginUsage{}
		_ = json.Unmarshal(g.Raw(pluginUsageKey), &usage)
		changed := false
		for _, id := range ids {
			u, ok := usage[id]
			if fn(&u, ok, g.NumStartups) {
				usage[id] = u
				changed = true
			}
		}
		if !changed {
			return nil
		}
		raw, err := json.Marshal(usage)
		if err != nil {
			return err
		}
		g.SetRaw(pluginUsageKey, raw)
		return nil
	})
	if err != nil {
		m.app.Logger().Debug("extensions: plugin usage not recorded", "plugins", ids, "err", err)
	}
}

// pluginUsage reads the usage of every plugin and the client's start
// count.
func (m *Module) pluginUsage() (map[string]PluginUsage, int) {
	usage := map[string]PluginUsage{}
	if !m.Home.Valid() {
		return usage, 0
	}
	g, err := m.Home.ReadGlobal()
	if err != nil || g == nil {
		return usage, 0
	}
	_ = json.Unmarshal(g.Raw(pluginUsageKey), &usage)
	return usage, g.NumStartups
}

// touchPluginUsage seeds the entries of plugins just enabled: Claude Code
// refreshes lastUsedAt on enable even without a use.
func (m *Module) touchPluginUsage(infos ...dto.PluginInfo) {
	var ids []string
	for _, info := range infos {
		if info.Status == "enabled" {
			ids = append(ids, pluginUsageID(info))
		}
	}
	now := time.Now().UnixMilli()
	m.updatePluginUsage(ids, func(u *PluginUsage, _ bool, n int) bool {
		u.LastUsedAt, u.LastUsedNumStartups = now, n
		return true
	})
}

// withPluginUsage fills the usage of plugin.list's rows, first seeding
// the enabled plugins that have no entry (Claude Code's backfill).
func (m *Module) withPluginUsage(res *dto.PluginListResult) {
	usage, _ := m.pluginUsage()
	var missing []string
	for _, info := range res.Plugins {
		if _, ok := usage[pluginUsageID(info)]; !ok && info.Status == "enabled" {
			missing = append(missing, pluginUsageID(info))
		}
	}
	if len(missing) > 0 {
		now := time.Now().UnixMilli()
		m.updatePluginUsage(missing, func(u *PluginUsage, existed bool, n int) bool {
			if existed {
				return false
			}
			u.LastUsedAt, u.LastUsedNumStartups = now, n
			return true
		})
	}
	usage, startups := m.pluginUsage()
	res.NumStartups = startups
	for i, info := range res.Plugins {
		if u, ok := usage[pluginUsageID(info)]; ok {
			res.Plugins[i].UsageCount, res.Plugins[i].LastUsedAt, res.Plugins[i].LastUsedNumStartups = u.UsageCount, u.LastUsedAt, u.LastUsedNumStartups
		}
	}
}

// notePluginUsed counts one use of the plugin called name in the
// session's workspace (one of its skills, commands, agents, hooks or MCP
// tools ran).
func (m *Module) notePluginUsed(ctx context.Context, sessionID, name string) {
	if name == "" {
		return
	}
	if snap := m.sessionView(ctx, sessionID); snap != nil {
		m.notePluginsUsed(snap, name)
	}
}

// notePluginsUsed counts one use of each enabled plugin of snap named in
// names, as Claude Code does whenever a slash command, skill, agent, MCP
// tool or resource, or hook that a plugin delivers is dispatched.
func (m *Module) notePluginsUsed(snap *snapshot, names ...string) {
	var ids []string
	for _, e := range snap.plugins {
		if e.status == "enabled" && slices.Contains(names, e.p.Name) && !slices.Contains(ids, e.p.ID()) {
			ids = append(ids, e.p.ID())
		}
	}
	now := time.Now().UnixMilli()
	m.updatePluginUsage(ids, func(u *PluginUsage, _ bool, n int) bool {
		u.UsageCount++
		u.LastUsedAt, u.LastUsedNumStartups = now, n
		return true
	})
}

// noteServerUsed counts a use of the plugin whose MCP server was called
// (a tool or a resource of a plugin-scoped server).
func (m *Module) noteServerUsed(ctx context.Context, sessionID, workspace, server string) {
	if st, ok := m.pool.State(workspace, server); ok && st.Plugin != "" {
		m.notePluginUsed(ctx, sessionID, st.Plugin)
	}
}

// pluginOfAgent is the plugin of a plugin agent type ("<plugin>:<agent>").
func pluginOfAgent(agentType string) string {
	name, _, ok := strings.Cut(agentType, ":")
	if !ok {
		return ""
	}
	return name
}
