package extmodule

import (
	"context"
	"log/slog"
	"strconv"
	"time"

	"github.com/sxh-io/sxh/internal/plugins/market"
	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// Plugin auto-update (Claude Code 2.1.337 `te`, `H`, `Pt`; knowledge
// 07). Claude Code refreshes the marketplaces that auto-update and
// updates their installed plugins when it starts, then says
// "Plugin updated: <name>" with " · reloaded for this session" when the
// running session took the update and " · Run /reload-plugins to apply"
// when it did not. The daemon runs the pass once per workspace, when the
// workspace's first session appears, in the background.

// autoUpdatePendingFor is how long plugin.marketplace.list still
// reports a finished pass (a client that attached after the event).
const autoUpdatePendingFor = time.Minute

// autoUpdateTimeout bounds one pass (git pulls and clones).
const autoUpdateTimeout = 5 * time.Minute

// A session that was not listening when the pass ended (a client still
// attaching) gets the event again: at most autoUpdateResends times,
// autoUpdateResendGap apart, while the pass is fresh. Clients tell the
// repeats by the id.
const (
	autoUpdateResends   = 3
	autoUpdateResendGap = 3 * time.Second
)

type autoUpdateState struct {
	done   time.Time
	result *dto.PluginAutoUpdated
	counts dto.ExtCounts
	sent   map[string]autoUpdateSent
}

type autoUpdateSent struct {
	n    int
	last time.Time
}

// autoUpdateOnce starts the workspace's auto-update pass the first time
// a session of it is seen.
func (m *Module) autoUpdateOnce(ctx context.Context, sessionID, workspace string) {
	// The pass also downloads the plugins the user's enabledPlugins name
	// and this machine lacks, whether or not auto-update is on.
	if m.userDir == "" || workspace == "" {
		return
	}
	m.mu.Lock()
	if m.autoUpdate == nil {
		m.autoUpdate = map[string]*autoUpdateState{}
	}
	if st := m.autoUpdate[workspace]; st != nil || m.closed {
		var again *dto.PluginAutoUpdated
		var counts dto.ExtCounts
		if st != nil && st.result != nil && sessionID != "" && time.Since(st.done) <= autoUpdatePendingFor {
			if sent := st.sent[sessionID]; sent.n < autoUpdateResends && time.Since(sent.last) >= autoUpdateResendGap {
				st.sent[sessionID] = autoUpdateSent{n: sent.n + 1, last: time.Now()}
				r := *st.result
				again, counts = &r, st.counts
			}
		}
		m.mu.Unlock()
		if again != nil {
			m.emitAutoUpdated(ctx, sessionID, workspace, counts, again)
		}
		return
	}
	m.autoUpdate[workspace] = &autoUpdateState{}
	m.mu.Unlock()
	trusted := m.trusted(ctx, workspace)
	bg, cancel := context.WithTimeout(context.WithoutCancel(ctx), autoUpdateTimeout)
	go func() {
		defer cancel()
		m.runAutoUpdate(bg, workspace, trusted)
	}()
}

// runAutoUpdate is one pass for a workspace.
func (m *Module) runAutoUpdate(ctx context.Context, workspace string, trusted bool) *dto.PluginAutoUpdated {
	mk := m.marketFor(workspace, trusted)
	if mk == nil {
		return nil
	}
	m.installUserEnabled(ctx, mk, workspace, trusted)
	up := mk.AutoUpdate(ctx)
	if len(up.Plugins) == 0 {
		return nil
	}
	// Every workspace may load the updated plugins (user installs).
	m.invalidate("")
	snap := m.snapshotFor(ctx, workspace, mcpSel{}, true)
	res := &dto.PluginAutoUpdated{
		ID:      strconv.FormatInt(time.Now().UnixNano(), 36),
		Plugins: up.Plugins, Notice: market.AutoUpdateNotice(up.Plugins),
		Suffix: market.AutoUpdateReloaded, Applied: true,
	}
	if snap.held != nil {
		// The update changes the plugin MCP servers of a conversation
		// that would lose its prompt cache: it waits (reload_hold.go).
		res.Suffix, res.Applied = market.AutoUpdatePending, false
	}
	sids := m.sessionsOf(workspace)
	m.mu.Lock()
	if st := m.autoUpdate[workspace]; st != nil {
		st.done, st.result, st.counts, st.sent = time.Now(), res, countsOf(snap), map[string]autoUpdateSent{}
		for _, sid := range sids {
			st.sent[sid] = autoUpdateSent{n: 1, last: st.done}
		}
	}
	m.mu.Unlock()
	for _, sid := range sids {
		if res.Applied {
			// Reloaded for the session: its plugin agents are read
			// again (Claude Code's in-session reload).
			m.reloadPluginAgents(ctx, sid)
		}
		m.emitAutoUpdated(ctx, sid, workspace, countsOf(snap), res)
	}
	return res
}

// installUserEnabled downloads the plugins that the user's own
// enabledPlugins turn on and that are not installed on this machine
// (Claude Code 2.1.347: its background fetch after start-up, skipped
// while the folder is not trusted: "Trust not accepted for current
// directory - skipping plugin installations"). The sessions of the
// workspace then load them: extensions.reloaded, reason
// "plugin_user_enabled_install".
func (m *Module) installUserEnabled(ctx context.Context, mk *market.Market, workspace string, trusted bool) []string {
	if !trusted {
		return nil
	}
	res := mk.InstallUserEnabled(ctx)
	if res.Held != "" {
		slog.Debug(res.Held)
	}
	for id, why := range res.Skipped {
		slog.Debug("Not fetching external plugin " + id + why)
	}
	if len(res.Plugins) == 0 && len(res.Marketplaces) == 0 {
		return nil
	}
	for _, id := range res.Plugins {
		slog.Debug("Fetching external plugin " + id + " into the cache")
	}
	// Every workspace may load them (user installs).
	m.invalidate("")
	snap := m.snapshotFor(ctx, workspace, mcpSel{}, true)
	for _, sid := range m.sessionsOf(workspace) {
		if snap.held == nil {
			m.reloadPluginAgents(ctx, sid)
		}
		m.app.Events().Ephemeral(ctx, sid, EventExtensionsReloaded, map[string]any{
			"reason": "plugin_user_enabled_install", "workspace": workspace, "counts": countsOf(snap), "installed": res.Plugins,
		})
	}
	return res.Plugins
}

func (m *Module) emitAutoUpdated(ctx context.Context, sessionID, workspace string, counts dto.ExtCounts, res *dto.PluginAutoUpdated) {
	m.app.Events().Ephemeral(ctx, sessionID, EventExtensionsReloaded, map[string]any{
		"reason": "plugin_autoupdate", "workspace": workspace, "counts": counts, "auto_updated": res,
	})
}

// pendingAutoUpdate is the workspace's finished pass while it is fresh.
func (m *Module) pendingAutoUpdate(workspace string) *dto.PluginAutoUpdated {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.autoUpdate[workspace]
	if st == nil || st.result == nil || time.Since(st.done) > autoUpdatePendingFor {
		return nil
	}
	r := *st.result
	return &r
}
