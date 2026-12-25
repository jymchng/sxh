package market

import (
	"context"
	"encoding/json"
	"strings"
)

// TypedInstallOption is the plugin option Claude Code 2.1.337 writes
// beside enabledPlugins when a person types `/plugin install
// <name>@<marketplace>` in a session under
// CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG (`aXa`, written by the install
// with `typed: gg()`): pluginConfigs[<id>].options[<this>] = true in
// the user settings. Such a plugin counts as the person's own in a
// restricted session (`Tmn`): its commands and skills pre-approve no
// tools and its hooks module is held.
const TypedInstallOption = "claude-code:typed-install"

// InstallTyped is Install for a plugin a person typed the name of in a
// restricted session: the scope is the user's (Claude Code forces it),
// and the plugins the install turns on that were not on before get the
// typed-install marker. The marker of the plugin itself is written
// before the install, so that no failure leaves it on without one; a
// dependency whose marker cannot be written is turned off again.
//
// Only the route of a typed `/plugin install` calls it. Install, the
// start-up download (InstallUserEnabled), the redirects and the
// dependency installs of another plugin never write the marker.
func (m *Market) InstallTyped(ctx context.Context, spec string) (InstallResult, error) {
	if m.Settings == nil {
		return m.Install(ctx, spec, ScopeUser)
	}
	e, _, mk, _, err := m.find(spec)
	if err != nil {
		return InstallResult{}, err
	}
	id := e.Name + "@" + mk
	wasOn := m.enabledAnywhere(id)
	hadMark := m.typedMark(id)
	if !wasOn && !hadMark {
		if err := m.setTypedMark(id, true); err != nil {
			return InstallResult{ID: id, Scope: ScopeUser}, err
		}
	}
	// What the user settings turned on before: the install adds to it.
	before := map[string]bool{}
	for dep := range m.Settings.Record(ScopeUser, KeyEnabledPlugins) {
		if v, set := m.enabledIn(ScopeUser, dep); set && v {
			before[dep] = true
		}
	}
	res, err := m.Install(ctx, spec, ScopeUser)
	if err != nil {
		if !wasOn && !hadMark {
			if v, set := m.enabledIn(ScopeUser, id); !set || !v {
				_ = m.setTypedMark(id, false)
			}
		}
		return res, err
	}
	for _, dep := range res.Dependencies {
		// A dependency that was on before, here or in another settings
		// file, is not one this install turned on.
		if dep == id || before[dep] || m.typedMark(dep) || !m.enabledAnywhere(dep) {
			continue
		}
		if m.enabledOutsideUser(dep) {
			continue
		}
		if err := m.setTypedMark(dep, true); err != nil {
			_ = m.Settings.SetEntry(ScopeUser, KeyEnabledPlugins, dep, false)
			return res, err
		}
	}
	return res, nil
}

// enabledAnywhere reports a plugin some settings file turns on.
func (m *Market) enabledAnywhere(id string) bool {
	if v, set := m.enabledIn(ScopeUser, id); set && v {
		return true
	}
	return m.enabledOutsideUser(id)
}

// enabledOutsideUser reports a plugin that the project's, the local or
// the managed settings turn on.
func (m *Market) enabledOutsideUser(id string) bool {
	for _, scope := range []string{ScopeProject, ScopeLocal, ScopeManaged} {
		if v, set := m.enabledIn(scope, id); set && v {
			return true
		}
	}
	return false
}

// typedOptions reads pluginConfigs[id].options of the user settings.
func (m *Market) typedOptions(id string) (entry map[string]json.RawMessage, opts map[string]json.RawMessage) {
	if m.Settings == nil {
		return nil, nil
	}
	raw, ok := m.Settings.Record(ScopeUser, keyPluginConfigs)[id]
	if !ok || json.Unmarshal(raw, &entry) != nil {
		return nil, nil
	}
	_ = json.Unmarshal(entry["options"], &opts)
	return entry, opts
}

// typedMark reports the marker in the user settings.
func (m *Market) typedMark(id string) bool {
	_, opts := m.typedOptions(id)
	return strings.TrimSpace(string(opts[TypedInstallOption])) == "true"
}

// setTypedMark writes or removes the marker, keeping the plugin's other
// options.
func (m *Market) setTypedMark(id string, on bool) error {
	entry, opts := m.typedOptions(id)
	if entry == nil {
		entry = map[string]json.RawMessage{}
	}
	if opts == nil {
		opts = map[string]json.RawMessage{}
	}
	if on {
		opts[TypedInstallOption] = json.RawMessage("true")
	} else {
		delete(opts, TypedInstallOption)
	}
	if len(opts) == 0 {
		delete(entry, "options")
	} else {
		raw, err := json.Marshal(opts)
		if err != nil {
			return err
		}
		entry["options"] = raw
	}
	if len(entry) == 0 {
		return m.Settings.SetEntry(ScopeUser, keyPluginConfigs, id, nil)
	}
	return m.Settings.SetEntry(ScopeUser, keyPluginConfigs, id, entry)
}

// TypedInstall reports a plugin ("name@marketplace") that counts as the
// person's own in a session under CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG
// because they typed its install there (Claude Code's `Tmn`, without
// its test of the restriction and of the built-in marketplaces, which
// the caller makes): the marker is set in the user settings, and the
// managed settings do not both turn the plugin on and declare its
// marketplace (extraKnownMarketplaces).
//
// Claude Code also takes the --settings layer for the second part, and
// a marketplace of a trusted source in place of the declaration; sxh
// reads the administrator's files only, which is the stricter side.
func (m *Market) TypedInstall(id string) bool {
	if !m.typedMark(id) {
		return false
	}
	i := strings.LastIndex(id, "@")
	if i <= 0 {
		return true
	}
	if !m.ManagedEnabled(id) {
		return true
	}
	_, declared := m.Settings.Record(ScopeManaged, KeyExtraKnown)[id[i+1:]]
	return !declared
}
