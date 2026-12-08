package application

import (
	"context"
	"os/user"
	"path/filepath"
	"sync"

	"github.com/sxh-io/sxh/internal/bundledskills"
	"github.com/sxh-io/sxh/internal/design"
	extpkg "github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
)

// DesignSync (docs/configuration.md, "DesignSync"): Claude Code's
// DesignSync tool on a local design store (internal/design). The
// designSync setting turns it on; designSync.dir names the store's
// folder (default <data_dir>/design).

// DesignModuleName names the DesignSync module.
const DesignModuleName = "design"

const settingDesignSync = "designSync"

func init() { RegisterModule(DesignModuleName, func() Module { return &DesignModule{} }) }

// DesignModule offers DesignSync to sessions whose settings turn it on.
type DesignModule struct {
	s     *Services
	mu    sync.Mutex
	plans map[string]*design.Plans
}

// Name implements Module.
func (m *DesignModule) Name() string { return DesignModuleName }

// Init implements Module.
func (m *DesignModule) Init(s *Services) error {
	m.s = s
	m.plans = map[string]*design.Plans{}
	s.RegisterToolProvider(m.toolProvider)
	// Claude Code's /design-sync, offered with the tool (its isEnabled
	// is the DesignSync gate).
	extpkg.RegisterBundledSkill(extpkg.BundledSkill{
		Skill: bundledskills.DesignSync(), Files: bundledskills.DesignSyncFiles(),
		Enabled: func(ctx context.Context, sessionID string) bool { return m.StoreDir(ctx, sessionID) != "" },
	})
	return nil
}

// Recover implements Module.
func (m *DesignModule) Recover(context.Context) error { return nil }

// Close implements Module.
func (m *DesignModule) Close(context.Context) error { return nil }

// StoreDir is the design store of a session ("" when DesignSync is off).
func (m *DesignModule) StoreDir(ctx context.Context, sessionID string) string {
	snap, err := m.s.SettingsForSession(ctx, sessionID)
	if err != nil || snap == nil {
		return ""
	}
	v, ok := snap.Lookup(settingDesignSync)
	if !ok || v == nil {
		return ""
	}
	if d, ok := snap.Lookup(settingDesignSync, "dir"); ok {
		if s, _ := d.(string); s != "" {
			return expandHome(s)
		}
	}
	return filepath.Join(m.s.cfg.DataDir, "design")
}

func (m *DesignModule) sessionPlans(id string) *design.Plans {
	m.mu.Lock()
	defer m.mu.Unlock()
	p := m.plans[id]
	if p == nil {
		p = design.NewPlans()
		m.plans[id] = p
	}
	return p
}

func (m *DesignModule) toolProvider(ws *workspace.Workspace, info builtin.SessionInfo) ([]tools.Tool, error) {
	if info.SessionID == "" || ws == nil {
		return nil, nil
	}
	dir := m.StoreDir(context.Background(), info.SessionID)
	if dir == "" {
		return nil, nil
	}
	owner := ""
	if u, err := user.Current(); err == nil {
		owner = u.Username
	}
	return []tools.Tool{&design.Tool{
		Store: &design.Store{Dir: dir, Owner: owner},
		Cwd:   ws.Root(),
		Allowed: func(abs string) bool {
			_, err := ws.Resolve(abs)
			return err == nil
		},
		Plans: m.sessionPlans(info.SessionID),
	}}, nil
}

// DesignOf returns the daemon's DesignSync module (nil when not loaded).
func DesignOf(s *Services) *DesignModule {
	for _, m := range s.moduleList() {
		if d, ok := m.(*DesignModule); ok {
			return d
		}
	}
	return nil
}

// Projects lists the design-system projects of a session's store (nil,
// "" when DesignSync is off for it).
func (m *DesignModule) Projects(ctx context.Context, sessionID string) ([]*design.Project, string, error) {
	dir := m.StoreDir(ctx, sessionID)
	if dir == "" {
		return nil, "", nil
	}
	ps, err := (&design.Store{Dir: dir}).List()
	return ps, dir, err
}
