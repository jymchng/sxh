package app

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

func argLabels(l composer.ArgList) []string {
	var out []string
	for _, r := range l.Rows {
		out = append(out, r.Label)
	}
	return out
}

// CMD-53: the fixed-value providers (Claude Code 2.1.337 _xt): /color and
// /tui list their values; a typed prefix filters; a whole value or a
// second word lists nothing.
func TestArgCompletionsFixedValues(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	got := f.m.commandArgs("/color ")
	if want := []string{"red", "blue", "green", "yellow", "purple", "orange", "pink", "cyan", "default"}; !reflect.DeepEqual(argLabels(got), want) {
		t.Fatalf("/color: %v", argLabels(got))
	}
	if got.SelectFirst {
		t.Fatal("a provider's first row must not be selected")
	}
	if r := got.Rows[0]; r.Replacement != "/color red" || r.Partial {
		t.Fatalf("row %+v", r)
	}
	if got := argLabels(f.m.commandArgs("/color p")); !reflect.DeepEqual(got, []string{"purple", "pink"}) {
		t.Fatalf("/color p: %v", got)
	}
	for _, d := range []string{"/color red", "/color red ", "/color red b", "/nosuch ", "/help "} {
		if got := f.m.commandArgs(d); len(got.Rows) != 0 {
			t.Fatalf("%q: %v", d, argLabels(got))
		}
	}
	if got := argLabels(f.m.commandArgs("/tui ")); !reflect.DeepEqual(got, []string{"classic", "fullscreen"}) {
		t.Fatalf("/tui: %v", got)
	}
}

// CMD-53: /effort lists the levels with their descriptions and "auto".
func TestArgCompletionsEffort(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	got := f.m.commandArgs("/effort ")
	labels := argLabels(got)
	if len(labels) < 2 || labels[0] != "low" || !strings.Contains(strings.Join(labels, " "), "auto") {
		t.Fatalf("/effort: %v", labels)
	}
	for _, r := range got.Rows {
		if r.Label == "auto" && r.Desc != "Use the default level" {
			t.Fatalf("auto: %q", r.Desc)
		}
		if r.Label == "low" && r.Desc == "" {
			t.Fatal("low has no description")
		}
	}
}

// CMD-53: /config completes its keys as "key=" with the values as the
// description, then "key=value" (Claude Code's
// getConfigArgumentCompletions).
func TestArgCompletionsConfig(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	got := f.m.commandArgs("/config them")
	if len(got.Rows) != 1 || got.Rows[0].Label != "theme=" || got.Rows[0].Replacement != "/config theme=" || !got.Rows[0].Partial {
		t.Fatalf("/config them: %+v", got.Rows)
	}
	if !strings.Contains(got.Rows[0].Desc, " | ") {
		t.Fatalf("description %q", got.Rows[0].Desc)
	}
	got = f.m.commandArgs("/config theme=da")
	if len(got.Rows) == 0 {
		t.Fatal("/config theme=da lists nothing")
	}
	for _, r := range got.Rows {
		if !strings.HasPrefix(r.Label, "theme=da") || r.Partial || r.Replacement != "/config "+r.Label {
			t.Fatalf("row %+v", r)
		}
	}
	all := f.m.commandArgs("/config ")
	if len(all.Rows) != argMaxRows {
		t.Fatalf("%d rows, want Claude Code's %d", len(all.Rows), argMaxRows)
	}
	if !sortedStrings(argLabels(all)) {
		t.Fatalf("keys are not sorted: %v", argLabels(all))
	}
}

func sortedStrings(s []string) bool {
	for i := 1; i < len(s); i++ {
		if s[i-1] > s[i] {
			return false
		}
	}
	return true
}

// CMD-53: /mcp completes its verbs, then the servers the verb applies to
// and "all" (Claude Code's getMcpArgumentCompletions).
func TestArgCompletionsMCP(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("mcp.list", map[string]any{"servers": []map[string]any{
			{"name": "alpha", "enabled": true, "status": "connected"},
			{"name": "beta", "enabled": true, "status": "failed"},
			{"name": "gamma", "enabled": false, "status": "disabled"},
			{"name": "ide", "enabled": true, "status": "connected"},
		}})
	}, "mcp")
	got := f.m.commandArgs("/mcp ")
	if want := []string{"reconnect", "enable", "disable"}; !reflect.DeepEqual(argLabels(got), want) {
		t.Fatalf("/mcp: %v", argLabels(got))
	}
	if r := got.Rows[0]; r.Desc != "Reconnect a server" || r.Replacement != "/mcp reconnect " || !r.Partial {
		t.Fatalf("verb row %+v", r)
	}
	f.typeText("/mcp reconnect ") // typing the verb reads the servers
	got = f.m.commandArgs("/mcp reconnect ")
	if want := []string{"alpha", "beta", "all"}; !reflect.DeepEqual(argLabels(got), want) {
		t.Fatalf("/mcp reconnect: %v", argLabels(got))
	}
	if got.Rows[1].Desc != "failed" || got.Rows[2].Desc != "Servers that failed or need sign-in" || got.Rows[1].Replacement != "/mcp reconnect beta" {
		t.Fatalf("rows %+v", got.Rows)
	}
	if got := argLabels(f.m.commandArgs("/mcp enable ")); !reflect.DeepEqual(got, []string{"gamma", "all"}) {
		t.Fatalf("/mcp enable: %v", got)
	}
	if got := argLabels(f.m.commandArgs("/mcp disable a")); !reflect.DeepEqual(got, []string{"alpha", "all"}) {
		t.Fatalf("/mcp disable a: %v", got)
	}
}

// CMD-53: /cd and /add-dir complete directories (Claude Code's dAr):
// folders only, none that starts with a dot, the first row selected, and
// Tab writes the path with a slash and lists the next level.
func TestArgCompletionsDirectories(t *testing.T) {
	root := t.TempDir()
	for _, d := range []string{"alpha/inner", "Alps", "beta", ".hidden"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(root, "afile"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f := newTUI4Fixture(t, nil, "session_move", "workspace_roots")
	if got := f.m.commandArgs("/cd "); len(got.Rows) != 0 {
		t.Fatalf("no path typed: %v", argLabels(got))
	}
	got := f.m.commandArgs("/cd " + root + "/")
	if want := []string{"Alps/", "alpha/", "beta/"}; !reflect.DeepEqual(argLabels(got), want) {
		t.Fatalf("folders: %v", argLabels(got))
	}
	if !got.SelectFirst || got.Rows[0].Desc != "directory" || !got.Rows[0].Partial {
		t.Fatalf("list %+v", got)
	}
	got = f.m.commandArgs("/add-dir " + root + "/AL")
	if want := []string{"Alps/", "alpha/"}; !reflect.DeepEqual(argLabels(got), want) {
		t.Fatalf("prefix, case ignored: %v", argLabels(got))
	}
	if got.Rows[1].Replacement != "/add-dir "+root+"/alpha/" {
		t.Fatalf("replacement %q", got.Rows[1].Replacement)
	}
	// On the screen: the rows above the prompt, the first one selected;
	// Tab takes it and lists the next level.
	f.typeText("/cd " + root + "/alph")
	scr := f.screen()
	if !strings.Contains(scr, "❯ alpha/") || !strings.Contains(scr, "directory") {
		t.Fatalf("no directory row:\n%s", scr)
	}
	f.key("tab")
	if got := f.m.comp.Value(); got != "/cd "+root+"/alpha/" {
		t.Fatalf("Tab wrote %q", got)
	}
	if scr := f.screen(); !strings.Contains(scr, "❯ inner/") {
		t.Fatalf("the next level is not listed:\n%s", scr)
	}
}

// CMD-53: /resume <text> lists the sessions whose title holds the text;
// no row is selected, so Enter submits what was typed, and Tab writes
// the session's id.
func TestArgCompletionsResumeTitles(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		l.Respond("session.list", map[string]any{"sessions": []map[string]any{
			{"id": "ses-aaa", "name": "Fix the parser", "updated_at": fixedNow.Add(-16 * 60e9)},
			{"id": "ses-bbb", "name": "Parser benchmarks", "updated_at": fixedNow.Add(-3600e9)},
			{"id": "ses-ccc", "name": "Docs", "updated_at": fixedNow},
			{"id": "ses-ddd", "updated_at": fixedNow},
		}})
	}, "session_list")
	f.typeText("/resume pars")
	got := f.m.commandArgs("/resume pars")
	if want := []string{"Fix the parser", "Parser benchmarks"}; !reflect.DeepEqual(argLabels(got), want) {
		t.Fatalf("titles: %v", argLabels(got))
	}
	if got.SelectFirst || got.Rows[0].Replacement != "/resume ses-aaa" || got.Rows[0].Partial {
		t.Fatalf("list %+v", got)
	}
	if !strings.HasPrefix(got.Rows[0].Desc, "16 minutes ago") {
		t.Fatalf("description %q", got.Rows[0].Desc)
	}
	if scr := f.screen(); !strings.Contains(scr, "Fix the parser") || strings.Contains(scr, "❯ Fix the parser") {
		t.Fatalf("rows:\n%s", scr)
	}
	f.key("tab")
	if got := f.m.comp.Value(); got != "/resume ses-aaa" {
		t.Fatalf("Tab wrote %q", got)
	}
}

// CMD-53: a provider's rows are drawn above the prompt with no row
// selected: Tab takes the first one, Enter runs what was typed, and an
// arrowed row is taken by Enter.
func TestArgMenuKeys(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	f.typeText("/tui ")
	scr := f.screen()
	if !strings.Contains(scr, "classic") || !strings.Contains(scr, "fullscreen") || strings.Contains(scr, "❯ classic") {
		t.Fatalf("rows:\n%s", scr)
	}
	f.key("tab")
	if got := f.m.comp.Value(); got != "/tui classic" {
		t.Fatalf("Tab wrote %q", got)
	}
	g := newTUI4Fixture(t, nil)
	g.typeText("/tui f")
	g.key("down")
	if scr := g.screen(); !strings.Contains(scr, "❯ fullscreen") {
		t.Fatalf("Down does not select:\n%s", scr)
	}
}

// Review C item 14: a command whose state predicate is false is not
// listed and typing it is unknown (Claude Code's isEnabled; /scroll-speed
// in a JetBrains terminal).
func TestCommandEnabledPredicate(t *testing.T) {
	t.Setenv("TERMINAL_EMULATOR", "JetBrains-JediTerm")
	f := newTUI4Fixture(t, nil)
	for _, e := range f.m.commandEntries() {
		if e.Command.Name == "scroll-speed" {
			t.Fatal("/scroll-speed is listed in a JetBrains terminal")
		}
	}
	f.command("/scroll-speed")
	if scr := f.screen(); !strings.Contains(scr, "∷ Unknown command: /scroll-speed") {
		t.Fatalf("not unknown:\n%s", scr)
	}
}
