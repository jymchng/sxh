package plugins

import (
	"os"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func builtinFixture() (*Dialog, dialogs.Env) {
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default(),
		Now: time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)}
	d := New(List{})
	d.SetMods([]string{"turn-band", "tool-calls"}, nil)
	d.Tabs.Index = tabBuiltin
	d.Search = d.searchFor()
	return d, env
}

// capturePane reads the /plugin pane of a Claude Code capture: the rows
// from the tab row to the hint, trailing blanks trimmed.
func capturePane(t *testing.T, name string) []string {
	t.Helper()
	b, err := os.ReadFile("../../../../docs/mods/captures/" + name)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	in := false
	for _, l := range strings.Split(string(b), "\n") {
		if strings.HasPrefix(l, "  Plugins  Discover") {
			in = true
		}
		if in {
			out = append(out, strings.TrimRight(l, " "))
			if strings.HasPrefix(l, "  ↑/↓ to navigate") {
				break
			}
		}
	}
	return out
}

// MOD-118: the Built-in tab matches Claude Code 2.1.341's capture 66
// line for line, less the Security group (Privacy is Anthropic's own,
// left out by owner decision). 2.1.341 draws no part row under Plugin
// authoring (2.1.339's capture 29 had `└ plugin-authoring  MCP`) and
// lower-case key hints.
func TestBuiltinTabMatchesCapture(t *testing.T) {
	d, env := builtinFixture()
	want := capturePane(t, "66-2.1.341-plugin-menu-builtin-tab.txt")
	// Drop "", "    Security" and the Privacy row.
	var exp []string
	for i := 0; i < len(want); i++ {
		if strings.TrimSpace(want[i]) == "Security" {
			exp = exp[:len(exp)-1]
			i++
			continue
		}
		exp = append(exp, want[i])
	}
	lines := d.View(env, 120, 60)
	var got []string
	for _, l := range lines[1:] { // the ▔ rule row
		got = append(got, strings.TrimRight(term.StripANSI(l), " "))
	}
	if strings.Join(got, "\n") != strings.Join(exp, "\n") {
		t.Fatalf("Built-in tab:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(exp, "\n"))
	}
	// Colours: heading bold, ✔ 114, focused label 153 with its
	// description in the text colour, other descriptions 246.
	s := strings.Join(lines, "\n")
	for _, w := range []string{
		"\x1b[1mInterface",
		"\x1b[38;5;114m✔",
		"\x1b[38;5;153mExample prompts",
		"\x1b[38;5;246mThe tip line under the spinner",
		"\x1b[38;5;246m2 mods active · turn-band, tool-calls",
	} {
		if !strings.Contains(s, w) {
			t.Errorf("lacks %q in %q", w, s)
		}
	}
	if strings.Contains(s, "\x1b[38;5;246mThe example in an empty prompt") {
		t.Error("the focused row's description is dim")
	}
}

// MOD-118: Space switches the focused built-in off and on through the
// app.
func TestBuiltinTabSpaceToggles(t *testing.T) {
	d, env := builtinFixture()
	_, cmd := d.HandleKey(env, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "})
	if cmd == nil {
		t.Fatal("Space sent nothing")
	}
	if got := cmd(); got != (ToggleBuiltin{ID: "cc-plugin-example-prompts@builtin", On: false}) {
		t.Fatalf("got %#v", got)
	}
	d.SetMods(nil, map[string]bool{"cc-plugin-plugin-authoring@builtin": true})
	if s := screen(d, env); !strings.Contains(s, "◯ Plugin authoring") || strings.Contains(s, "mods active") {
		t.Fatalf("off row or summary:\n%s", s)
	}
}

// 22:90 (Claude Code 2.1.346, live): while the built-in guard is seated
// the Built-in tab lists it under Security, on, marked as required by
// the organization, with no switch; without the guard the row is absent.
func TestBuiltinTabGuardRow(t *testing.T) {
	d, env := builtinFixture()
	view := func() string {
		var b strings.Builder
		for _, l := range d.View(env, 120, 60) {
			b.WriteString(strings.TrimRight(term.StripANSI(l), " ") + "\n")
		}
		return b.String()
	}
	if strings.Contains(view(), "Security default") {
		t.Fatal("the guard's row shows without the guard")
	}
	d.SetGuard(true)
	got := view()
	if !strings.Contains(got, "    Security\n    ✔ Security default   Guards your organization's policy  🔒 required by your organization\n") {
		t.Fatalf("Built-in tab with the guard:\n%s", got)
	}
}

// Live 2.1.346 (captures cc-2.1.346/mod-guard, installed-tab and
// errors-tab): a plugin whose hooks module is not running reads
// `⚠ gp  Plugin  mod off · inline` in the Installed tab and has the
// Errors row `⚠ gp @ inline` over `⚠ Its hooks module is not running:
// <reason>`.
func TestModOffRows(t *testing.T) {
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode}
	d := New(List{Plugins: []Plugin{{Name: "gp", Scope: "inline", Status: "enabled"}}})
	d.SetModsOff([]ModOff{{Name: "gp", Provenance: "gp@inline", Reason: "hooks module left out by cc-plugin-sec-default"}}, nil)
	view := func() string {
		var b strings.Builder
		for _, l := range d.View(env, 120, 40) {
			b.WriteString(strings.TrimRight(term.StripANSI(l), " ") + "\n")
		}
		return b.String()
	}
	d.Tabs.Index = tabInstalled
	if got := strings.Join(strings.Fields(view()), " "); !strings.Contains(got, "⚠ gp Plugin mod off · inline") {
		t.Fatalf("Installed tab:\n%s", view())
	}
	d.ShowErrors()
	got := view()
	if !strings.Contains(got, "Errors (1)") || !strings.Contains(got, "⚠ gp @ inline\n") ||
		!strings.Contains(got, "  ⚠ Its hooks module is not running: hooks module left out by cc-plugin-sec-default\n") {
		t.Fatalf("Errors tab:\n%s", got)
	}
}
