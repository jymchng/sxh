package market

import (
	"path/filepath"
	"testing"
)

// D347-26, D349-47/48 (live 2.1.351): the user's enabledPlugins load a
// plugin never installed here from a marketplace the user declares; a
// marketplace only the project declares, or a project's enabledPlugins
// entry, loads nothing that is not installed.
func TestUserEnabledPluginsLoadInPlace(t *testing.T) {
	m, mkt, project := fixture(t)
	home := filepath.Dir(m.Dir)
	projFile := m.Settings.(*FileSettings).path(ScopeProject)
	_ = project
	write(t, filepath.Join(home, "settings.json"), `{"extraKnownMarketplaces":{"local-mkt":{"source":{"source":"directory","path":"`+mkt+`"}}},"enabledPlugins":{"alpha@local-mkt":true,"beta@local-mkt":false}}`)
	act, err := m.Active()
	if err != nil {
		t.Fatal(err)
	}
	if len(act) != 1 || act[0].ID != "alpha@local-mkt" || act[0].ReadFrom != filepath.Join(mkt, "plugins", "alpha") || act[0].Scope != ScopeUser {
		t.Fatalf("active = %+v", act)
	}
	// The project turns it off: it stays off.
	write(t, projFile, `{"enabledPlugins":{"alpha@local-mkt":false}}`)
	if act, _ := m.Active(); len(act) != 0 {
		t.Fatalf("project off: %+v", act)
	}
	// Only the project declares the marketplace, and only the project
	// enables the plugin: nothing loads.
	write(t, filepath.Join(home, "settings.json"), `{}`)
	write(t, projFile, `{"extraKnownMarketplaces":{"local-mkt":{"source":{"source":"directory","path":"`+mkt+`"}}},"enabledPlugins":{"alpha@local-mkt":true}}`)
	if act, _ := m.Active(); len(act) != 0 {
		t.Fatalf("project only: %+v", act)
	}
	write(t, filepath.Join(home, "settings.json"), `{"enabledPlugins":{"alpha@local-mkt":true}}`)
	if act, _ := m.Active(); len(act) != 0 {
		t.Fatalf("marketplace declared by the project only: %+v", act)
	}
}
