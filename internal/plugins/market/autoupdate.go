package market

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/envx"
)

// Marketplace auto-update (Claude Code 2.1.337 `uKe`, `te`, `H`, `Pt`).
// A marketplace auto-updates when the settings entry that declares it
// (extraKnownMarketplaces.<name>.autoUpdate) says so, else when its
// known_marketplaces.json record does; Claude Code's own marketplaces
// default to on, every other one (all that sxh can add) to off. At
// start-up the marketplaces that auto-update are refreshed and their
// installed plugins brought to the listed version.

// declaredAutoUpdate is the autoUpdate of the settings entry declaring
// a marketplace, from the most specific scope that sets one.
func (m *Market) declaredAutoUpdate(name string) *bool {
	if m.Settings == nil {
		return nil
	}
	for _, scope := range []string{ScopeManaged, ScopeLocal, ScopeProject, ScopeUser} {
		raw, ok := m.Settings.Record(scope, KeyExtraKnown)[name]
		if !ok {
			continue
		}
		var e struct {
			AutoUpdate *bool `json:"autoUpdate"`
		}
		if json.Unmarshal(raw, &e) == nil && e.AutoUpdate != nil {
			return e.AutoUpdate
		}
	}
	return nil
}

// AutoUpdates reports whether a marketplace auto-updates.
func (m *Market) AutoUpdates(name string, k Known) bool {
	if v := m.declaredAutoUpdate(name); v != nil {
		return *v
	}
	if k.AutoUpdate != nil {
		return *k.AutoUpdate
	}
	return false
}

// SetAutoUpdate records the auto-update switch of a marketplace in
// known_marketplaces.json (the /plugin Marketplaces toggle).
func (m *Market) SetAutoUpdate(name string, on bool) error {
	known, err := m.KnownMarketplaces()
	if err != nil {
		return err
	}
	k, ok := known[name]
	if !ok {
		return fmt.Errorf("Marketplace '%s' not found. Available marketplaces: %s", name, strings.Join(KnownNames(known), ", "))
	}
	k.AutoUpdate = &on
	known[name] = k
	return m.saveKnown(known)
}

func envOn(name string) bool {
	v, _ := envx.Lookup(name)
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// AutoUpdateOff reports whether plugin auto-update is switched off: it
// follows the updater's switch (DISABLE_AUTOUPDATER) unless
// FORCE_AUTOUPDATE_PLUGINS is set (Claude Code's `DEE`).
func AutoUpdateOff() bool {
	return envOn("DISABLE_AUTOUPDATER") && !envOn("FORCE_AUTOUPDATE_PLUGINS")
}

// AutoUpdated is the outcome of one auto-update pass.
type AutoUpdated struct {
	// Marketplaces are the marketplaces refreshed.
	Marketplaces []string
	// Plugins are the ids of the plugins brought to a new version.
	Plugins []string
}

// AutoUpdate runs one auto-update pass: each marketplace that
// auto-updates is refreshed, then each of its plugins installed for
// this project is updated. Failures are logged and skipped.
func (m *Market) AutoUpdate(ctx context.Context) AutoUpdated {
	var res AutoUpdated
	if AutoUpdateOff() {
		return res
	}
	known, err := m.KnownMarketplaces()
	if err != nil {
		return res
	}
	auto := map[string]bool{}
	for _, name := range KnownNames(known) {
		if !m.AutoUpdates(name, known[name]) {
			continue
		}
		if err := m.UpdateMarketplace(ctx, name); err != nil {
			slog.Debug("Plugin autoupdate: failed to refresh marketplace", "marketplace", name, "error", err)
			continue
		}
		auto[name] = true
		res.Marketplaces = append(res.Marketplaces, name)
	}
	if len(auto) == 0 {
		return res
	}
	list, err := m.List()
	if err != nil {
		return res
	}
	seen := map[string]bool{}
	for _, l := range list {
		if !auto[l.Marketplace] || l.Scope == ScopeManaged {
			continue
		}
		up, err := m.Update(ctx, l.ID, l.Scope)
		if err != nil {
			slog.Debug("Plugin autoupdate: failed to update plugin", "plugin", l.ID, "error", err)
			continue
		}
		if !up.Current && !seen[l.ID] {
			seen[l.ID] = true
			res.Plugins = append(res.Plugins, l.ID)
		}
	}
	sort.Strings(res.Plugins)
	return res
}

// AutoUpdateNotice is Claude Code's notice for the plugins an
// auto-update pass updated: "Plugin updated: <name>", "Plugins updated:
// A and B", "Plugins updated: N plugins" (names are ids cut at "@").
func AutoUpdateNotice(ids []string) string {
	names := make([]string, len(ids))
	for i, id := range ids {
		names[i], _, _ = strings.Cut(id, "@")
	}
	switch len(names) {
	case 0:
		return ""
	case 1:
		return "Plugin updated: " + names[0]
	case 2:
		return "Plugins updated: " + names[0] + " and " + names[1]
	}
	return "Plugins updated: " + strconv.Itoa(len(names)) + " plugins"
}

// The dim suffixes of the notice: the update was loaded into the
// running session, or it waits for /reload-plugins.
const (
	AutoUpdateReloaded = " · reloaded for this session"
	AutoUpdatePending  = " · Run /reload-plugins to apply"
)
