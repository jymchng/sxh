package extmodule

import (
	"context"
	"errors"
	"sync"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/procs"
)

// Plugin monitors (BG-20). An enabled plugin's monitors/monitors.json
// entries are started for a session through the process manager, as
// monitors with no deadline and no permission prompt (enabling the
// plugin is the consent):
//
//   - when "always" (the default): on the session's first turn in this
//     daemon run, and again on extensions.reload;
//   - when "on-skill-invoke:<skill>": the first time that skill is used
//     in the session (skill tool or a /skill command).
//
// Each entry runs at most once at a time per session: arming again
// while its monitor is active does nothing (dedupe on plugin:name).

// pluginMonitors tracks the monitors armed per session.
type pluginMonitors struct {
	mu sync.Mutex
	// active maps session + "\x00" + plugin:name to the monitor id.
	active map[string]string
}

func (pm *pluginMonitors) key(sessionID, plugin, name string) string {
	return sessionID + "\x00" + plugin + ":" + name
}

// procsManager returns the daemon's process manager, or nil.
func (m *Module) procsManager() *procs.Manager {
	if m.app == nil {
		return nil
	}
	pm, _ := m.app.Module(application.ProcsModuleName).(*application.ProcsModule)
	if pm == nil {
		return nil
	}
	return pm.Manager()
}

// armPluginMonitors starts the monitors of the snapshot's enabled
// plugins that match want ("always", or the namespaced skill for
// on-skill-invoke entries).
func (m *Module) armPluginMonitors(ctx context.Context, sessionID string, snap *snapshot, skill string) {
	if snap == nil || snap.off {
		return
	}
	mgr := m.procsManager()
	if mgr == nil {
		return
	}
	for _, e := range snap.plugins {
		if e.status != "enabled" {
			continue
		}
		p := e.p
		for _, d := range p.Monitors {
			switch {
			case skill == "" && d.When != plugins.WhenAlways:
				continue
			case skill != "" && d.Skill(p.Name) != skill:
				continue
			}
			m.armOne(ctx, mgr, sessionID, snap.workspace, p, d)
		}
	}
}

func (m *Module) armOne(ctx context.Context, mgr *procs.Manager, sessionID, workspace string, p *plugins.Plugin, d plugins.MonitorDecl) {
	k := m.monitors.key(sessionID, p.Name, d.Name)
	m.monitors.mu.Lock()
	defer m.monitors.mu.Unlock()
	if m.monitors.active == nil {
		m.monitors.active = map[string]string{}
	}
	if id := m.monitors.active[k]; id != "" {
		if rec, err := mgr.GetMonitor(ctx, id); err == nil && rec.State == procs.MonitorActive {
			return // already watching
		}
	}
	rec, err := mgr.StartMonitor(ctx, procs.MonitorSpec{
		SessionID: sessionID, Command: d.Command, Cwd: workspace,
		Env: []string{
			"SXH_PLUGIN_ROOT=" + p.Dir, "CLAUDE_PLUGIN_ROOT=" + p.Dir,
			"SXH_PROJECT_DIR=" + workspace, "CLAUDE_PROJECT_DIR=" + workspace,
		},
		Description: d.Description, Persistent: true,
	})
	if err != nil {
		lvl := m.app.Logger().Warn
		if errors.Is(err, procs.ErrClosed) {
			lvl = m.app.Logger().Debug
		}
		lvl("extensions: plugin monitor not started", "session", sessionID, "plugin", p.Name, "monitor", d.Name, "err", err)
		return
	}
	m.app.Logger().Info("extensions: plugin monitor started", "session", sessionID, "plugin", p.Name, "monitor", d.Name, "monitor_id", rec.ID)
	m.monitors.active[k] = rec.ID
}
