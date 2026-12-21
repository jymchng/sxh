package market

import (
	"encoding/json"
	"fmt"
	"sort"
)

// Claude Code 2.1.353 (D353-12; captures/cc-2.1.353/plugin-delisted): a
// marketplace whose catalog sets "forceRemoveDeletedPlugins": true has
// the plugins it no longer lists uninstalled at the next session start
// (install record, enabledPlugins entry, options, secrets and data, as
// `plugin uninstall`); without it they stay and fail to load ("Plugin
// <name> not found in marketplace <marketplace>"). A delisted id that
// managed pluginRedirects has an entry for is kept, so the redirect,
// which runs first, can move the user's settings (bundle: `" installed
// though its marketplace no longer lists it, because managed
// pluginRedirects has an entry for it`, `Failed to auto-uninstall
// delisted plugin `, `Failed to check for delisted plugins in `).

// Delisted is the result of RemoveDelisted.
type Delisted struct {
	// Removed are the uninstalled ids.
	Removed []string
	// Notes say which delisted ids were kept and what failed.
	Notes []string
}

// RemoveDelisted uninstalls, from the user scope and this project's
// scopes, the plugins their marketplace no longer lists when it sets
// forceRemoveDeletedPlugins. Run it after ApplyRedirects.
func (m *Market) RemoveDelisted() Delisted {
	var res Delisted
	installed, err := m.Installed()
	if err != nil || len(installed) == 0 {
		return res
	}
	byMarket := map[string][]string{}
	for id := range installed {
		if _, mk := SplitID(id); mk != "" {
			byMarket[mk] = append(byMarket[mk], id)
		}
	}
	names := make([]string, 0, len(byMarket))
	for n := range byMarket {
		names = append(names, n)
	}
	sort.Strings(names)
	// Any entry counts, also one that cannot apply yet.
	var red map[string]json.RawMessage
	if m.Settings != nil {
		red = m.Settings.Record(ScopeManaged, KeyPluginRedirects)
	}
	for _, n := range names {
		man, _, err := m.Catalog(n)
		if err != nil {
			if _, known := m.knownNamed(n); known {
				res.Notes = append(res.Notes, fmt.Sprintf("Failed to check for delisted plugins in %q: %v", n, err))
			}
			continue
		}
		if !man.ForceRemoveDeletedPlugins {
			continue
		}
		ids := byMarket[n]
		sort.Strings(ids)
		for _, id := range ids {
			name, _ := SplitID(id)
			if _, listed := man.Find(name); listed {
				continue
			}
			if _, ok := red[id]; ok {
				res.Notes = append(res.Notes, fmt.Sprintf("%q installed though its marketplace no longer lists it, because managed pluginRedirects has an entry for it", id))
				continue
			}
			removed := false
			for _, in := range installed[id] {
				if in.Scope != ScopeUser && !m.applies(in) {
					continue
				}
				if _, _, _, err := m.UninstallLeft(id, in.Scope, false); err != nil {
					res.Notes = append(res.Notes, fmt.Sprintf("Failed to auto-uninstall delisted plugin %q: %v", id, err))
					continue
				}
				removed = true
			}
			if removed {
				res.Removed = append(res.Removed, id)
			}
		}
	}
	return res
}

// knownNamed reports whether a marketplace of that name is registered.
func (m *Market) knownNamed(name string) (Known, bool) {
	known, err := m.KnownMarketplaces()
	if err != nil {
		return Known{}, false
	}
	k, ok := known[name]
	return k, ok
}
