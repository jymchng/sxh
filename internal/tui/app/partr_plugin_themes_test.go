package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// pluginThemeLink lists an enabled plugin with a theme file and a
// disabled plugin whose theme must not be offered.
func pluginThemeLink(t *testing.T) func(l *daemonlink.FakeLink) {
	dir := t.TempDir()
	ocean := filepath.Join(dir, "toolkit", "themes", "ocean.json")
	sun := filepath.Join(dir, "other", "themes", "sun.json")
	for _, p := range []string{ocean, sun} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(`{"base": "light", "overrides": {"accent": {"fg": "#ff0000"}}}`), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return func(l *daemonlink.FakeLink) {
		l.Respond("plugin.list", obj{"workspace": "/w", "trusted": true, "plugins": []obj{
			{"name": "toolkit", "scope": "user", "status": "enabled",
				"components": []obj{{"kind": "theme", "name": "toolkit:ocean", "path": ocean}, {"kind": "command", "name": "toolkit:deploy"}}},
			{"name": "other", "scope": "user", "status": "disabled",
				"components": []obj{{"kind": "theme", "name": "other:sun", "path": sun}}},
		}})
	}
}

// EXT-13: /theme offers the themes of enabled plugins after the custom
// themes; choosing one applies it and saves its namespaced name.
func TestThemePickerListsPluginThemes(t *testing.T) {
	f := cfgFixture(t, nil, pluginThemeLink(t), "plugins")
	f.send(tea.WindowSizeMsg{Width: 100, Height: 50})
	f.command("/theme")
	f.mustContain("ocean (toolkit plugin)")
	if strings.Contains(f.screen(), "sun") {
		t.Fatal("a disabled plugin's theme is offered")
	}
	for !strings.Contains(f.screen(), "❯ ✔ ocean") && !strings.Contains(f.screen(), "❯   ocean") {
		f.key("down")
	}
	f.key("enter")
	if f.m.th.Name != "toolkit:ocean" || f.m.th.Dark {
		t.Fatalf("theme %q dark=%v", f.m.th.Name, f.m.th.Dark)
	}
	if got := settingsJSON(t, f)["theme"]; got != "toolkit:ocean" {
		t.Fatalf("saved theme %v", got)
	}
	if f.m.themeName() != "toolkit:ocean" {
		t.Fatalf("themeName %q", f.m.themeName())
	}
	// Focus reload keeps the plugin theme (it re-reads the plugin file).
	cmd := f.m.reloadTheme()
	if cmd == nil {
		t.Fatal("no reload for a plugin theme")
	}
	if r := cmd().(themeMsg); r.err != nil || r.th.Name != "toolkit:ocean" {
		t.Fatalf("reload: %v %v", r.th, r.err)
	}
}

// EXT-13: a saved plugin theme is applied once plugin.list arrives; one
// that is no longer offered is reported and the default stays.
func TestSavedPluginThemeAppliedAtAttach(t *testing.T) {
	f := cfgFixture(t, map[string]string{"settings.json": `{"theme": "toolkit:ocean"}`}, pluginThemeLink(t), "plugins")
	if f.m.th.Name != "toolkit:ocean" {
		t.Fatalf("theme %q after attach", f.m.th.Name)
	}
	g := cfgFixture(t, map[string]string{"settings.json": `{"theme": "other:sun"}`}, pluginThemeLink(t), "plugins")
	g.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	if g.m.th.Name == "other:sun" {
		t.Fatal("a disabled plugin's theme was applied")
	}
	g.mustContain("Theme other:sun is not available")
}

// The start-up resolver draws the default theme for a plugin name and
// reports no missing file.
func TestResolvePluginThemeName(t *testing.T) {
	th, err := theme.Resolve("toolkit:ocean", t.TempDir(), false)
	if err != nil || th == nil || th.Name != theme.Default().Name {
		t.Fatalf("%v %v", th, err)
	}
	if theme.IsPluginName("a/b:c") || theme.IsPluginName(":x") || !theme.IsPluginName("p:x") {
		t.Fatal("IsPluginName")
	}
}
