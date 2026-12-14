package config

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

func env() dialogs.Env {
	return dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}
}

// rows are a few rows of each kind, as the app builds them.
func rows() []Setting {
	return []Setting{
		{Key: "autoCompact", Label: "Auto-compact", Kind: Bool, Value: On},
		{Key: "autoCompactWindow", Label: "Auto-compact window", Kind: Menu, Value: "auto",
			Options: []Option{{Value: "auto", Label: "auto"}, {Value: "100000", Label: "100k tokens"}},
			Desc:    "Applies to gpt-6-luna. Larger sizes use more tokens, especially when resuming long sessions."},
		{Key: "workflowSizeGuideline", Label: "Dynamic workflow size", Kind: Enum, Value: "medium", Display: "medium (default)",
			Options: []Option{{Value: "unrestricted", Label: "unrestricted"}, {Value: "small", Label: "small (aim for <5 agents)"},
				{Value: "medium", Label: "medium (aim for <10 agents)"}, {Value: "large", Label: "large (aim for <50 agents)"}}},
		{Key: "language", Label: "Language", Kind: Text, Display: "Default (English)", Desc: "Response and voice language",
			Placeholder: "e.g., Japanese, 日本語, Español…", Footnote: "Leave empty for default (English)"},
		{Key: "model", Label: "Model", Kind: Open, Value: "gpt-6-luna"},
	}
}

func plain(lines []string) string { return ansi.Strip(strings.Join(lines, "\n")) }

func msgOf(cmd tea.Cmd) tea.Msg {
	if cmd == nil {
		return nil
	}
	return cmd()
}

// CONF-125: the Config tab opens on the search line, ↓ enters the list,
// ↑ from the first row goes back to it and ↑ again to the tab bar; the
// list wraps from the last row to the first; the hints are Claude
// Code's for each place and row kind.
func TestSettingsFocusAndHintsAsClaudeCode(t *testing.T) {
	s, e := NewSettings(rows()), env()
	if s.InList() || s.Hint(true, false) != "↓ to navigate · ↑ to switch tabs · esc to go back" {
		t.Fatalf("search hint %q", s.Hint(true, false))
	}
	out := plain(s.Lines(e, 100, 20))
	if !strings.Contains(out, "⌕ Search settings…") || !strings.Contains(out, "❯ Auto-compact") {
		t.Fatalf("view:\n%s", out)
	}
	s.HandleAction(e, keymap.SelectNext, "")
	want := map[string]string{
		"autoCompact":           "↑/↓ to navigate · space to toggle · / to search · esc to close",
		"autoCompactWindow":     "↑/↓ to navigate · / to search · enter to open · esc to close",
		"workflowSizeGuideline": "↑/↓ to navigate · ←/→ to adjust · / to search · esc to close",
		"language":              "↑/↓ to navigate · / to search · enter to open · esc to close",
		"model":                 "↑/↓ to navigate · / to search · enter to open · esc to close",
	}
	for i, r := range rows() {
		if got := s.Hint(true, false); got != want[r.Key] {
			t.Errorf("row %d %s hint %q", i, r.Key, got)
		}
		s.HandleAction(e, keymap.SelectNext, "")
	}
	// Five rows: the fifth ↓ wrapped to the first.
	if r, _ := s.focused(); r.Key != "autoCompact" {
		t.Fatalf("no wrap: %s", r.Key)
	}
	s.HandleAction(e, keymap.SelectPrev, "")
	if s.InList() {
		t.Fatal("↑ on the first row stays in the list")
	}
	s.HandleAction(e, keymap.SelectPrev, "")
	if s.Hint(true, false) != "↓ to navigate · ←/→ to switch · esc to close" {
		t.Fatalf("tab bar hint %q", s.Hint(true, false))
	}
	if ok, _ := s.HandleAction(e, keymap.TabsNext, ""); ok {
		t.Fatal("→ on the tab bar is not the dialog's")
	}
	s.HandleAction(e, keymap.SelectNext, "")
	s.type_("compact")
	if s.Hint(true, false) != "↓ to navigate · ↑ to switch tabs · esc to clear" {
		t.Fatalf("query hint %q", s.Hint(true, false))
	}
	s.HandleAction(e, keymap.SelectNext, "")
	// The name field is the longest name listed and two cells (Claude
	// Code 2.1.346, live search "editor").
	if out := plain(s.Lines(e, 100, 20)); !strings.Contains(out, "❯ Auto-compact"+strings.Repeat(" ", 9)+"on") {
		t.Fatalf("filtered:\n%s", out)
	}
	ok, _ := s.HandleAction(e, keymap.SelectCancel, "")
	if ok {
		t.Fatal("Esc in the list does not close")
	}
}

// CONF-126: Space toggles, ←/→ cycle an enum (shown "‹ value ›" while
// highlighted), Enter opens a submenu over the whole pane with ✔ on the
// current value, and a Text row takes typed text.
func TestSettingsChangeIntents(t *testing.T) {
	s, e := NewSettings(rows()), env()
	s.HandleAction(e, keymap.SelectNext, "")
	if c, ok := msgOf(s.HandleActionCmd(e, ActToggle)).(Changed); !ok || c != (Changed{"autoCompact", Off}) {
		t.Fatalf("toggle: %v", c)
	}
	s.HandleAction(e, keymap.SelectNext, "")
	s.HandleAction(e, keymap.SelectNext, "")
	if out := plain(s.Lines(e, 100, 20)); !strings.Contains(out, "❯ Dynamic workflow size"+strings.Repeat(" ", 2)+"‹ medium (default) ›") {
		t.Fatalf("enum row:\n%s", out)
	}
	if c, _ := msgOf(s.HandleActionCmd(e, keymap.TabsNext)).(Changed); c.Value != "large" {
		t.Fatalf("→: %v", c)
	}
	if c, _ := msgOf(s.HandleActionCmd(e, keymap.TabsPrev)).(Changed); c.Value != "small" {
		t.Fatalf("←: %v", c)
	}
	s.HandleAction(e, keymap.SelectPrev, "")
	s.HandleAction(e, keymap.SelectAccept, "")
	if !s.FullPane() || s.Submenu() != "autoCompactWindow" || s.Hint(true, false) != "↑/↓ to navigate · enter to select · esc to go back" {
		t.Fatalf("submenu %q %q", s.Submenu(), s.Hint(true, false))
	}
	out := plain(s.Lines(e, 100, 20))
	if !strings.Contains(out, "Auto-compact window") || !strings.Contains(out, "Applies to gpt-6-luna.") || !strings.Contains(out, "❯ ✔ auto") || !strings.Contains(out, "    100k tokens") {
		t.Fatalf("submenu:\n%s", out)
	}
	s.HandleAction(e, keymap.SelectNext, "")
	if c, _ := msgOf(s.HandleActionCmd(e, keymap.SelectAccept)).(Changed); c != (Changed{"autoCompactWindow", "100000"}) || s.FullPane() {
		t.Fatalf("select: %v", c)
	}
	s.HandleAction(e, keymap.SelectNext, "")
	s.HandleAction(e, keymap.SelectNext, "")
	s.HandleAction(e, keymap.SelectAccept, "")
	if s.Hint(true, false) != "enter to save · esc to go back" {
		t.Fatalf("text hint %q", s.Hint(true, false))
	}
	if out := plain(s.Lines(e, 100, 20)); !strings.Contains(out, "> e.g., Japanese") || !strings.Contains(out, "Leave empty for default (English)") {
		t.Fatalf("text:\n%s", out)
	}
	s.HandleKey(e, tea.KeyPressMsg{Code: 'F', Text: "French"})
	if c, _ := msgOf(s.HandleActionCmd(e, keymap.SelectAccept)).(Changed); c != (Changed{"language", "French"}) {
		t.Fatalf("text: %v", c)
	}
	s.HandleAction(e, keymap.SelectNext, "")
	if o, ok := msgOf(s.HandleActionCmd(e, keymap.SelectAccept)).(Opened); !ok || o.Key != "model" {
		t.Fatalf("open: %v", o)
	}
	// Esc leaves a submenu without a change.
	s.HandleAction(e, keymap.SelectNext, "")
	s.HandleAction(e, keymap.SelectNext, "")
	s.HandleAction(e, keymap.SelectAccept, "")
	if _, cmd := s.HandleAction(e, keymap.SelectCancel, ""); cmd != nil || s.FullPane() {
		t.Fatal("Esc in a submenu")
	}
}

// HandleActionCmd is HandleAction's command (tests).
func (s *Settings) HandleActionCmd(e dialogs.Env, a keymap.Action) tea.Cmd {
	_, cmd := s.HandleAction(e, a, "")
	return cmd
}

func TestSettingsSetRowsKeepsTheHighlight(t *testing.T) {
	s, e := NewSettings(rows()), env()
	s.HandleAction(e, keymap.SelectNext, "")
	s.HandleAction(e, keymap.SelectNext, "")
	s.HandleAction(e, keymap.SelectNext, "")
	rs := rows()
	rs = append([]Setting{{Key: "new", Label: "New", Kind: Bool, Value: On}}, rs...)
	s.SetRows(rs)
	if r, _ := s.focused(); r.Key != "workflowSizeGuideline" {
		t.Fatalf("highlight on %s", r.Key)
	}
	if len(s.Rows()) != 6 || s.Query() != "" {
		t.Fatal("rows")
	}
}

func TestSettingsListScrollsWithinTheRows(t *testing.T) {
	var many []Setting
	for i := 0; i < 30; i++ {
		many = append(many, Setting{Key: string(rune('a' + i%26)), Label: "Row " + string(rune('A'+i%26)), Kind: Bool, Value: On})
	}
	s, e := NewSettings(many), env()
	out := s.Lines(e, 80, 12)
	if len(out) > 12 || !strings.Contains(plain(out), "↓ 21 more") {
		t.Fatalf("lines %d:\n%s", len(out), plain(out))
	}
	for i := 0; i < 29; i++ {
		s.HandleAction(e, keymap.SelectNext, "")
	}
	if out := plain(s.Lines(e, 80, 12)); !strings.Contains(out, "↑ ") || !strings.Contains(out, "more") {
		t.Fatalf("scrolled:\n%s", out)
	}
	if !strings.Contains(plain(NewSettings(nil).Lines(e, 80, 10)), "No settings") {
		t.Fatal("empty")
	}
}

type stubTab struct{ name string }

func (s stubTab) HandleAction(dialogs.Env, keymap.Action, string) (bool, tea.Cmd) { return false, nil }
func (s stubTab) HandleKey(dialogs.Env, tea.KeyPressMsg) (bool, tea.Cmd)          { return false, nil }
func (s stubTab) Lines(dialogs.Env, int, int) []string                            { return []string{"  body of " + s.name} }
func (s stubTab) Height(dialogs.Env, int) int                                     { return 1 }
func (s stubTab) Hint(multi, narrow bool) string                                  { return "hint of " + s.name }

func TestDialogTabsOrderSwitchAndClose(t *testing.T) {
	d := New([]Tab{
		{Name: "Usage", Order: 30, View: stubTab{"usage"}},
		{Name: "Config", Order: 20, View: stubTab{"config"}},
		{Name: "Status", Order: 10, View: stubTab{"status"}},
	}, "config")
	e := env()
	if d.Current() != "Config" || d.ID() != ID || !d.Modal() || d.Placement() != dialogs.Pane || d.Contexts()[0] != Context {
		t.Fatalf("current %q", d.Current())
	}
	view := func() string { return ansi.Strip(strings.Join(d.View(e, 60, d.Height(e, 60)), "\n")) }
	if v := view(); !strings.Contains(v, "Settings  Status   Config   Usage") || !strings.Contains(v, "body of config") || !strings.Contains(v, "hint of config") {
		t.Fatalf("view:\n%s", v)
	}
	d.HandleAction(e, keymap.TabsNext, "")
	d.HandleAction(e, ActNextTab, "") // wraps to Status
	if d.Current() != "Status" {
		t.Fatalf("current %q", d.Current())
	}
	d.HandleAction(e, ActPrevTab, "")
	d.HandleAction(e, keymap.TabsPrev, "")
	if d.Current() != "Config" || d.Tab("usage") == nil || d.Tab("none") != nil {
		t.Fatalf("current %q", d.Current())
	}
	if ok, _ := d.HandleKey(e, tea.KeyPressMsg{Code: 'x', Text: "x"}); !ok {
		t.Fatal("a modal dialog let a key through")
	}
	if d.Paste("x") {
		t.Fatal("paste into a tab that takes none")
	}
	_, cmd := d.HandleAction(e, keymap.SelectCancel, "")
	if c, ok := cmd().(dialogs.CloseMsg); !ok || c.ID != ID {
		t.Fatalf("close: %v", cmd())
	}
	// An unknown tab name opens the first tab; no tabs is not a crash.
	if New([]Tab{{Name: "A", View: stubTab{"a"}}, {Name: "B", View: stubTab{"b"}}}, "zzz").Current() != "A" {
		t.Fatal("fallback tab")
	}
	empty := New(nil, "")
	if empty.Current() != "" || len(empty.View(e, 40, 6)) == 0 {
		t.Fatal("empty dialog")
	}
	empty.HandleAction(e, keymap.TabsNext, "")
}

func TestDefaultKeysOfTheDialog(t *testing.T) {
	k := keymap.Default()
	for key, want := range map[string]keymap.Action{
		"space": ActToggle, "tab": ActNextTab, "shift+tab": ActPrevTab,
		"left": keymap.TabsPrev, "right": keymap.TabsNext, "down": keymap.SelectNext, "esc": keymap.SelectCancel,
	} {
		found := false
		for _, b := range k.Bindings(Context) {
			if b.Keys == key && b.Action == want {
				found = true
			}
		}
		if !found {
			t.Errorf("%s is not bound to %s in the config context", key, want)
		}
	}
	// Letters are free for the search box.
	for _, b := range k.Bindings(Context) {
		if b.Keys == "j" || b.Keys == "k" || b.Keys == "1" {
			t.Errorf("%s is bound in the config context", b.Keys)
		}
	}
}

// D345-24 (Claude Code 2.1.346, live: captures
// cc-2.1.346/config-narrow): from 54 columns the Config list has two
// columns, a long name wrapping inside its field (the continuation
// indented 2 more) and the value cut with …; narrower, each setting is
// its name and, on the next line, its value, nothing cut.
func TestSettingsNarrowWindows(t *testing.T) {
	list := []Setting{
		{Key: "a", Label: "Auto-compact", Kind: Bool, Value: On},
		{Key: "w", Label: "Auto-compact window", Kind: Menu, Value: "auto (400k tokens)"},
		{Key: "c", Label: "Continue automatically at usage limit", Kind: Bool, Value: On},
		{Key: "s", Label: "Switch models when a message is flagged", Kind: Menu, Value: "Switch automatically"},
		{Key: "t", Label: "Show tips", Kind: Bool, Value: On},
	}
	s, e := NewSettings(list), env()
	s.HandleAction(e, keymap.SelectNext, "")
	lines := func(w, h int) string {
		var out []string
		for _, l := range strings.Split(plain(s.Lines(e, w, h)), "\n") {
			out = append(out, strings.TrimRight(l, " "))
		}
		return strings.Join(out[2:], "\n")
	}
	if got, want := lines(58, 20), `  ❯ Auto-compact                      on
    Auto-compact window               auto (400k toke…
    Continue automatically at usage   on
      limit
    Switch models when a message is   Switch automati…
      flagged
    Show tips                         on`; got != want {
		t.Fatalf("58 columns:\n%s\nwant:\n%s", got, want)
	}
	// 80 columns: the name field could be 42 cells; the longest name
	// and two cells is 41.
	if got := lines(80, 20); !strings.Contains(got, "    Switch models when a message is flagged  Switch automatically ›") ||
		!strings.Contains(got, "  ❯ Auto-compact"+strings.Repeat(" ", 29)+"on") {
		t.Fatalf("80 columns:\n%s", got)
	}
	for i := 0; i < 2; i++ {
		s.HandleAction(e, keymap.SelectNext, "")
	}
	if got, want := lines(40, 30), `    Auto-compact
      on
    Auto-compact window
      auto (400k tokens) ›
  ❯ Continue automatically at usage
    limit
      on
    Switch models when a message is
    flagged
      Switch automatically ›
    Show tips
      on`; got != want {
		t.Fatalf("40 columns:\n%s\nwant:\n%s", got, want)
	}
	// The window is made of whole settings; the rows one too tall for
	// the rest would have taken stay blank above `↓ N more`.
	s2 := NewSettings(list)
	s2.HandleAction(e, keymap.SelectNext, "")
	got := strings.Split(plain(s2.Lines(e, 58, 2+5)), "\n")
	if len(got) != 7 || !strings.Contains(got[4], "Continue automatically at usage") || !strings.Contains(got[5], "limit") || !strings.Contains(got[6], "↓ 2 more") {
		t.Fatalf("window:\n%s", strings.Join(got, "\n"))
	}
	got = strings.Split(plain(s2.Lines(e, 58, 2+4)), "\n")
	if len(got) != 6 || strings.TrimSpace(got[4]) != "" || !strings.Contains(got[5], "↓ 3 more") {
		t.Fatalf("window with a blank row:\n%s", strings.Join(got, "\n"))
	}
}

// OWN-060 (Claude Code 2.1.346, live): the search matches the id, the
// name, the search text, an option value or the start of the group;
// names that start with the query come first, Consent rows excepted.
func TestSearchAsClaudeCode346(t *testing.T) {
	list := []Setting{
		{Key: "continue", Label: "Continue automatically at usage limit", Kind: Bool},
		{Key: "timeFormat", Label: "Time format", Kind: Menu, Options: []Option{{Value: "auto"}, {Value: "12-hour"}}},
		{Key: "autoScroll", Label: "Auto-scroll", Kind: Bool},
		{Key: "theme", Label: "Theme", Kind: Open, Options: []Option{{Value: "auto"}}},
		{Key: "x", Label: "Auto-something", Kind: Bool, Consent: true},
		{Key: "w", Label: "Window", Kind: Menu, SearchText: "autocompact context size"},
		{Key: "cross", Label: "Messages", Kind: Menu, Group: "messaging"},
	}
	var got []string
	for _, r := range Search(list, "AUTO") {
		got = append(got, r.Key)
	}
	if strings.Join(got, " ") != "autoScroll continue timeFormat x w" {
		t.Fatalf("auto: %v", got)
	}
	if r := Search(list, "messag"); len(r) != 1 || r[0].Key != "cross" {
		t.Fatalf("group: %v", r)
	}
	if r := Search(list, "aging"); len(r) != 0 {
		t.Fatalf("a group matches by its start only: %v", r)
	}
}

// OWN-060: Esc on the empty search line goes to the list; Tab is inert
// in the search line and the list.
func TestEscAndTabAsClaudeCode346(t *testing.T) {
	s, e := NewSettings(rows()), env()
	if ok, _ := s.HandleAction(e, ActNextTab, ""); !ok {
		t.Fatal("Tab in the search line switched tabs")
	}
	if ok, _ := s.HandleAction(e, keymap.SelectCancel, ""); !ok || !s.InList() {
		t.Fatal("Esc on the empty search line did not go to the list")
	}
	if ok, _ := s.HandleAction(e, ActNextTab, ""); !ok {
		t.Fatal("Tab in the list switched tabs")
	}
	if ok, _ := s.HandleAction(e, keymap.SelectCancel, ""); ok {
		t.Fatal("Esc in the list did not close")
	}
	s.type_("zz")
	out := strings.Split(plain(s.Lines(e, 60, 10)), "\n")
	if out[2] != `  No settings match "zz"` {
		t.Fatalf("miss: %q", out[2])
	}
}

// OWN-060: the Language submenu and the options' descriptions as
// Claude Code 2.1.346 draws them.
func TestSubmenusAsClaudeCode346(t *testing.T) {
	s, e := NewSettings(rows()), env()
	s.HandleAction(e, keymap.SelectNext, "")
	for i := 0; i < 3; i++ {
		s.HandleAction(e, keymap.SelectNext, "")
	}
	s.HandleAction(e, keymap.SelectAccept, "")
	got := plain(s.Lines(e, 80, 20))
	want := "Language\n\n  Response and voice language\n  > e.g., Japanese, 日本語, Español…\n  Leave empty for default (English)"
	if !strings.Contains(got, want) {
		t.Fatalf("language:\n%s", got)
	}
	s2 := NewSettings([]Setting{{Key: "o", Label: "Output style", Kind: Menu, Value: "default",
		Options: []Option{{Value: "default", Label: "Default", Desc: "Plain"}}}})
	s2.HandleAction(e, keymap.SelectNext, "")
	s2.HandleAction(e, keymap.SelectAccept, "")
	if line := strings.Join(s2.Lines(e, 80, 20), "\n"); !strings.Contains(line, e.Theme.Render(theme.Subtle, "Plain")) {
		t.Fatalf("description not dim:\n%q", line)
	}
}
