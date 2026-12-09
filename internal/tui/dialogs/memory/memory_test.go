package memory

import (
	"encoding/json"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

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
		"  L ./docs/b.md|@-imported",
		"Open auto-memory folder|",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("rows:\n%s", strings.Join(got, "\n"))
	}
}

// Space toggles Auto-memory; Enter on a file asks to open it; Esc closes.
func TestIntents(t *testing.T) {
	e := env()
	d := New(data(t))
	d.View(e, 100, 30)
	if _, cmd := d.HandleKey(e, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}); cmd == nil {
		t.Fatal("space: no intent")
	} else if a, ok := cmd().(SetAutoMemory); !ok || a.On {
		t.Fatalf("space: %#v", cmd())
	}
	d.HandleAction(e, keymap.SelectNext, "down")
	_, cmd := d.HandleAction(e, keymap.SelectAccept, "enter")
	if o, ok := cmd().(Open); !ok || o.Path != "/h/.sxh/AGENTS.md" || o.Shown != "~/.sxh/AGENTS.md" || o.Dir {
		t.Fatalf("enter: %#v", cmd())
	}
	for i := 0; i < 5; i++ {
		d.HandleAction(e, keymap.SelectNext, "down")
	}
	_, cmd = d.HandleAction(e, keymap.SelectAccept, "enter")
	if o, ok := cmd().(Open); !ok || o.Path != "/m/p" || !o.Dir {
		t.Fatalf("folder: %#v", cmd())
	}
	_, cmd = d.HandleAction(e, keymap.SelectCancel, "esc")
	if c, ok := cmd().(dialogs.CloseMsg); !ok || c.ID != ID {
		t.Fatalf("esc: %#v", cmd())
	}
	// A disabled toggle does nothing.
	dd := data(t)
	dd.AutoMemoryOff = "disabled in sxh-daemon"
	d = New(dd)
	d.View(e, 100, 30)
	if _, cmd := d.HandleKey(e, tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}); cmd != nil {
		t.Fatal("disabled toggle changed")
	}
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
