package memory

import (
	"encoding/json"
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

func data(t *testing.T) Data {
	const doc = `{"files": [
	  {"path": "/h/.sxh/AGENTS.md", "scope": "user", "loaded": true},
	  {"path": "/h/.claude/CLAUDE.md", "scope": "user", "loaded": true},
	  {"path": "/w/AGENTS.md", "scope": "project", "loaded": true},
	  {"path": "/w/docs/a.md", "scope": "project", "loaded": true, "imported_by": "/w/AGENTS.md"},
	  {"path": "/w/docs/b.md", "scope": "project", "loaded": true, "imported_by": "/w/docs/a.md"},
	  {"path": "/w/.sxh/rules/go.md", "scope": "rule", "on_demand": true}]}`
	var in Instructions
	if err := json.Unmarshal([]byte(doc), &in); err != nil {
		t.Fatal(err)
	}
	return Data{Instructions: &in, Memory: &List{Roots: map[string]string{"project": "/m/p"}}, Workspace: "/w", Home: "/h", Git: true, AutoMemory: true}
}

// The rows of Claude Code's memory list (axr, lxr).
func TestFilesLabelsAndDescriptions(t *testing.T) {
	d := New(data(t))
	var got []string
	for _, r := range d.Files() {
		got = append(got, r.Label+"|"+r.Description)
	}
	want := []string{
		"User instructions|Saved in ~/.sxh/AGENTS.md",
		"~/.claude/CLAUDE.md|Saved in ~/.claude/CLAUDE.md",
		"Project instructions|Checked in at ./AGENTS.md",
		"L ./docs/a.md|@-imported",
		"· L ./docs/b.md|@-imported",
		"Open auto-memory folder|",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rows:\n%s", strings.Join(got, "\n"))
	}
}

// Focus starts on the file list; Up from the first file goes to the
// toggle, where Space toggles Auto-memory; Down returns to the files,
// which wrap; Enter on a file asks to open it; Esc closes (Claude Code
// 2.1.341, live).
func TestIntents(t *testing.T) {
	e := env()
	d := New(data(t))
	d.View(e, 100, 30)
	if _, cmd := d.HandleKey(e, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}); cmd != nil {
		t.Fatal("space on a file did something")
	}
	_, cmd := d.HandleAction(e, keymap.SelectAccept, "enter")
	if o, ok := cmd().(Open); !ok || o.Path != "/h/.sxh/AGENTS.md" || o.Shown != "~/.sxh/AGENTS.md" || o.Dir {
		t.Fatalf("enter: %#v", cmd())
	}
	d.HandleAction(e, keymap.SelectPrev, "up")
	if d.Current(e) != autoKey {
		t.Fatalf("up from the first file: %q", d.Current(e))
	}
	if _, cmd := d.HandleKey(e, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}); cmd == nil {
		t.Fatal("space: no intent")
	} else if a, ok := cmd().(SetAutoMemory); !ok || a.On {
		t.Fatalf("space: %#v", cmd())
	}
	d.HandleAction(e, keymap.SelectNext, "down")
	for i := 0; i < 5; i++ {
		d.HandleAction(e, keymap.SelectNext, "down")
	}
	_, cmd = d.HandleAction(e, keymap.SelectAccept, "enter")
	if o, ok := cmd().(Open); !ok || o.Path != "/m/p" || !o.Dir {
		t.Fatalf("folder: %#v", cmd())
	}
	d.HandleAction(e, keymap.SelectNext, "down")
	if d.Current(e) != "f:/h/.sxh/AGENTS.md" {
		t.Fatalf("the file list wraps: %q", d.Current(e))
	}
	_, cmd = d.HandleAction(e, keymap.SelectCancel, "esc")
	if c, ok := cmd().(dialogs.CloseMsg); !ok || c.ID != ID {
		t.Fatalf("esc: %#v", cmd())
	}
	// A disabled toggle does nothing.
	dd := data(t)
	dd.AutoMemoryOff = "disabled in sxh-daemon"
	d = New(dd)
	d.HandleAction(e, keymap.SelectPrev, "up")
	if _, cmd := d.HandleKey(e, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}); cmd != nil {
		t.Fatal("disabled toggle changed")
	}
	// The list starts on the file opened last.
	dd = data(t)
	dd.LastPath = "/w/AGENTS.md"
	if d = New(dd); d.Current(e) != "f:/w/AGENTS.md" {
		t.Fatalf("last path: %q", d.Current(e))
	}
}

// The layout of Claude Code 2.1.341's /memory (live capture
// 2026-12-11): bold title, the toggle row, the files with their
// descriptions in a column after the widest described label plus 3,
// imports as "L"/"· L", the dim Learn more line and the hints.
func TestLayoutAsClaudeCode(t *testing.T) {
	e := env()
	d := New(data(t))
	got := strings.Join(stripAll(d.View(e, 120, 30)), "\n")
	want := strings.Join([]string{
		"  Memory",
		"",
		"  ❯ Auto-memory  on",
		"",
		"  ❯ User instructions      Saved in ~/.sxh/AGENTS.md",
		"    ~/.claude/CLAUDE.md    Saved in ~/.claude/CLAUDE.md",
		"    Project instructions   Checked in at ./AGENTS.md",
		"    L ./docs/a.md          @-imported",
		"    · L ./docs/b.md        @-imported",
		"    Open auto-memory folder",
		"",
		"  Learn more: " + Docs,
		"",
		"  ↑/↓ to navigate · enter to select · esc to close",
	}, "\n")
	if !strings.HasSuffix(got, want) {
		t.Fatalf("layout:\n%s\nwant:\n%s", got, want)
	}
	if l := New(Data{Loading: true}).View(e, 80, 20); !strings.Contains(strings.Join(stripAll(l), "\n"), "✻ Loading memory files…") {
		t.Fatalf("loading: %q", stripAll(l))
	}
}

func stripAll(ls []string) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = strings.TrimRight(term.StripANSI(l), " ")
	}
	return out
}

func TestFramesFitEverySize(t *testing.T) {
	e := env()
	for _, w := range []int{40, 80, 120} {
		d := New(data(t))
		for _, l := range d.View(e, w, 20) {
			if term.Width(l) > w {
				t.Fatalf("width %d: line %q", w, term.StripANSI(l))
			}
		}
	}
}

// TestBackgroundSessionCannotTurnAutoMemoryOn (knowledge 02 "/memory
// dialog"; Claude Code 2.1.346 live, captures cc-2.1.346/memory-bg): in
// a background session with the setting off, a grey line under the row
// says so, the key row has no `space to toggle`, and Space and Enter do
// nothing. With the setting on, the session may turn it off.
func TestBackgroundSessionCannotTurnAutoMemoryOn(t *testing.T) {
	e := env()
	dt := data(t)
	dt.Background, dt.AutoMemory = true, false
	d := New(dt)
	d.HandleAction(e, keymap.SelectPrev, "up") // the Auto-memory row
	if d.Current(e) != autoKey {
		t.Fatalf("focus %q", d.Current(e))
	}
	out := strings.Join(d.View(e, 100, 30), "\n")
	plain := ansi.Strip(out)
	if !strings.Contains(plain, "Auto-memory  off\n    off · can't be turned on here; use a session started outside sxh\n") ||
		!strings.Contains(plain, "↑/↓ to navigate · esc to close") || strings.Contains(plain, "space to toggle") {
		t.Fatalf("locked row:\n%s", plain)
	}
	if _, cmd := d.HandleKey(e, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}); cmd != nil {
		t.Fatal("space turned Auto-memory on in a background session")
	}
	if _, cmd := d.HandleAction(e, keymap.SelectAccept, "enter"); cmd != nil {
		t.Fatal("enter turned Auto-memory on in a background session")
	}
	// On: it can be turned off, and nothing is said.
	dt.AutoMemory = true
	d = New(dt)
	d.HandleAction(e, keymap.SelectPrev, "up")
	plain = ansi.Strip(strings.Join(d.View(e, 100, 30), "\n"))
	if strings.Contains(plain, "can't be turned on") || !strings.Contains(plain, "space to toggle") {
		t.Fatalf("on:\n%s", plain)
	}
	if _, cmd := d.HandleKey(e, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}); cmd == nil {
		t.Fatal("space: no intent")
	} else if a, ok := cmd().(SetAutoMemory); !ok || a.On {
		t.Fatalf("space: %#v", cmd())
	}
}

// D347-42 (Claude Code 2.1.351 live, 30 and 40 columns): on a narrow
// screen the file names keep their words, with the "Saved in" facts
// under them, and the Learn more link wraps instead of being cut.
func TestNarrowKeepsNamesAndLink(t *testing.T) {
	e := env()
	d := New(data(t))
	lines := stripAll(d.View(e, 40, 40))
	got := strings.Join(lines, "\n")
	for _, want := range []string{"  ❯ User instructions\n    Saved in ~/.sxh/AGENTS.md", "    Project instructions\n    Checked in at ./AGENTS.md"} {
		if !strings.Contains(got, want) {
			t.Fatalf("no %q:\n%s", want, got)
		}
	}
	var link string
	for i, l := range lines {
		if strings.HasPrefix(l, "  Learn more:") {
			for _, n := range lines[i:] {
				if n == "" {
					break
				}
				if term.Width(n) > 38 {
					t.Fatalf("link row %q is wider than 36 cells", n)
				}
				link += strings.TrimPrefix(n, "  ")
			}
			break
		}
	}
	if link != "Learn more:"+Docs || strings.Contains(got, "…") {
		t.Fatalf("link %q:\n%s", link, got)
	}
}
