package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// scriptPluginOptions is a plugin "optp" with userConfig options and an
// MCPB server "bunsrv" with its own (Claude Code 2.1.351 captures
// cc-2.1.351/r2-plugopts).
func scriptPluginOptions(l *daemonlink.FakeLink) {
	l.Respond("plugin.list", obj{"workspace": "/home/dev/src/calc", "trusted": true, "plugins": []obj{
		{"name": "optp", "id": "optp@optm", "marketplace": "optm", "version": "1.0.0", "scope": "user", "dir": "/home/dev/m/optp",
			"status": "enabled", "digest": "aaaa", "counts": obj{}, "options": true, "option_servers": []string{"bunsrv"}},
	}})
	one, nine := 1.0, 9.0
	l.Handle("plugin.options.get", func(p any) (any, error) {
		var params struct{ Server string }
		_ = daemonlink.Params(daemonlink.FakeCall{Method: "plugin.options.get", Args: []any{p}}, &params)
		if params.Server == "bunsrv" {
			return obj{"plugin": "optp@optm", "name": "optp", "server": "bunsrv", "missing": []string{}, "fields": []obj{
				{"key": "greeting", "type": "string", "title": "Greeting", "description": "Hello text", "required": true, "value": "hi", "saved": true},
				{"key": "secret", "type": "string", "title": "Secret", "sensitive": true, "required": true, "value": "", "saved": true},
			}}, nil
		}
		return obj{"plugin": "optp@optm", "name": "optp", "missing": []string{"api_token", "region"}, "fields": []obj{
			{"key": "api_token", "type": "string", "title": "API token", "description": "The service token", "required": true, "sensitive": true, "value": ""},
			{"key": "region", "type": "string", "title": "Region", "description": "Service region", "required": true, "value": ""},
			{"key": "level", "type": "number", "title": "Level", "description": "A number", "default": 3, "min": one, "max": nine, "value": ""},
			{"key": "verbose", "type": "boolean", "title": "Verbose", "description": "Talk more", "value": ""},
		}}, nil
	})
	l.Respond("plugin.options.set", obj{"plugin": "optp@optm", "name": "optp", "fields": []obj{}, "missing": []string{}})
	l.Respond("extensions.reload", obj{"workspace": "/home/dev/src/calc", "trusted": true, "off": false, "counts": obj{"plugins": 1}})
}

// `/plugin configure <plugin>` opens Claude Code's options dialog: the
// rows, an empty required option marked "*", Save naming the first
// problem, a secret masked off focus, a boolean picker; Save sends the
// values and records "Saved plugin options", Esc "Kept plugin options".
func TestPluginConfigureDialog(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptPluginOptions), append([]string{"plugins", "plugin_options", "extensions_reload"}, recFeatures...)...)
	f.command("/plugin configure optp")
	f.mustContain("Configure optp", "Plugin options", "API token*", "Region*", "Level", "Verbose    false", "The service token",
		"↑/↓ to move · enter to continue · esc to cancel")
	f.typeText("tok")
	f.mustContain("API token  tok")
	f.key("enter") // Region
	f.mustContain("API token  ***", "Service region")
	f.typeText("eu")
	f.key("enter")
	f.typeText("12")
	f.key("enter") // Verbose
	f.mustContain("◀ false ▶", "↑/↓ to move · ←/→ to change · enter to continue · esc to cancel")
	f.key("right")
	f.key("enter") // Save
	f.mustContain("Save · It takes a number between 1 and 9.")
	f.key("enter")
	if n := len(f.link.CallsTo("plugin.options.set")); n != 0 {
		t.Fatalf("saved with a problem: %d", n)
	}
	f.key("up")
	f.key("up")
	f.key("backspace")
	f.key("backspace")
	f.typeText("7")
	f.key("down")
	f.key("down")
	f.key("enter")
	var set struct {
		Plugin string             `json:"plugin"`
		Values map[string]*string `json:"values"`
	}
	lastParams(t, f.link, "plugin.options.set", &set)
	got := map[string]string{}
	for k, v := range set.Values {
		got[k] = *v
	}
	if set.Plugin != "optp@optm" || got["api_token"] != "tok" || got["region"] != "eu" || got["level"] != "7" || got["verbose"] != "true" {
		t.Fatalf("set %+v %v", set, got)
	}
	wantRecords(t, f, "plugin configure optp: Saved plugin options", "reload-plugins : Reloaded: 1 plugin")

	f.command("/plugin configure optp")
	f.mustContain("Configure optp")
	f.key("esc")
	wantRecord(t, f, "plugin", "configure optp", "Kept plugin options", "", false)
}

// The menu's "Configure" opens an MCPB server's options: a saved
// secret shows "(unchanged)" and is left out of the values (kept).
func TestPluginConfigureServerFromMenu(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptPluginOptions), append([]string{"plugins", "plugin_options", "extensions_reload"}, recFeatures...)...)
	f.command("/plugin manage optp")
	f.mustContain("Configure", "Configure options")
	scr := f.screen()
	if strings.Index(scr, "Configure options") < strings.Index(scr, "Uninstall") {
		t.Fatalf("Configure options before Uninstall:\n%s", scr)
	}
	f.key("3") // Configure (Disable, favorites, Configure, …)
	f.mustContain("Configure bunsrv", "Plugin: optp", "Greeting  hi", "Secret    (unchanged)", "Plugins")
	f.key("down")
	f.key("down")
	f.key("enter")
	var set struct {
		Server string             `json:"server"`
		Values map[string]*string `json:"values"`
	}
	lastParams(t, f.link, "plugin.options.set", &set)
	if _, sent := set.Values["secret"]; set.Server != "bunsrv" || sent || set.Values["greeting"] == nil || *set.Values["greeting"] != "hi" {
		t.Fatalf("set %+v", set)
	}
	wantRecords(t, f, "plugin manage optp: Saved plugin options", "reload-plugins : Reloaded: 1 plugin")
	if f.topID() != "" {
		t.Fatalf("menu still open: %q", f.topID())
	}
}

// wantRecords checks the last records, in order ("<command> <args>:
// <output prefix>").
func wantRecords(t *testing.T, f *fixture, want ...string) {
	t.Helper()
	calls := f.link.CallsTo("session.record_local_command")
	if len(calls) < len(want) {
		t.Fatalf("%d records, want %d", len(calls), len(want))
	}
	for i, w := range want {
		var p recParams
		if err := daemonlink.Params(calls[len(calls)-len(want)+i], &p); err != nil {
			t.Fatal(err)
		}
		got := p.Command + " " + p.Args + ": " + p.out()
		if !strings.HasPrefix(got, w) {
			t.Fatalf("record %d: %q, want %q", i, got, w)
		}
	}
}

// Turning on a plugin a required option of which has no value asks for
// its options, as Claude Code 2.1.351 does (capture
// tui-optp-enable-prompt): Save says "✔ Turned on and configured …",
// Esc "Turned on the plugin, skipped its options. …".
func TestPluginEnableAsksForOptions(t *testing.T) {
	for _, save := range []bool{true, false} {
		f := newTUI4Fixture(t, withRecords(func(l *daemonlink.FakeLink) {
			scriptPluginOptions(l)
			l.Respond("plugin.list", obj{"workspace": "/home/dev/src/calc", "trusted": true, "plugins": []obj{
				{"name": "optp", "id": "optp@optm", "marketplace": "optm", "version": "1.0.0", "scope": "user", "dir": "/home/dev/m/optp",
					"status": "disabled", "digest": "aaaa", "enabled_digest": "aaaa", "counts": obj{}, "options": true},
			}})
			l.Respond("plugin.enable", obj{"name": "optp", "scope": "user", "status": "enabled"})
		}), append([]string{"plugins", "plugin_options", "extensions_reload"}, recFeatures...)...)
		f.command("/plugin manage optp")
		f.mustContain("Enable plugin")
		f.key("1")
		f.mustContain("Enable optp") // the review sxh asks for first
		f.key("1")
		f.mustContain("Configure optp", "API token*")
		if save {
			f.typeText("tok")
			f.key("enter")
			f.typeText("eu")
			f.key("down")
			f.key("down")
			f.key("down")
			f.key("enter")
			f.mustContain("✔ Turned on and configured optp. Applies when you close this menu.")
		} else {
			f.key("esc")
			f.mustContain("Turned on the plugin, skipped its options. Applies when you close this menu.")
		}
		if f.topID() != "plugin" {
			t.Fatalf("top %q", f.topID())
		}
	}
}

// D352-44 (Claude Code 2.1.352: "mouse clicks did not move the cursor
// in a plugin's input field"): a click on an option's row focuses it,
// and in a text field puts the cursor on the clicked character; typing
// and Backspace work at the cursor, ←/→ move it.
func TestPluginConfigureClickMovesCursor(t *testing.T) {
	f := newTUI4Fixture(t, withRecords(scriptPluginOptions), append([]string{"plugins", "plugin_options", "extensions_reload"}, recFeatures...)...)
	f.send(tea.WindowSizeMsg{Width: 100, Height: 40})
	f.command("/plugin configure optp")
	f.key("down") // Region
	f.typeText("eu-west")
	if !f.m.o.Term.MouseClicks {
		t.Skip("no mouse in this fixture")
	}
	lines, _ := f.m.Render(100, 40)
	row, col := -1, -1
	for i, l := range lines {
		if p := term.StripANSI(l); strings.Contains(p, "Region") && strings.Contains(p, "eu-west") {
			row, col = i, term.Width(p[:strings.Index(p, "eu-west")])
		}
	}
	if row < 0 {
		t.Fatalf("no Region row:\n%s", f.screen())
	}
	f.key("up")                                                          // the focus leaves the row; the click brings it back
	f.send(tea.MouseClickMsg{X: col + 2, Y: row, Button: tea.MouseLeft}) // on "-"
	f.typeText("X")
	f.mustContain("euX-west")
	f.key("backspace")
	f.key("left")
	f.typeText("Y")
	f.mustContain("eYu-west")
	f.send(tea.MouseClickMsg{X: col + 40, Y: row, Button: tea.MouseLeft}) // past the text: its end
	f.typeText("Z")
	f.mustContain("eYu-westZ")
	// A click on another option's row focuses it.
	f.send(tea.MouseClickMsg{X: col, Y: row + 2, Button: tea.MouseLeft})
	f.mustContain("◀ false ▶")
}
