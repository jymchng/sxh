package extmodule

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/extensions"
	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/plugins/market"
	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// Plugin marketplaces and installs as Claude Code (owner decision
// 2026-12-09, question 2): internal/plugins/market keeps Claude Code's
// files under <user dir>/plugins and the enabledPlugins and
// extraKnownMarketplaces settings; this file loads the installed
// plugins into a workspace's snapshot and serves the plugin.install,
// plugin.update and plugin.marketplace.* methods.

// marketFor returns the marketplace store for a workspace. The project
// and local scopes count only in a trusted workspace (project "" reads
// the user and managed settings alone).
func (m *Module) marketFor(workspace string, trusted bool) *market.Market {
	if m.userDir == "" {
		return nil
	}
	project := ""
	if trusted {
		project = workspace
	}
	return &market.Market{Dir: plugins.UserPluginsDir(m.userDir), Settings: market.NewFileSettings(project), Project: project, Secrets: plugins.DefaultSecrets(),
		Unloaded: m.redirectUnloaded(workspace)}
}

// PluginRootSettings is the settings.json one enabled plugin ships at
// its root.
type PluginRootSettings struct {
	// Plugin is the plugin's id ("name@marketplace").
	Plugin string
	Path   string
	Data   []byte
}

// PluginSettingsBase returns the root settings.json of the marketplace
// plugins enabled for a workspace, in id order: the source of the
// settings store's plugin base (Claude Code's `store.pluginBase`, the
// layer below the user file). It reads the settings files directly
// (market.NewFileSettings), never through the settings store, so the
// store may call it while it builds a snapshot.
func (m *Module) PluginSettingsBase(workspace string, trusted bool) []PluginRootSettings {
	mk := m.marketFor(workspace, trusted)
	if mk == nil {
		return nil
	}
	active, err := mk.Active()
	if err != nil {
		return nil
	}
	var out []PluginRootSettings
	for _, l := range active {
		if l.ReadFrom == "" {
			continue
		}
		if path, data, ok := plugins.RootSettings(l.ReadFrom); ok {
			out = append(out, PluginRootSettings{Plugin: l.ID, Path: path, Data: data})
		}
	}
	return out
}

// marketOfSession is marketFor for a session's workspace ("" = the user
// scope only).
func (m *Module) marketOfSession(ctx context.Context, sessionID string) (*market.Market, string, error) {
	workspace, trusted := "", false
	if sessionID != "" {
		sess, err := m.app.SessionGet(ctx, sessionID)
		if err != nil {
			return nil, "", err
		}
		workspace, trusted = sess.WorkspacePath, m.trusted(ctx, sess.WorkspacePath)
	}
	mk := m.marketFor(workspace, trusted)
	if mk == nil {
		return nil, "", conflict("the daemon has no user extension directory")
	}
	return mk, workspace, nil
}

// marketPlugin is an installed marketplace plugin, loaded.
type marketPlugin struct {
	p       *plugins.Plugin
	listed  market.Listed
	problem string
}

// marketPlugins loads the marketplace plugins installed for a
// workspace: every install that counts there, on or off.
func (m *Module) marketPlugins(workspace string, trusted bool) []marketPlugin {
	return m.marketPluginsOf(m.marketFor(workspace, trusted))
}

// marketPluginsOf is marketPlugins for a store (snapMarket: a
// session's own view of the redirects).
func (m *Module) marketPluginsOf(mk *market.Market) []marketPlugin {
	if mk == nil {
		return nil
	}
	list, err := mk.List()
	if err != nil {
		return nil
	}
	rank := map[string]int{market.ScopeLocal: 0, market.ScopeProject: 1, market.ScopeUser: 2}
	best := map[string]market.Listed{}
	var order []string
	for _, l := range list {
		cur, ok := best[l.ID]
		if !ok {
			order = append(order, l.ID)
		}
		if !ok || rank[l.Scope] < rank[cur.Scope] {
			best[l.ID] = l
		}
	}
	out := make([]marketPlugin, 0, len(order))
	for _, id := range order {
		l := best[id]
		scope := plugins.ScopeUser
		if l.Scope != market.ScopeUser {
			scope = plugins.ScopeProject
		}
		p, err := plugins.Load(l.ReadFrom, scope)
		if err != nil {
			out = append(out, marketPlugin{p: &plugins.Plugin{Name: l.Name, Dir: l.ReadFrom, Scope: scope, Version: l.Version, Marketplace: l.Marketplace}, listed: l, problem: err.Error()})
			continue
		}
		p.Marketplace = l.Marketplace
		if p.Version == "" && l.Version != "unknown" {
			p.Version = l.Version
		}
		out = append(out, marketPlugin{p: p, listed: l})
	}
	return out
}

// loadMarketPlugins adds the marketplace plugins of a workspace to a
// snapshot being built and returns the enabled ones.
func (m *Module) loadMarketPlugins(snap *snapshot, workspace string, policy plugins.Policy, seen map[string]bool, problem func(path, msg string)) []*plugins.Plugin {
	var enabled []*plugins.Plugin
	mk := m.snapMarket(workspace, snap)
	for _, mp := range m.marketPluginsOf(mk) {
		e := pluginEntry{p: mp.p, status: "disabled"}
		// Safe mode loads the managed plugins alone (Claude Code
		// 2.1.353: "a person's installed plugins are disabled […];
		// built-in plugins and the organization's managed plugins load
		// regardless").
		safeOff := snap.reduced == application.ReducedSafe && mp.listed.Marketplace != plugins.BuiltinMarketplace && !mk.ManagedEnabled(mp.listed.ID)
		switch {
		case mp.listed.Enabled && safeOff:
		case mp.problem != "":
			if mp.listed.Enabled {
				problem(mp.p.Dir, mp.problem)
				snap.pluginErrors++
			}
		case mp.listed.Enabled:
			e.status = "enabled"
			if ok, reason := policy.Check(mp.p.Name, mp.p.Digest); !ok {
				e.status = "blocked"
				problem(mp.p.Dir, reason)
				snap.pluginErrors++
			} else if seen[mp.p.Name] {
				e.status = "disabled"
				problem(mp.p.Dir, "plugin "+mp.p.Name+" is shadowed by a plugin of the same name in another scope")
			}
		}
		if e.status == "enabled" {
			seen[mp.p.Name] = true
			enabled = append(enabled, mp.p)
		}
		snap.plugins = append(snap.plugins, e)
	}
	return enabled
}

// marketInfo is the plugin.list row of a marketplace plugin.
func (m *Module) marketInfo(mp marketPlugin) dto.PluginInfo {
	info := m.pluginInfo(mp.p, storeStateOff, false)
	info.ID, info.Marketplace, info.InstallPath = mp.listed.ID, mp.listed.Marketplace, mp.listed.InstallPath
	info.Scope = mp.listed.Scope
	if mp.problem != "" {
		info.Problems = append(info.Problems, mp.problem)
	}
	if mp.listed.Enabled && mp.problem == "" {
		info.Status, info.EnabledDigest = "enabled", info.Digest
		if info.Policy == "blocked" {
			info.Status = "blocked"
		}
	}
	return info
}

// skillsDirInfos are the plugin.list rows of the plugins loaded from
// skills directories ("<name>@skills-dir"): on without an install.
func (m *Module) skillsDirInfos(workspace string, trusted bool) ([]dto.PluginInfo, []extensions.Problem) {
	var out []dto.PluginInfo
	var probs []extensions.Problem
	for _, dir := range extensions.SkillsDirPlugins(m.skillRoots(workspace, trusted)) {
		p, err := plugins.Load(dir, plugins.ScopeUser)
		if err != nil {
			probs = append(probs, extensions.Problem{Path: dir, Message: err.Error()})
			continue
		}
		p.Marketplace = plugins.SkillsDirMarketplace
		info := m.pluginInfo(p, storeStateOff, false)
		info.ID, info.Marketplace = p.ID(), p.Marketplace
		if mk := m.marketFor(workspace, trusted); mk == nil || mk.Enabled(p.ID()) {
			info.Status, info.EnabledDigest = "enabled", info.Digest
			if info.Policy == "blocked" {
				info.Status = "blocked"
			}
		}
		out = append(out, info)
	}
	return out, probs
}

// marketErr reports a refusal of the marketplace store with its own
// text (Claude Code's).
func marketErr(err error) error { return conflict("%s", err.Error()) }

// changed drops the snapshots a plugin change touches and tells the
// sessions.
func (m *Module) marketChanged(ctx context.Context, workspace, scope, reason string) {
	if scope == market.ScopeUser {
		workspace = ""
	}
	m.invalidate(workspace)
	m.notifyWorkspace(ctx, workspace, reason)
}

// PluginInstall implements plugin.install. typed: the person typed
// `/plugin install <name>@<marketplace>` in the session; under
// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG such a plugin is installed for
// the user and marked as the person's own (market.InstallTyped; Claude
// Code 2.1.337 `typed: gg()`). No other caller of the store sets it.
func (m *Module) PluginInstall(ctx context.Context, sessionID, plugin, scope string, typed bool) (dto.PluginInstallResult, error) {
	if strings.TrimSpace(plugin) == "" {
		return dto.PluginInstallResult{}, invalid("plugin is required")
	}
	mk, workspace, err := m.marketOfSession(ctx, sessionID)
	if err != nil {
		return dto.PluginInstallResult{}, err
	}
	if scope != "" && scope != market.ScopeUser && mk.Project == "" {
		if workspace != "" {
			return dto.PluginInstallResult{}, untrusted(workspace)
		}
		return dto.PluginInstallResult{}, invalid("session_id is required for the %s scope", scope)
	}
	var res market.InstallResult
	if typed && sessionID != "" && m.restrictPersonal(ctx, sessionID) {
		res, err = mk.InstallTyped(ctx, plugin)
	} else {
		res, err = mk.Install(ctx, plugin, scope)
	}
	if err != nil {
		return dto.PluginInstallResult{}, marketErr(err)
	}
	m.marketChanged(ctx, workspace, res.Scope, "plugin_installed")
	if sessionID != "" {
		// Claude Code activates what it installs in the installing
		// session (its reload): that session reads its plugin agents
		// again; the others keep theirs until /reload-plugins.
		m.reloadPluginAgents(ctx, sessionID)
	}
	return dto.PluginInstallResult{ID: res.ID, Scope: res.Scope, Version: res.Version, Already: res.Already, Dir: res.ReadFrom, Message: res.Message(),
		Dependencies: res.Dependencies, Unresolved: res.Unresolved}, nil
}

// PluginUpdate implements plugin.update.
func (m *Module) PluginUpdate(ctx context.Context, sessionID, plugin, scope string) (dto.PluginInstallResult, error) {
	mk, workspace, err := m.marketOfSession(ctx, sessionID)
	if err != nil {
		return dto.PluginInstallResult{}, err
	}
	res, err := mk.Update(ctx, plugin, scope)
	if err != nil {
		return dto.PluginInstallResult{}, marketErr(err)
	}
	if !res.Current {
		m.marketChanged(ctx, workspace, res.Scope, "plugin_updated")
	}
	return dto.PluginInstallResult{ID: res.ID, Scope: res.Scope, Version: res.New, OldVersion: res.Old, Already: res.Current, Message: res.Message()}, nil
}

// marketSetEnabled is plugin.enable and plugin.disable for a plugin id
// ("name@marketplace"): the enabledPlugins setting of the scope.
func (m *Module) marketSetEnabled(ctx context.Context, sessionID, id, scope string, on bool) (dto.PluginInfo, error) {
	mk, workspace, err := m.marketOfSession(ctx, sessionID)
	if err != nil {
		return dto.PluginInfo{}, err
	}
	pid, used, err := mk.SetEnabled(id, scope, on)
	if err != nil {
		return dto.PluginInfo{}, marketErr(err)
	}
	reason := "plugin_disabled"
	if on {
		reason = "plugin_enabled"
	}
	m.marketChanged(ctx, workspace, used, reason)
	for _, mp := range m.marketPlugins(workspace, mk.Project != "") {
		if mp.listed.ID == pid {
			return m.marketInfo(mp), nil
		}
	}
	if infos, _ := m.skillsDirInfos(workspace, mk.Project != ""); len(infos) > 0 {
		for _, info := range infos {
			if info.ID == pid {
				return info, nil
			}
		}
	}
	return dto.PluginInfo{Name: pid, ID: pid, Scope: used}, nil
}

// marketUninstall is plugin.uninstall for a plugin id.
func (m *Module) marketUninstall(ctx context.Context, sessionID, id, scope string) (dto.PluginUninstallResult, error) {
	mk, workspace, err := m.marketOfSession(ctx, sessionID)
	if err != nil {
		return dto.PluginUninstallResult{}, err
	}
	if scope == "" {
		scope = market.ScopeUser
	}
	dir := ""
	if list, err := mk.List(); err == nil {
		for _, l := range list {
			if (l.ID == id || l.Name == id) && l.Scope == scope {
				dir = l.InstallPath
			}
		}
	}
	pid, dataLeft, optionsLeft, err := mk.UninstallLeft(id, scope, false)
	if err != nil {
		return dto.PluginUninstallResult{}, marketErr(err)
	}
	m.marketChanged(ctx, workspace, scope, "plugin_uninstalled")
	res := dto.PluginUninstallResult{Name: pid, Scope: scope, Dir: dir, DataLeft: dataLeft}
	if dataLeft != "" {
		res.Warning = market.DataLeftMessage(dataLeft)
	}
	if optionsLeft {
		res.Warning = strings.TrimSpace(res.Warning + " " + market.OptionsLeftMessage)
	}
	return res, nil
}

// PluginMarketplaceList implements plugin.marketplace.list.
func (m *Module) PluginMarketplaceList(ctx context.Context, sessionID string) (dto.PluginMarketplaceListResult, error) {
	res := dto.PluginMarketplaceListResult{Marketplaces: []dto.PluginMarketplace{}}
	mk, _, err := m.marketOfSession(ctx, sessionID)
	if err != nil {
		return res, err
	}
	known, err := mk.KnownMarketplaces()
	if err != nil {
		return res, marketErr(err)
	}
	installed := map[string]string{}
	if list, err := mk.List(); err == nil {
		for _, l := range list {
			installed[l.ID] = l.Scope
		}
	}
	for _, name := range market.KnownNames(known) {
		k := known[name]
		row := dto.PluginMarketplace{
			Name: name, Source: k.Source.Source, SourceLabel: k.Source.Label(), InstallLocation: k.InstallLocation,
			LastUpdated: k.LastUpdated, Plugins: []dto.PluginMarketplaceRow{},
			AutoUpdate: mk.AutoUpdates(name, k),
		}
		man, _, err := mk.Catalog(name)
		if err != nil {
			row.Error = err.Error()
		} else {
			row.Description = man.Metadata.Description
			if row.Description == "" {
				row.Description = man.Description
			}
			for _, e := range man.Plugins {
				id := e.Name + "@" + name
				scope, has := installed[id]
				row.Plugins = append(row.Plugins, dto.PluginMarketplaceRow{
					ID: id, Name: e.Name, Description: e.Description, Version: e.Version, Category: e.Category, Installed: has, Scope: scope,
					Author: authorName(e.Author),
				})
			}
		}
		res.Marketplaces = append(res.Marketplaces, row)
	}
	if sessionID != "" {
		if sess, err := m.app.SessionGet(ctx, sessionID); err == nil {
			res.AutoUpdated = m.pendingAutoUpdate(sess.WorkspacePath)
		}
	}
	return res, nil
}

// PluginMarketplaceAutoUpdate implements plugin.marketplace.update with
// auto_update: the marketplace's auto-update switch is recorded
// (Claude Code's "Turn on auto-update" / "Turn off auto-update").
func (m *Module) PluginMarketplaceAutoUpdate(ctx context.Context, sessionID, name string, on bool) (dto.PluginMarketplaceResult, error) {
	if strings.TrimSpace(name) == "" {
		return dto.PluginMarketplaceResult{}, invalid("name is required with auto_update")
	}
	mk, _, err := m.marketOfSession(ctx, sessionID)
	if err != nil {
		return dto.PluginMarketplaceResult{}, err
	}
	if err := mk.SetAutoUpdate(name, on); err != nil {
		return dto.PluginMarketplaceResult{}, marketErr(err)
	}
	return dto.PluginMarketplaceResult{Name: name}, nil
}

// PluginMarketplaceAdd implements plugin.marketplace.add. A relative
// source is read from the session's workspace.
func (m *Module) PluginMarketplaceAdd(ctx context.Context, sessionID, source, scope string, sparse []string) (dto.PluginMarketplaceResult, error) {
	mk, workspace, err := m.marketOfSession(ctx, sessionID)
	if err != nil {
		return dto.PluginMarketplaceResult{}, err
	}
	if scope != "" && scope != market.ScopeUser && mk.Project == "" {
		if workspace != "" {
			return dto.PluginMarketplaceResult{}, untrusted(workspace)
		}
		return dto.PluginMarketplaceResult{}, invalid("session_id is required for the %s scope", scope)
	}
	cwd := workspace
	if cwd == "" {
		cwd = "/"
	}
	src, err := market.ParseSource(source, cwd)
	if err != nil {
		return dto.PluginMarketplaceResult{}, marketErr(err)
	}
	src.SparsePaths = sparse
	added, err := mk.AddMarketplace(ctx, src, scope)
	if err != nil {
		return dto.PluginMarketplaceResult{}, marketErr(err)
	}
	return dto.PluginMarketplaceResult{Name: added.Name, Scope: added.Scope, Message: added.Message()}, nil
}

// PluginMarketplaceRemove implements plugin.marketplace.remove.
func (m *Module) PluginMarketplaceRemove(ctx context.Context, sessionID, name string) (dto.PluginMarketplaceResult, error) {
	mk, _, err := m.marketOfSession(ctx, sessionID)
	if err != nil {
		return dto.PluginMarketplaceResult{}, err
	}
	rm, err := mk.RemoveMarketplace(name)
	if err != nil {
		return dto.PluginMarketplaceResult{}, marketErr(err)
	}
	if len(rm.Uninstalled) > 0 {
		m.marketChanged(ctx, "", market.ScopeUser, "plugin_uninstalled")
	}
	return dto.PluginMarketplaceResult{Name: rm.Name, Message: rm.Message(), Uninstalled: rm.Uninstalled}, nil
}

// PluginMarketplaceUpdate implements plugin.marketplace.update (name ""
// = every marketplace).
func (m *Module) PluginMarketplaceUpdate(ctx context.Context, sessionID, name string) (dto.PluginMarketplaceResult, error) {
	mk, _, err := m.marketOfSession(ctx, sessionID)
	if err != nil {
		return dto.PluginMarketplaceResult{}, err
	}
	if name != "" {
		if err := mk.UpdateMarketplace(ctx, name); err != nil {
			return dto.PluginMarketplaceResult{}, marketErr(err)
		}
		m.marketChanged(ctx, "", market.ScopeUser, "marketplace_updated")
		return dto.PluginMarketplaceResult{Name: name, Message: "Successfully updated marketplace: " + name, Updated: []string{name}}, nil
	}
	known, err := mk.KnownMarketplaces()
	if err != nil {
		return dto.PluginMarketplaceResult{}, marketErr(err)
	}
	res := dto.PluginMarketplaceResult{}
	for _, n := range market.KnownNames(known) {
		if err := mk.UpdateMarketplace(ctx, n); err != nil {
			return res, marketErr(err)
		}
		res.Updated = append(res.Updated, n)
	}
	res.Message = market.UpdatedMarketplaces(len(res.Updated))
	m.marketChanged(ctx, "", market.ScopeUser, "marketplace_updated")
	return res, nil
}

// authorName reads a catalog entry's author: a string, or {name}.
func authorName(raw json.RawMessage) string {
	var name string
	if json.Unmarshal(raw, &name) == nil {
		return name
	}
	var obj struct {
		Name string `json:"name"`
	}
	_ = json.Unmarshal(raw, &obj)
	return obj.Name
}
