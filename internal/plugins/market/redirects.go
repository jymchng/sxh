package market

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Claude Code 2.1.352 (D352-03): the managed setting pluginRedirects
// moves users from one plugin id to another,
// { "<plugin>@<old-marketplace>": "<plugin>@<new-marketplace>" }. Its
// rules are the setting's schema description (bundle string "Moves
// users from one plugin id to another"; internal/settings schema table):
//
//   - a user who has the old id enabled (or turned off) is treated as
//     having done so to the new one; where both ids are set, the one set
//     at the higher scope decides (Enabled);
//   - once the new id is on this machine the old copy is no longer
//     loaded, and the enabledPlugins entry and the plugin options in the
//     user's own settings files move to the new id; a repository's files
//     are left alone (ApplyRedirects);
//   - where the user's own or managed settings enabled the old id, the
//     new id is fetched at the next session start or full plugin load
//     (/reload-plugins); a load whose fetch fails loads neither id that
//     time (Market.Unloaded);
//   - the new marketplace must be registered from the source managed
//     settings declare under that name in extraKnownMarketplaces, be
//     allowed by strictKnownMarketplaces and blockedMarketplaces, and
//     list the plugin; until then the entry is left as it is;
//   - an entry whose target is itself redirected is ignored, and so is
//     an id listed in managed prependPlugins or appendPlugins;
//   - secrets and the data folder stay under the old id; what the
//     plugin's hooks saved with $.store is copied to the new id unless
//     the new id already has saved data.
//
// Not here: the stay of a managed plugin under its old id in a session
// where only managed plugins' hooks may run (the store does not know
// the session's hook policy), and Anthropic's official marketplaces
// (sxh offers none).

// KeyPluginRedirects is the managed setting.
const KeyPluginRedirects = "pluginRedirects"

// keyPluginConfigs is the settings key of the plugins' saved options
// (plugins.KeyPluginConfigs).
const keyPluginConfigs = "pluginConfigs"

// Redirects returns the redirects of the managed settings that apply
// now, old id to new id.
func (m *Market) Redirects() map[string]string {
	if m.Settings == nil {
		return nil
	}
	raw := m.Settings.Record(ScopeManaged, KeyPluginRedirects)
	if len(raw) == 0 {
		return nil
	}
	all := map[string]string{}
	for old, v := range raw {
		var to string
		if json.Unmarshal(v, &to) != nil || to == "" || to == old {
			continue
		}
		if n, mk := SplitID(old); n == "" || mk == "" {
			continue
		}
		if n, mk := SplitID(to); n == "" || mk == "" {
			continue
		}
		all[old] = to
	}
	pinned := map[string]bool{}
	for _, key := range []string{"prependPlugins", "appendPlugins"} {
		list, _ := m.Settings.ManagedList(key)
		for _, e := range list {
			var id string
			if json.Unmarshal(e, &id) == nil {
				pinned[id] = true
			}
		}
	}
	known, err := m.KnownMarketplaces()
	if err != nil {
		return nil
	}
	declared := m.Settings.Record(ScopeManaged, KeyExtraKnown)
	out := map[string]string{}
	for old, to := range all {
		if _, chained := all[to]; chained || pinned[old] {
			continue
		}
		name, mk := SplitID(to)
		k, ok := known[mk]
		if !ok {
			continue
		}
		var decl struct {
			Source Source `json:"source"`
		}
		if json.Unmarshal(declared[mk], &decl) != nil || !decl.Source.Same(k.Source) {
			continue
		}
		if m.CheckPolicy(k.Source) != nil {
			continue
		}
		man, err := m.catalog(k)
		if err != nil {
			continue
		}
		if _, listed := man.Find(name); !listed {
			continue
		}
		out[old] = to
	}
	return out
}

// hasInstall reports whether an id has an install that counts in the
// project.
func (m *Market) hasInstall(installed map[string][]Install, id string) bool {
	for _, in := range installed[id] {
		if m.applies(in) {
			return true
		}
	}
	return false
}

// redirectedEnabled is Enabled under the redirects: decided is false
// when they do not concern the id.
func (m *Market) redirectedEnabled(id string) (value, decided bool) {
	red := m.Redirects()
	if len(red) == 0 {
		return false, false
	}
	if to, ok := red[id]; ok {
		// The old copy is no longer loaded once the new id is here.
		installed, err := m.Installed()
		if err == nil && m.hasInstall(installed, to) {
			return false, true
		}
		return false, false
	}
	var olds []string
	for old, to := range red {
		if to == id {
			olds = append(olds, old)
		}
	}
	if len(olds) == 0 {
		return false, false
	}
	sort.Strings(olds)
	for _, scope := range []string{ScopeManaged, ScopeLocal, ScopeProject, ScopeUser} {
		if v, set := m.enabledIn(scope, id); set {
			return v, true
		}
		for _, old := range olds {
			if v, set := m.enabledIn(scope, old); set {
				return v, true
			}
		}
	}
	return false, false
}

// Redirected is the result of ApplyRedirects.
type Redirected struct {
	// Moved lists the old ids whose users are on the new id now
	// ("old → new" pairs, by old id).
	Moved map[string]string
	// Failed lists the old ids whose new id could not be fetched: this
	// load serves neither id (Market.Unloaded).
	Failed map[string]error
}

// ApplyRedirects fetches the new id of each redirect whose old id the
// user's own or managed settings enabled, and moves the user's own
// enabledPlugins entry and plugin options to the new id once it is on
// this machine. It runs at a session's start and at a full plugin load,
// before anything that removes a delisted plugin's options, secrets or
// data (Claude Code 2.1.353, D353-12).
func (m *Market) ApplyRedirects(ctx context.Context) Redirected {
	res := Redirected{Moved: map[string]string{}, Failed: map[string]error{}}
	red := m.Redirects()
	if len(red) == 0 {
		return res
	}
	olds := make([]string, 0, len(red))
	for old := range red {
		olds = append(olds, old)
	}
	sort.Strings(olds)
	own := []string{ScopeUser}
	if m.Project != "" {
		own = append(own, ScopeLocal)
	}
	for _, old := range olds {
		to := red[old]
		installed, err := m.Installed()
		if err != nil {
			res.Failed[old] = err
			continue
		}
		// The entries of the user's own files, read before an install
		// writes the new id's.
		type entry struct {
			scope    string
			raw      json.RawMessage
			newIsSet bool
		}
		var entries []entry
		for _, scope := range own {
			rec := m.Settings.Record(scope, KeyEnabledPlugins)
			if raw, ok := rec[old]; ok {
				_, newSet := rec[to]
				entries = append(entries, entry{scope, raw, newSet})
			}
		}
		if !m.hasInstall(installed, to) {
			scope := ""
			for _, sc := range []string{ScopeManaged, ScopeUser, ScopeLocal} {
				if v, set := m.enabledIn(sc, old); set && v {
					scope = sc
					break
				}
			}
			switch scope {
			case ScopeManaged:
				scope = ScopeUser
			case "":
				// Only a repository's settings turn the old id on:
				// it stays until the user installs the new one,
				// unless the new marketplace is a folder on this
				// machine.
				if v, set := m.enabledIn(ScopeProject, old); !set || !v || !m.localMarketplace(to) {
					continue
				}
				scope = ScopeLocal
			}
			if _, err := m.Install(ctx, to, scope); err != nil {
				res.Failed[old] = err
				continue
			}
		}
		for _, e := range entries {
			if !e.newIsSet {
				if err := m.Settings.SetEntry(e.scope, KeyEnabledPlugins, to, e.raw); err != nil {
					continue
				}
			}
			_ = m.Settings.SetEntry(e.scope, KeyEnabledPlugins, old, nil)
		}
		for _, scope := range own {
			rec := m.Settings.Record(scope, keyPluginConfigs)
			raw, ok := rec[old]
			if !ok {
				continue
			}
			if _, newSet := rec[to]; !newSet {
				if err := m.Settings.SetEntry(scope, keyPluginConfigs, to, raw); err != nil {
					continue
				}
			}
			_ = m.Settings.SetEntry(scope, keyPluginConfigs, old, nil)
		}
		m.copyStore(old, to)
		res.Moved[old] = to
	}
	return res
}

// localMarketplace reports whether an id's marketplace is a folder (or
// a marketplace.json) on this machine.
func (m *Market) localMarketplace(id string) bool {
	_, mk := SplitID(id)
	known, err := m.KnownMarketplaces()
	if err != nil {
		return false
	}
	k, ok := known[mk]
	return ok && (k.Source.Source == SourceDirectory || k.Source.Source == SourceFile)
}

// storeFile is the file of a plugin id's $.store data, as the mod host
// names it (internal/mods/host StoreFile: "probe@inline" →
// probe_inline-ca1f4f47eb6d.json).
func storeFile(dir, id string) string {
	sum := sha256.Sum256([]byte(id))
	return filepath.Join(dir, strings.ReplaceAll(id, "@", "_")+"-"+hex.EncodeToString(sum[:])[:12]+".json")
}

// copyStore copies what the old id's hooks saved with $.store to the
// new id, unless the new id already has saved data.
func (m *Market) copyStore(old, to string) {
	dir := filepath.Join(m.Dir, "store")
	dst := storeFile(dir, to)
	if _, err := os.Stat(dst); err == nil {
		return
	}
	b, err := os.ReadFile(storeFile(dir, old))
	if err != nil {
		return
	}
	_ = os.WriteFile(dst, b, 0o600)
}
