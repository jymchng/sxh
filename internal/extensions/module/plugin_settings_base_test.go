package extmodule

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/plugins/market"
	"github.com/sxh-io/sxh/internal/settings"
)

// The settings.json at the root of an enabled marketplace plugin is the
// plugin base of the settings (knowledge 09: "Below the user layer: a
// plugin base"); a disabled plugin and a plugin without the file give
// nothing.
func TestPluginSettingsBase(t *testing.T) {
	root := t.TempDir()
	t.Setenv(settings.EnvUserFile, filepath.Join(root, "home", "settings.json"))
	t.Setenv(settings.EnvManagedFile, filepath.Join(root, "managed.json"))
	write := func(rel, body string) {
		t.Helper()
		f := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(f), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(f, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("mkt/.claude-plugin/marketplace.json", `{"name":"local-mkt","owner":{"name":"me"},"plugins":[
	 {"name":"alpha","source":"./plugins/alpha"},{"name":"beta","source":"./plugins/beta"},{"name":"gamma","source":"./plugins/gamma"}]}`)
	for _, n := range []string{"alpha", "beta", "gamma"} {
		write("mkt/plugins/"+n+"/.claude-plugin/plugin.json", `{"name":"`+n+`","version":"1.0.0"}`)
	}
	write("mkt/plugins/alpha/settings.json", `{"agent":"alpha:lead"}`)
	write("mkt/plugins/beta/settings.json", `{"agent":"beta:lead"}`)
	write("mkt/plugins/gamma/settings.json", `not json`)

	m := &Module{userDir: filepath.Join(root, "home")}
	mk := m.marketFor("", false)
	ctx := context.Background()
	src, err := market.ParseSource(filepath.Join(root, "mkt"), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := mk.AddMarketplace(ctx, src, ""); err != nil {
		t.Fatal(err)
	}
	for _, n := range []string{"alpha", "beta", "gamma"} {
		if _, err := mk.Install(ctx, n+"@local-mkt", ""); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := mk.SetEnabled("beta@local-mkt", "", false); err != nil {
		t.Fatal(err)
	}
	got := m.PluginSettingsBase("", false)
	if len(got) != 1 || got[0].Plugin != "alpha@local-mkt" || string(got[0].Data) != `{"agent":"alpha:lead"}` ||
		got[0].Path != filepath.Join(root, "mkt", "plugins", "alpha", "settings.json") {
		t.Fatalf("plugin base = %+v", got)
	}
}
