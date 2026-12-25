package market

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/lockfile"
	"github.com/sxh-io/sxh/internal/settings"
)

// Claude Code 2.1.347-2.1.349 (D347-26, D349-47, D349-48; live 2.1.351):
// a plugin that the user's own enabledPlugins turns on loads even when
// it was never installed on this machine, from a marketplace that the
// user declares (known_marketplaces.json, or extraKnownMarketplaces in
// the user's settings). Since 2.1.349 a marketplace that only the
// project declares does not count, and a project's enabledPlugins
// entries load nothing that is not installed. Here a plugin whose
// marketplace is on this machine (a directory or file marketplace, or a
// clone already made) and whose entry is a folder of it loads in place;
// one that has to be downloaded is fetched in the background at
// start-up (InstallUserEnabled) and loads once it is there.

// userDeclared is the marketplace mk as the user declares it.
func (m *Market) userDeclared(known map[string]Known, mk string) (Known, bool) {
	if k, ok := known[mk]; ok {
		return k, true
	}
	if m.Settings == nil {
		return Known{}, false
	}
	raw, ok := m.Settings.Record(ScopeUser, KeyExtraKnown)[mk]
	if !ok {
		return Known{}, false
	}
	var e struct {
		Source Source `json:"source"`
	}
	if json.Unmarshal(raw, &e) != nil {
		return Known{}, false
	}
	switch e.Source.Source {
	case SourceDirectory:
		return Known{Source: e.Source, InstallLocation: e.Source.Path}, true
	case SourceFile:
		// As addMarketplace records a file marketplace: the folder that
		// holds .claude-plugin/marketplace.json.
		loc := filepath.Dir(e.Source.Path)
		if filepath.Base(loc) == ".claude-plugin" {
			loc = filepath.Dir(loc)
		}
		return Known{Source: e.Source, InstallLocation: loc}, true
	}
	return Known{}, false
}

// userEnabledInPlace lists the plugins of the user's enabledPlugins that
// are on (all scopes considered), installed nowhere, and loadable in
// place.
func (m *Market) userEnabledInPlace(have map[string]Listed) []Listed {
	if m.Settings == nil {
		return nil
	}
	installed, err := m.Installed()
	if err != nil {
		return nil
	}
	known, err := m.KnownMarketplaces()
	if err != nil {
		return nil
	}
	var out []Listed
	for id, raw := range m.Settings.Record(ScopeUser, KeyEnabledPlugins) {
		if v, set := boolEntry(raw); !set || !v || !m.Enabled(id) {
			continue
		}
		if _, ok := have[id]; ok {
			continue
		}
		if len(installed[id]) > 0 {
			continue
		}
		name, mk := SplitID(id)
		if mk == "" {
			continue
		}
		k, ok := m.userDeclared(known, mk)
		if !ok {
			continue
		}
		man, err := m.catalog(k)
		if err != nil {
			continue
		}
		e, ok := man.Find(name)
		if !ok {
			continue
		}
		src, err := e.PluginSource(man)
		if err != nil || src.Kind != PluginRelative {
			continue
		}
		dir := filepath.Join(k.InstallLocation, src.Path)
		if pluginManifest(dir) == "" {
			continue
		}
		out = append(out, Listed{ID: id, Name: name, Marketplace: mk,
			Install: Install{Scope: ScopeUser, InstallPath: dir}, ReadFrom: dir, Enabled: true})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// StartInstalled is the outcome of InstallUserEnabled.
type StartInstalled struct {
	// Marketplaces are the declared marketplaces fetched for it.
	Marketplaces []string
	// Plugins are the ids downloaded and recorded as user installs.
	Plugins []string
	// Skipped gives, per id that was not downloaded, why (Claude Code's
	// debug-log wording where it has one).
	Skipped map[string]string
	// Held is set when nothing was fetched because another process is
	// fetching into the plugin cache (FetchHeld).
	Held string
}

// Claude Code's reasons for leaving a plugin to a later start (its
// debug log: "Not fetching external plugin <id><reason>").
const (
	SkipNoTraffic     = ": CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC is set; a plugin reload (/reload-plugins) fetches it"
	SkipNotRegistered = ": its marketplace isn't registered at a source that your settings or your organization name; a plugin reload (/reload-plugins) can fetch it"
	SkipLocalMarket   = ": its marketplace is on this computer; a plugin reload (/reload-plugins) fetches it"
	SkipNotEnabled    = ": it is not enabled for this session"
	SkipBlocked       = ": blocked by policy"
	SkipFolderEnv     = ": this folder's settings set environment variables that could redirect the fetch; a start in another folder retries"
)

// ownDeclared reports whether the user's own files name the
// marketplace mk, and its source there: the user's or the managed
// extraKnownMarketplaces, or known_marketplaces.json when neither the
// project's nor the local settings declare it (a marketplace that only
// a project declares never counts: Claude Code 2.1.349).
func (m *Market) ownDeclared(known map[string]Known, mk string) (Source, bool) {
	for _, scope := range []string{ScopeManaged, ScopeUser} {
		raw, ok := m.Settings.Record(scope, KeyExtraKnown)[mk]
		if !ok {
			continue
		}
		var e struct {
			Source Source `json:"source"`
		}
		if json.Unmarshal(raw, &e) == nil && e.Source.Source != "" {
			return e.Source, true
		}
	}
	k, ok := known[mk]
	if !ok {
		return Source{}, false
	}
	for _, scope := range []string{ScopeProject, ScopeLocal} {
		if _, declared := m.Settings.Record(scope, KeyExtraKnown)[mk]; declared {
			return Source{}, false
		}
	}
	return k.Source, true
}

// InstallUserEnabled downloads the plugins that the user's own
// enabledPlugins turn on and that are not installed on this machine,
// and records them as user installs (Claude Code 2.1.347: "plugins
// named in the user's own enabledPlugins load even when not yet
// installed"; its start-up sync `AOi` and background fetch `xOi`,
// logged as "Fetching external plugin <id> into the cache"). It is
// meant to run in the background after start-up: it never delays a
// session.
//
// Only the user's settings count: a project's enabledPlugins entry
// downloads nothing, and neither does a marketplace that only a project
// declares (2.1.349). The marketplace must pass the managed
// blockedMarketplaces and strictKnownMarketplaces rules; one the user's
// or the managed settings declare at a git or URL source and that is
// not on this machine yet is fetched first (Claude Code's marketplace
// reconciler, `A0r`). Nothing is fetched while
// CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC is set, and only git-hosted
// plugins (github, url, git-subdir sources) are: a plugin that is a
// folder of its marketplace loads in place, and one of a marketplace
// kept in a folder of this computer waits for /reload-plugins or an
// install, as in Claude Code.
func (m *Market) InstallUserEnabled(ctx context.Context) StartInstalled {
	res := StartInstalled{Skipped: map[string]string{}}
	if m.Settings == nil {
		return res
	}
	installed, err := m.Installed()
	if err != nil {
		return res
	}
	var ids []string
	for id, raw := range m.Settings.Record(ScopeUser, KeyEnabledPlugins) {
		if v, set := boolEntry(raw); !set || !v || len(installed[id]) > 0 {
			continue
		}
		if _, mk := SplitID(id); mk == "" {
			continue
		}
		ids = append(ids, id)
	}
	if len(ids) == 0 {
		return res
	}
	sort.Strings(ids)
	known, err := m.KnownMarketplaces()
	if err != nil {
		return res
	}
	fetchedMarket := map[string]bool{}
	folderEnv := m.folderEnvRedirects()
	var lock *lockfile.Lock
	for _, id := range ids {
		if ctx.Err() != nil {
			return res
		}
		name, mk := SplitID(id)
		if !m.Enabled(id) || m.Unloaded[id] {
			res.Skipped[id] = SkipNotEnabled
			continue
		}
		src, ok := m.ownDeclared(known, mk)
		if !ok {
			res.Skipped[id] = SkipNotRegistered
			continue
		}
		if m.CheckPolicy(src) != nil {
			res.Skipped[id] = SkipBlocked
			continue
		}
		if src.Source == SourceDirectory || src.Source == SourceFile {
			// Its folder plugins load in place (userEnabledInPlace).
			res.Skipped[id] = SkipLocalMarket
			continue
		}
		if noDependencyInstall() {
			res.Skipped[id] = SkipNoTraffic
			continue
		}
		if folderEnv {
			res.Skipped[id] = SkipFolderEnv
			continue
		}
		if lock == nil {
			// One process at a time fetches into the plugin cache.
			if lock, err = m.fetchLock(); err != nil {
				if errors.Is(err, lockfile.ErrLocked) {
					res.Held = FetchHeld
				}
				return res
			}
			defer lock.Release()
		}
		k, have := known[mk]
		if !have {
			if fetchedMarket[mk] {
				res.Skipped[id] = SkipNotRegistered
				continue
			}
			fetchedMarket[mk] = true
			added, err := m.addMarketplace(ctx, src, ScopeUser, false)
			if err != nil {
				res.Skipped[id] = ": " + err.Error()
				continue
			}
			res.Marketplaces = append(res.Marketplaces, added.Name)
			if known, err = m.KnownMarketplaces(); err != nil {
				return res
			}
			if k, have = known[mk]; !have {
				// The source holds a marketplace of another name.
				res.Skipped[id] = SkipNotRegistered
				continue
			}
		}
		man, err := m.catalog(k)
		if err != nil {
			res.Skipped[id] = ": " + err.Error()
			continue
		}
		e, ok := man.Find(name)
		if !ok {
			res.Skipped[id] = ": not found in marketplace " + mk
			continue
		}
		ps, err := e.PluginSource(man)
		if err != nil {
			res.Skipped[id] = ": " + err.Error()
			continue
		}
		switch ps.Kind {
		case PluginGitHub, PluginGitURL, PluginGitSubdir:
		default:
			// A folder of the marketplace loads in place; an npm
			// package is left to an install (Claude Code fetches the
			// github, url and git-subdir sources only).
			continue
		}
		if _, err := m.Install(ctx, id, ScopeUser); err != nil {
			res.Skipped[id] = ": " + err.Error()
			continue
		}
		res.Plugins = append(res.Plugins, id)
	}
	return res
}

// FetchHeld is Claude Code's line for a start-up fetch another process
// is doing (StartInstalled.Held).
const FetchHeld = "Not fetching external plugins: another process is still fetching into this plugin cache; a later sync retries"

// fetchLockName is the lock file of the start-up fetch, in the plugins
// directory.
const fetchLockName = ".external-fetch.lock"

// fetchLock takes the lock of the start-up fetch without waiting: a
// second daemon, or a second pass of this one, that shares the plugin
// cache leaves the fetch to the holder (lockfile.ErrLocked).
func (m *Market) fetchLock() (*lockfile.Lock, error) {
	if err := os.MkdirAll(m.Dir, 0o755); err != nil {
		return nil, err
	}
	return lockfile.Acquire(filepath.Join(m.Dir, fetchLockName))
}

// folderEnvRedirects is Claude Code's check before a start-up fetch
// (2.1.337 `mvo`, near byte 156067445): the folder's own settings
// (project and local) set an environment variable that is not on the
// list a folder may set freely, or an AWS_ one. Such a variable could
// send the fetch elsewhere (a proxy, another git or credential
// set-up), so nothing is fetched for this folder.
func (m *Market) folderEnvRedirects() bool {
	for _, scope := range []string{ScopeProject, ScopeLocal} {
		for name, raw := range m.Settings.Record(scope, settings.KeyEnv) {
			var value string
			_ = json.Unmarshal(raw, &value)
			if strings.HasPrefix(strings.ToUpper(name), "AWS_") || !settings.EnvUntrustedAllowed(name, value) {
				return true
			}
		}
	}
	return false
}
