package extmodule

import (
	"context"

	"github.com/sxh-io/sxh/internal/plugins"
)

// ModPlugins lists the plugins whose hooks modules a session's mod host
// loads (internal/application/mods_host.go): the enabled installed
// plugins, and the skills-folder plugins (<name>@skills-dir), each in
// the order the session's snapshot lists them. The session's own
// --plugin-dir plugins are left out: the mod host reads those folders
// itself, as hot-reloaded sources. off is true when the session's
// extensions are off (safe mode, or the daemon's switch).
func (m *Module) ModPlugins(ctx context.Context, sessionID string) (installed, skillsDirs []*plugins.Plugin, off bool) {
	snap, err := m.view(ctx, sessionID, false)
	if err != nil || snap == nil {
		return nil, nil, true
	}
	if snap.off {
		return nil, nil, true
	}
	for _, e := range snap.plugins {
		if e.status != "enabled" || e.p.Scope == ScopeSession {
			continue
		}
		if e.p.Marketplace == plugins.SkillsDirMarketplace {
			skillsDirs = append(skillsDirs, e.p)
			continue
		}
		installed = append(installed, e.p)
	}
	return installed, skillsDirs, false
}

// UserDir is the user configuration folder the extensions read (the
// config home: ~/.sxh, the configured extensions.user_dir, or
// SXH_EXTENSIONS_USER_DIR); "" under go test without one.
func (m *Module) UserDir() string { return m.userDir }
