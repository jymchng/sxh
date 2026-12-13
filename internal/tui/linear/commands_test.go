package linear

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// TestLinearLineKeys: a typed line becomes the key presses it stands for
// at a dialog (OWN-048).
func TestLinearLineKeys(t *testing.T) {
	for _, c := range []struct {
		line string
		want []string
	}{
		{"", []string{"enter"}},
		{"3", []string{"3"}},
		{"12", []string{"1", "2", "enter"}},
		{"\x1b", []string{"esc"}},
		{"\x1b[B\x1b[B", []string{"down", "down"}},
		{"\x1bOA", []string{"up"}},
		{"\t", []string{"tab"}},
		{"dark mode", []string{"d", "a", "r", "k", "space", "m", "o", "d", "e", "enter"}},
	} {
		if got := LineKeys(c.line); !reflect.DeepEqual(got, c.want) {
			t.Errorf("LineKeys(%q) = %q, want %q", c.line, got, c.want)
		}
	}
}

// TestLinearDialogRows: a dialog prints whole when it opens, then only
// the rows that changed.
func TestLinearDialogRows(t *testing.T) {
	var b strings.Builder
	p := New(&b)
	first := []string{"Theme", "❯ Dark mode", "  Light mode"}
	p.DialogRows("dialog: /theme", first, nil)
	p.DialogRows("", []string{"Theme", "  Dark mode", "❯ Light mode"}, first)
	p.DialogRows("", []string{"Theme", "  Dark mode", "❯ Light mode"}, []string{"Theme", "  Dark mode", "❯ Light mode"})
	want := "dialog: /theme\n  Theme\n  ❯ Dark mode\n    Light mode\n" + dialogHelp + "\n" +
		"    Dark mode\n  ❯ Light mode\n" +
		"  (no change)\n"
	if b.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}

// TestLinearLocalCommandRecord: a command recorded in the conversation
// prints as the line typed and its output.
func TestLinearLocalCommandRecord(t *testing.T) {
	var b strings.Builder
	p := New(&b)
	s := state.New()
	out := "Conversation exported to notes.txt"
	errText := "Not cleared · boom"
	for i, c := range []localCommand{
		{Command: "export", Args: "notes", Stdout: &out},
		{Command: "clear", Stderr: &errText},
	} {
		raw, _ := json.Marshal(c)
		p.item(s, &state.Item{ID: "lc" + string(rune('0'+i)), Type: itemLocalCmd, Content: raw})
	}
	want := "you: /export notes\noutput: Conversation exported to notes.txt\nyou: /clear\nerror: Not cleared · boom\n"
	if b.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}

// TestLinearCommandList: the "/" list is plain text, one command a line.
func TestLinearCommandList(t *testing.T) {
	var b strings.Builder
	p := New(&b)
	p.Commands("2 built-in", [][]CommandRow{
		{{Name: "compact", Args: "<instructions>", Description: "Free up context\nmore"}, {Name: "hub", Description: "Open the agent hub", Note: "not available in linear mode"}},
		{{Name: "my-skill", Description: "Does things (user)"}},
	}, []string{"Built-in commands:", "Skills and custom commands:"})
	want := "commands: 2 built-in\nBuilt-in commands:\n  /compact <instructions> - Free up context\n  /hub - Open the agent hub (not available in linear mode)\n" +
		"Skills and custom commands:\n  /my-skill - Does things (user)\n"
	if b.String() != want {
		t.Fatalf("got:\n%s\nwant:\n%s", b.String(), want)
	}
}
