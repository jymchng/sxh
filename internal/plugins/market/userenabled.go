package market

import (
	"encoding/json"
	"path/filepath"
	"sort"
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
// one that would have to be downloaded is not fetched.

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
