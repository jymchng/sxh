package market

import (
	"context"
	"encoding/json"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

// stayFixture: alpha@local-mkt and beta@local-mkt installed; the
// managed settings declare both marketplaces, enable alpha@local-mkt
// and redirect both plugins to the vetted marketplace. The user's own
// enabledPlugins entry of alpha is gone (only managed settings enable
// it); beta is the user's.
func stayFixture(t *testing.T) (m *Market, doc func(enabled, extra string, declareOld bool)) {
	t.Helper()
	m, oldMkt, newMkt, managed := redirectFixture(t)
	write(t, filepath.Join(newMkt, ".claude-plugin", "marketplace.json"), `{"name":"vetted","owner":{"name":"it"},"plugins":[
	 {"name":"alpha","source":"./plugins/alpha"},{"name":"beta","source":"./plugins/beta"}]}`)
	write(t, filepath.Join(newMkt, "plugins", "beta", ".claude-plugin", "plugin.json"), `{"name":"beta","version":"2.0.0"}`)
	if _, err := m.Install(context.Background(), "beta@local-mkt", ""); err != nil {
		t.Fatal(err)
	}
	if err := m.Settings.SetEntry(ScopeUser, KeyEnabledPlugins, "alpha@local-mkt", nil); err != nil {
		t.Fatal(err)
	}
	oldSrc, _ := json.Marshal(oldMkt)
	newSrc, _ := json.Marshal(newMkt)
	doc = func(enabled, extra string, declareOld bool) {
		t.Helper()
		old := ""
		if declareOld {
			old = `"local-mkt":{"source":{"source":"directory","path":` + string(oldSrc) + `}},`
		}
		write(t, managed, `{"extraKnownMarketplaces":{`+old+`
		  "vetted":{"source":{"source":"directory","path":`+string(newSrc)+`}}},
		 "enabledPlugins":`+enabled+`,
		 "pluginRedirects":{"alpha@local-mkt":"alpha@vetted","beta@local-mkt":"beta@vetted"}`+extra+`}`)
		m.Settings = NewFileSettings(m.Project)
	}
	doc(managedAlpha, "", true)
	return m, doc
}

const managedAlpha = `{"alpha@local-mkt":true}`

func activeIDs(t *testing.T, m *Market) string {
	t.Helper()
	active, err := m.Active()
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, l := range active {
		ids = append(ids, l.ID)
	}
	sort.Strings(ids)
	return strings.Join(ids, " ")
}

// Claude Code 2.1.352 (D352-03, the pluginRedirects schema
// description): in a session where only managed plugins' hooks may
// run, a plugin that managed enabledPlugins enables keeps its old id
// while its old copy is here and its old marketplace is declared and
// allowed by the managed settings and still lists it; the plugins
// redirected out of that marketplace stay with it; the new id loads
// there only where the user enabled it. Elsewhere the plugin moves.
func TestPluginRedirectStaysWhereOnlyManagedHooksRun(t *testing.T) {
	m, doc := stayFixture(t)
	ctx := context.Background()
	res := m.ApplyRedirects(ctx)
	if len(res.Failed) != 0 || len(res.Moved) != 2 {
		t.Fatalf("apply: %+v", res)
	}
	// The fetch for the managed settings is not the user's enabling;
	// beta's user entry moves.
	if got, want := userRecord(t, m, KeyEnabledPlugins), `{"beta@vetted":true}`; got != want {
		t.Fatalf("user enabledPlugins = %s, want %s", got, want)
	}
	if got, want := activeIDs(t, m), "alpha@vetted beta@vetted"; got != want {
		t.Fatalf("an ordinary session loads %q, want %q", got, want)
	}

	m.ManagedHooksOnly = true
	if got := m.Stays(); len(got) != 2 || got["alpha@local-mkt"] != "alpha@vetted" || got["beta@local-mkt"] != "beta@vetted" {
		t.Fatalf("stays: %v", got)
	}
	// alpha keeps its old id; beta stays with its marketplace, with
	// the user's choice (now on beta@vetted).
	if got, want := activeIDs(t, m), "alpha@local-mkt beta@local-mkt"; got != want {
		t.Fatalf("a managed-hooks-only session loads %q, want %q", got, want)
	}
	// Where the user also enabled alpha's new id, both ids load.
	if err := m.Settings.SetEntry(ScopeUser, KeyEnabledPlugins, "alpha@vetted", true); err != nil {
		t.Fatal(err)
	}
	if got, want := activeIDs(t, m), "alpha@local-mkt alpha@vetted beta@local-mkt"; got != want {
		t.Fatalf("with the user's alpha@vetted: loads %q, want %q", got, want)
	}
	// The user's false on beta's new id keeps beta off.
	if err := m.Settings.SetEntry(ScopeUser, KeyEnabledPlugins, "beta@vetted", false); err != nil {
		t.Fatal(err)
	}
	if got, want := activeIDs(t, m), "alpha@local-mkt alpha@vetted"; got != want {
		t.Fatalf("with the user's beta@vetted false: loads %q, want %q", got, want)
	}
	for _, id := range []string{"alpha@vetted", "beta@vetted"} {
		if err := m.Settings.SetEntry(ScopeUser, KeyEnabledPlugins, id, id == "beta@vetted"); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.Settings.SetEntry(ScopeUser, KeyEnabledPlugins, "alpha@vetted", nil); err != nil {
		t.Fatal(err)
	}
	// A pass that failed holds both ids back, but not a staying one.
	m.Unloaded = map[string]bool{"alpha@local-mkt": true, "alpha@vetted": true}
	if !m.Enabled("alpha@local-mkt") || m.Enabled("alpha@vetted") {
		t.Fatal("a staying old id must load whatever the last pass held back")
	}
	m.Unloaded = nil

	// If any condition is not so, the plugins move.
	moved := "alpha@vetted beta@vetted"
	for name, c := range map[string]struct {
		enabled, extra string
		declareOld     bool
	}{
		"managed settings set the new id too": {`{"alpha@local-mkt":true,"alpha@vetted":true}`, "", true},
		"managed settings do not enable it":   {`{}`, "", true},
		"old marketplace not declared":        {managedAlpha, "", false},
		"old marketplace blocked":             {managedAlpha, `,"blockedMarketplaces":[{"source":"pathPattern","pathPattern":"/mkt$"}]`, true},
		"old marketplace not allowed":         {managedAlpha, `,"strictKnownMarketplaces":[{"source":"pathPattern","pathPattern":"/vetted$"}]`, true},
	} {
		doc(c.enabled, c.extra, c.declareOld)
		want := moved
		if c.enabled == `{}` {
			want = "beta@vetted" // nobody enables alpha
		}
		if got := activeIDs(t, m); got != want {
			t.Errorf("%s: loads %q, want %q", name, got, want)
		}
	}

	// The old marketplace no longer lists alpha.
	doc(managedAlpha, "", true)
	_, oldMkt := SplitID("alpha@local-mkt")
	known, _ := m.KnownMarketplaces()
	write(t, filepath.Join(known[oldMkt].Source.Path, ".claude-plugin", "marketplace.json"), `{"name":"local-mkt","owner":{"name":"me"},"plugins":[
	 {"name":"beta","source":"./plugins/beta","strict":false}]}`)
	if got, want := activeIDs(t, m), "alpha@vetted beta@vetted"; got != want {
		t.Errorf("old marketplace stops listing it: loads %q, want %q", got, want)
	}
}

// The old copy must be on this machine for the plugin to stay.
func TestPluginRedirectStayNeedsTheOldCopy(t *testing.T) {
	m, _ := stayFixture(t)
	ctx := context.Background()
	m.ApplyRedirects(ctx)
	if _, err := m.Uninstall("alpha@local-mkt", ScopeUser, false); err != nil {
		t.Fatal(err)
	}
	m.ManagedHooksOnly = true
	if got := m.Stays(); len(got) != 0 {
		t.Fatalf("stays without the old copy: %v", got)
	}
	if got, want := activeIDs(t, m), "alpha@vetted beta@vetted"; got != want {
		t.Fatalf("loads %q, want %q", got, want)
	}
}
