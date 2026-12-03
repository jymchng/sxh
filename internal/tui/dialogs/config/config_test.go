package config

import (
	"encoding/json"
	"os"
	"path/filepath"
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

func TestStoreKeepsUnknownKeysAndOrder(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", FileName)
	// A missing file (and directory) is created.
	if err := Set(path, "theme", "light"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(`{
  "socket": "/run/sxh.sock",
  "future": {"nested": [1, 2, {"x": null}]},
  "theme": "dark",
  "mouse": false
}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := Set(path, "theme", "light"); err != nil {
		t.Fatal(err)
	}
	if err := Set(path, "verbose", true); err != nil {
		t.Fatal(err)
	}
	if err := Set(path, "mouse", nil); err != nil { // removes
		t.Fatal(err)
	}
	if err := Set(path, "absent", nil); err != nil { // no-op
		t.Fatal(err)
	}
	f := Load(path)
	if f.Err != nil || !f.Exists {
		t.Fatalf("load: %+v", f)
	}
	if got := strings.Join(f.Keys(), ","); got != "socket,future,theme,verbose" {
		t.Fatalf("keys %s", got)
	}
	if f.String("theme") != "light" || !f.Bool("verbose", false) || f.Bool("mouse", true) != true || f.String("verbose") != "" {
		t.Fatalf("values: %s", f.encode())
	}
	var future map[string]any
	if err := json.Unmarshal(f.Raw("future"), &future); err != nil || len(future["nested"].([]any)) != 3 {
		t.Fatalf("unknown key damaged: %s", f.Raw("future"))
	}
	// The file mode is kept and no temporary file is left.
	st, _ := os.Stat(path)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", st.Mode().Perm())
	}
	ents, _ := os.ReadDir(filepath.Dir(path))
	if len(ents) != 1 {
		t.Fatalf("%d files in the directory", len(ents))
	}
	raw, _ := os.ReadFile(path)
	if !strings.HasSuffix(string(raw), "}\n") || !strings.Contains(string(raw), "\n  \"theme\": \"light\"") {
		t.Fatalf("format:\n%s", raw)
	}
}

func TestStoreRefusesBrokenFiles(t *testing.T) {
	dir := t.TempDir()
	for name, body := range map[string]string{
		"truncated": `{"theme": "dark",`,
		"array":     `["theme"]`,
		"trailing":  `{"theme": "dark"} x`,
	} {
		path := filepath.Join(dir, name+".json")
		os.WriteFile(path, []byte(body), 0o644)
		f := Load(path)
		if f.Err == nil {
			t.Errorf("%s: no error", name)
		}
		if err := Set(path, "theme", "light"); err == nil || !strings.Contains(err.Error(), "not writing tui.json") {
			t.Errorf("%s: Set error %v", name, err)
		}
		if raw, _ := os.ReadFile(path); string(raw) != body {
			t.Errorf("%s: file changed to %s", name, raw)
		}
	}
	// Missing and empty files are fine.
	if f := Load(filepath.Join(dir, "none.json")); f.Err != nil || f.Exists || len(f.Keys()) != 0 {
		t.Fatalf("missing: %+v", f)
	}
	os.WriteFile(filepath.Join(dir, "empty.json"), []byte(" \n"), 0o644)
	if f := Load(filepath.Join(dir, "empty.json")); f.Err != nil || !f.Exists {
		t.Fatalf("empty: %+v", f)
	}
	// The zero File reads as empty.
	var z File
	if z.String("theme") != "" || !z.Bool("mouse", true) || z.Raw("x") != nil {
		t.Fatal("zero File")
	}
}

func TestValidateReportsKeysWithLocation(t *testing.T) {
	path := filepath.Join(t.TempDir(), FileName)
	os.WriteFile(path, []byte(`{"theme": 3, "motion": "fast", "mouse": "yes", "colour": 1, "statusLine": "x", "clock": "24h", "title": null}`), 0o644)
	var got []string
	for _, p := range Validate(Load(path)) {
		got = append(got, p.String())
	}
	want := []string{
		`tui.json: key "theme": must be a string`,
		`tui.json: key "motion": "fast" is not one of full, reduced, off`,
		`tui.json: key "mouse": must be true or false`,
		`tui.json: key "colour": unknown key (ignored)`,
		`tui.json: key "statusLine": must be an object`,
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if len(KnownKeys()) < 10 {
		t.Fatal("KnownKeys")
	}
}

func rows(n int) []Setting {
	var out []Setting
	for i := 0; i < n; i++ {
		out = append(out, Setting{Key: "k" + string(rune('a'+i)), Label: "Setting " + string(rune('A'+i)), Kind: Bool, Value: Off})
	}
	return out
}

func changed(t *testing.T, cmd tea.Cmd) Changed {
	t.Helper()
	if cmd == nil {
		t.Fatal("no intent")
	}
	c, ok := cmd().(Changed)
	if !ok {
		t.Fatalf("intent %T", cmd())
	}
	return c
}

func TestSettingsChangeIntents(t *testing.T) {
	s := NewSettings([]Setting{
		{Key: "b", Label: "Bool", Kind: Bool, Value: On},
		{Key: "e", Label: "Enum", Kind: Enum, Values: []string{"x", "y", "z"}, Value: "z"},
		{Key: "l", Label: "Locked", Kind: Bool, Value: Off, Locked: "set by the environment"},
		{Key: "u", Label: "Unknown value", Kind: Enum, Values: []string{"x", "y"}, Value: "custom"},
		{Key: "o", Label: "One value", Kind: Enum, Values: []string{"only"}, Value: "only"},
	}, "~/.config/sxh/tui.json")
	e := env()
	// Nothing changes while the search box has focus.
	if s.change(1) != nil {
		t.Fatal("change without a highlighted row")
	}
	s.HandleAction(e, keymap.SelectNext, "")
	_, cmd := s.HandleAction(e, ActToggle, "")
	if c := changed(t, cmd); c != (Changed{"b", Off}) {
		t.Fatalf("%+v", c)
	}
	// On a boolean row ←/→ are left to the dialog (tab switching).
	if ok, _ := s.HandleAction(e, keymap.TabsNext, ""); ok {
		t.Fatal("→ on a boolean row was consumed")
	}
	s.HandleAction(e, keymap.SelectNext, "")
	_, cmd = s.HandleAction(e, keymap.TabsNext, "")
	if c := changed(t, cmd); c != (Changed{"e", "x"}) { // wraps
		t.Fatalf("%+v", c)
	}
	_, cmd = s.HandleAction(e, keymap.TabsPrev, "")
	if c := changed(t, cmd); c != (Changed{"e", "y"}) {
		t.Fatalf("%+v", c)
	}
	s.HandleAction(e, keymap.SelectNext, "")
	if _, cmd = s.HandleAction(e, ActToggle, ""); cmd != nil {
		t.Fatal("a locked row changed")
	}
	if !strings.Contains(ansi.Strip(strings.Join(s.Lines(e, 80, 20), "\n")), "set by the environment") {
		t.Fatal("the lock reason is not shown")
	}
	s.HandleAction(e, keymap.SelectNext, "")
	_, cmd = s.HandleAction(e, keymap.SelectAccept, "")
	if c := changed(t, cmd); c != (Changed{"u", "y"}) { // an unknown value steps from the first
		t.Fatalf("%+v", c)
	}
	s.HandleAction(e, keymap.SelectNext, "")
	if _, cmd = s.HandleAction(e, keymap.SelectAccept, ""); cmd != nil {
		t.Fatal("a single-value enum changed")
	}
	// Down stops at the last row.
	s.HandleAction(e, keymap.SelectNext, "")
	if r, _ := s.focused(); r.Key != "o" {
		t.Fatalf("focus %q", r.Key)
	}
}

func TestSettingsSetRowsKeepsTheHighlight(t *testing.T) {
	s := NewSettings(rows(5), "tui.json")
	e := env()
	for i := 0; i < 3; i++ {
		s.HandleAction(e, keymap.SelectNext, "")
	}
	rs := rows(5)
	rs[2].Value = On
	rs = append([]Setting{{Key: "new", Label: "New first", Kind: Bool, Value: Off}}, rs...)
	s.SetRows(rs)
	if r, ok := s.focused(); !ok || r.Key != "kc" || r.Value != On {
		t.Fatalf("focus %+v", r)
	}
	if len(s.Rows()) != 6 {
		t.Fatal("Rows")
	}
	// A filter that matches nothing returns focus to the search box.
	s.Paste("zzz\nzzz")
	if s.InList() || s.Query() != "zzz zzz" {
		t.Fatalf("inList=%v query=%q", s.InList(), s.Query())
	}
	out := ansi.Strip(strings.Join(s.Lines(e, 60, 12), "\n"))
	if !strings.Contains(out, "No settings match “zzz zzz”") {
		t.Fatalf("empty state:\n%s", out)
	}
	if ok, _ := s.HandleAction(e, keymap.SelectNext, ""); !ok || s.InList() {
		t.Fatal("Down entered an empty list")
	}
	s.SetRows(nil)
	if !strings.Contains(ansi.Strip(strings.Join(s.Lines(e, 60, 12), "\n")), "No settings") {
		t.Fatal("no rows")
	}
}

func TestSettingsListScrollsWithinTheRows(t *testing.T) {
	s := NewSettings(rows(20), "~/.config/sxh/tui.json")
	e := env()
	for _, size := range [][2]int{{80, 14}, {40, 7}, {40, 5}, {30, 4}, {30, 3}, {30, 1}, {30, 0}} {
		w, h := size[0], size[1]
		s2 := NewSettings(rows(20), s.Source)
		for i := 0; i < 20; i++ {
			s2.HandleAction(e, keymap.SelectNext, "")
			lines := s2.Lines(e, w, h)
			if len(lines) > h {
				t.Fatalf("%dx%d: %d lines", w, h, len(lines))
			}
			for _, l := range lines {
				if ansi.StringWidth(l) > w {
					t.Fatalf("%dx%d: line %q too wide", w, h, ansi.Strip(l))
				}
			}
			if h >= 5 {
				r, _ := s2.focused()
				if !strings.Contains(ansi.Strip(strings.Join(lines, "\n")), "❯ "+r.Label) {
					t.Fatalf("%dx%d row %d: highlight not visible:\n%s", w, h, i, ansi.Strip(strings.Join(lines, "\n")))
				}
			}
		}
	}
	// Roomy lists show both "more" rows in the middle.
	for i := 0; i < 10; i++ {
		s.HandleAction(e, keymap.SelectNext, "")
	}
	out := ansi.Strip(strings.Join(s.Lines(e, 80, 14), "\n"))
	if !strings.Contains(out, "↑ ") || !strings.Contains(out, "↓ ") {
		t.Fatalf("more rows:\n%s", out)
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
	if v := view(); !strings.Contains(v, "Settings   Status   Config   Usage") || !strings.Contains(v, "body of config") || !strings.Contains(v, "hint of config") {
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
