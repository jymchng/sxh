package market

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/sxh-io/sxh/internal/settings"
)

// Marketplace auto-update (Claude Code 2.1.337 uKe, te, H, Pt): off
// unless known_marketplaces.json or the declaring settings entry turns
// it on; the pass refreshes the marketplace and updates its installed
// plugins; the notice names what was updated.
func TestMarketplaceAutoUpdate(t *testing.T) {
	m, mkt, _ := fixture(t)
	ctx := context.Background()
	src, _ := ParseSource(mkt, "/")
	if _, err := m.AddMarketplace(ctx, src, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Install(ctx, "alpha", ""); err != nil {
		t.Fatal(err)
	}
	bump := func(v string) {
		write(t, filepath.Join(mkt, "plugins", "alpha", ".claude-plugin", "plugin.json"), `{"name":"alpha","version":"`+v+`","description":"Alpha plugin"}`)
	}
	bump("1.3.0")
	known, _ := m.KnownMarketplaces()
	if m.AutoUpdates("local-mkt", known["local-mkt"]) {
		t.Fatal("a marketplace the user added auto-updates by default")
	}
	if got := m.AutoUpdate(ctx); len(got.Marketplaces)+len(got.Plugins) != 0 {
		t.Fatalf("pass without autoUpdate = %+v", got)
	}
	if err := m.SetAutoUpdate("nope", true); err == nil || err.Error() != "Marketplace 'nope' not found. Available marketplaces: local-mkt" {
		t.Fatalf("SetAutoUpdate(nope) = %v", err)
	}
	if err := m.SetAutoUpdate("local-mkt", true); err != nil {
		t.Fatal(err)
	}
	known, _ = m.KnownMarketplaces()
	if k := known["local-mkt"]; k.AutoUpdate == nil || !*k.AutoUpdate || !m.AutoUpdates("local-mkt", k) {
		t.Fatalf("known after the switch = %+v", k)
	}

	// The updater's switch turns the pass off, FORCE_AUTOUPDATE_PLUGINS
	// back on.
	t.Setenv("DISABLE_AUTOUPDATER", "1")
	if got := m.AutoUpdate(ctx); len(got.Plugins) != 0 {
		t.Fatalf("pass under DISABLE_AUTOUPDATER = %+v", got)
	}
	t.Setenv("FORCE_AUTOUPDATE_PLUGINS", "1")
	got := m.AutoUpdate(ctx)
	if !reflect.DeepEqual(got.Marketplaces, []string{"local-mkt"}) || !reflect.DeepEqual(got.Plugins, []string{"alpha@local-mkt"}) {
		t.Fatalf("pass = %+v", got)
	}
	if l := mustListed(t, m, "alpha@local-mkt"); l.Version != "1.3.0" {
		t.Fatalf("installed after the pass = %+v", l)
	}
	if got := m.AutoUpdate(ctx); len(got.Plugins) != 0 {
		t.Fatalf("second pass = %+v", got)
	}

	// The settings entry that declares the marketplace wins.
	user := os.Getenv(settings.EnvUserFile)
	write(t, user, `{"enabledPlugins":{"alpha@local-mkt":true},"extraKnownMarketplaces":{"local-mkt":{"source":{"source":"directory","path":"`+mkt+`"},"autoUpdate":false}}}`)
	bump("1.4.0")
	known, _ = m.KnownMarketplaces()
	if m.AutoUpdates("local-mkt", known["local-mkt"]) {
		t.Fatal("the declared autoUpdate:false did not win")
	}
	if got := m.AutoUpdate(ctx); len(got.Plugins) != 0 {
		t.Fatalf("pass with the declared switch off = %+v", got)
	}
}

func TestAutoUpdateNotice(t *testing.T) {
	for _, c := range []struct {
		ids  []string
		want string
	}{
		{nil, ""},
		{[]string{"alpha@m"}, "Plugin updated: alpha"},
		{[]string{"alpha@m", "beta@m"}, "Plugins updated: alpha and beta"},
		{[]string{"a@m", "b@m", "c@m"}, "Plugins updated: 3 plugins"},
	} {
		if got := AutoUpdateNotice(c.ids); got != c.want {
			t.Errorf("AutoUpdateNotice(%v) = %q, want %q", c.ids, got, c.want)
		}
	}
	if AutoUpdatePending != " · Run /reload-plugins to apply" || AutoUpdateReloaded != " · reloaded for this session" {
		t.Fatal("suffixes")
	}
}

// "additionalMarketplaces" is read exactly as extraKnownMarketplaces; a
// file that sets both keeps the canonical key (Claude Code's warning).
func TestAdditionalMarketplacesAlias(t *testing.T) {
	m, mkt, _ := fixture(t)
	user := os.Getenv(settings.EnvUserFile)
	entry := `{"source":{"source":"directory","path":"` + mkt + `"},"autoUpdate":true}`
	write(t, user, `{"additionalMarketplaces":{"local-mkt":`+entry+`}}`)
	fs := m.Settings.(*FileSettings)
	if rec := fs.Record(ScopeUser, KeyExtraKnown); len(rec) != 1 || rec["local-mkt"] == nil {
		t.Fatalf("alias not read: %v", rec)
	}
	if !m.AutoUpdates("local-mkt", Known{}) {
		t.Fatal("autoUpdate of the alias entry not read")
	}
	if got := fs.AliasIgnored(); len(got) != 0 {
		t.Fatalf("AliasIgnored = %v", got)
	}
	write(t, user, `{"extraKnownMarketplaces":{"other":`+entry+`},"additionalMarketplaces":{"local-mkt":`+entry+`}}`)
	if rec := fs.Record(ScopeUser, KeyExtraKnown); len(rec) != 1 || rec["other"] == nil {
		t.Fatalf("both set: %v", rec)
	}
	if got := fs.AliasIgnored(); len(got) != 1 || got[0] != user {
		t.Fatalf("AliasIgnored = %v", got)
	}
	if ExtraKnownAliasWarning != `"additionalMarketplaces" is an alias for "extraKnownMarketplaces" and this file sets both; the "additionalMarketplaces" value was ignored. Use only "extraKnownMarketplaces".` {
		t.Fatal("warning text")
	}
}

// disableSideloadFlags (managed) and Claude Code's refusal text.
func TestSideloadFlags(t *testing.T) {
	fixture(t)
	if SideloadFlagsDisabled() {
		t.Fatal("on without the setting")
	}
	write(t, os.Getenv(settings.EnvManagedFile), `{"disableSideloadFlags":true}`)
	if !SideloadFlagsDisabled() {
		t.Fatal("off with the managed setting")
	}
	const tail = " disabled by your organization's managed settings (disableSideloadFlags). Plugins, custom agents, and MCP servers can only be loaded from sources your administrator has approved. Ask your administrator to remove disableSideloadFlags from managed settings, or use an approved marketplace / settings file instead."
	if got := SideloadFlagsMessage("--plugin-dir"); got != "--plugin-dir is"+tail {
		t.Fatal(got)
	}
	if got := SideloadFlagsMessage("--plugin-dir", "--agents"); got != "--plugin-dir, --agents are"+tail {
		t.Fatal(got)
	}
}
