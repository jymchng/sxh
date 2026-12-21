package market

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Claude Code 2.1.353 (D353-12; captures/cc-2.1.353/plugin-delisted):
// with "forceRemoveDeletedPlugins": true a marketplace's delisted
// plugins are uninstalled (record, enabledPlugins entry, options,
// data); without it they stay; a delisted id that managed
// pluginRedirects names is kept.
func TestRemoveDelistedPlugins(t *testing.T) {
	m, mkt, _ := fixture(t)
	ctx := context.Background()
	src, err := ParseSource(mkt, "/")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.AddMarketplace(ctx, src, ScopeUser); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"alpha@local-mkt", "beta@local-mkt"} {
		if _, err := m.Install(ctx, id, ""); err != nil {
			t.Fatal(err)
		}
	}
	data := m.DataDir("beta@local-mkt")
	write(t, filepath.Join(data, "x"), "y")
	catalog := filepath.Join(mkt, ".claude-plugin", "marketplace.json")
	onlyAlpha := func(force string) {
		write(t, catalog, `{"name":"local-mkt","owner":{"name":"me"},`+force+`"plugins":[{"name":"alpha","source":"./plugins/alpha"}]}`)
	}
	// Without the flag: nothing goes.
	onlyAlpha("")
	if res := m.RemoveDelisted(); len(res.Removed) != 0 {
		t.Fatalf("removed without forceRemoveDeletedPlugins: %v", res.Removed)
	}
	// A managed redirect names beta: it stays.
	onlyAlpha(`"forceRemoveDeletedPlugins":true,`)
	write(t, filepath.Join(filepath.Dir(m.Dir), "..", "managed.json"), `{"pluginRedirects":{"beta@local-mkt":"beta@other"}}`)
	if res := m.RemoveDelisted(); len(res.Removed) != 0 || len(res.Notes) != 1 {
		t.Fatalf("a redirected id was removed: %+v", res)
	}
	write(t, filepath.Join(filepath.Dir(m.Dir), "..", "managed.json"), `{}`)
	res := m.RemoveDelisted()
	if !slices.Equal(res.Removed, []string{"beta@local-mkt"}) {
		t.Fatalf("removed %+v", res)
	}
	installed, _ := m.Installed()
	if _, ok := installed["beta@local-mkt"]; ok {
		t.Fatal("beta is still installed")
	}
	if _, ok := installed["alpha@local-mkt"]; !ok {
		t.Fatal("alpha was removed")
	}
	if _, set := m.Settings.Record(ScopeUser, KeyEnabledPlugins)["beta@local-mkt"]; set {
		t.Fatal("beta's enabledPlugins entry stayed")
	}
	if _, err := os.Stat(data); !os.IsNotExist(err) {
		t.Fatalf("beta's data folder stayed: %v", err)
	}
}
