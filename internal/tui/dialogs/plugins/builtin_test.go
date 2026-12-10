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
	d.SetMods([]string{"guard", "hello", "paper-look", "probe", "tool-calls", "turn-band"}, nil)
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

// MOD-118: the Built-in tab matches Claude Code 2.1.339's capture
// 29-plugin-menu-tab2 line for line, less the Security group (Privacy is
// Anthropic's own, left out by owner decision).
func TestBuiltinTabMatchesCapture(t *testing.T) {
	d, env := builtinFixture()
	want := capturePane(t, "29-plugin-menu-tab2.txt")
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
		"\x1b[38;5;246m6 mods active · guard, hello, paper-look, probe, tool-calls, turn-band",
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
// app; a sub-row follows its plugin.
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
	if d.BuiltinOn("cc-plugin-plugin-authoring@builtin/plugin-authoring") {
		t.Fatal("the MCP row stays on under a switched-off plugin")
	}
	if s := screen(d, env); !strings.Contains(s, "◯ Plugin authoring") || strings.Contains(s, "mods active") {
		t.Fatalf("off row or summary:\n%s", s)
	}
}
