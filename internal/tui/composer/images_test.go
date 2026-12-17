package composer

import (
	"strings"
	"testing"
)

// COMP-10: a pasted image is an `[Image #N]` chip: one unit for the
// caret and Backspace, numbered through the session, and the chips in
// the draft at submit time are the prompt's images.
func TestImageChips(t *testing.T) {
	m := newTest(t)
	typeText(m, "look ")
	if n := m.AddImage("image/png", []byte("PNG1")); n != 1 {
		t.Fatalf("first image number %d", n)
	}
	m.AddImage("image/jpeg", []byte("JPG2"))
	if m.Value() != "look [Image #1] [Image #2] " {
		t.Fatalf("draft %q", m.Value())
	}
	if got := m.DraftImages(); len(got) != 2 || got[0].N != 1 || got[1].MediaType != "image/jpeg" {
		t.Fatalf("draft images %+v", got)
	}
	// Backspace removes the space, then the whole chip.
	press(m, "backspace")
	press(m, "backspace")
	if m.Value() != "look [Image #1] " {
		t.Fatalf("after backspace %q", m.Value())
	}
	// The caret steps over a chip as one unit.
	press(m, "left")
	press(m, "left")
	if m.Cursor() != len([]rune("look ")) {
		t.Fatalf("caret %d", m.Cursor())
	}
	press(m, "end")
	typeText(m, "what is this?")
	r := m.Do(ActionSubmit)
	if r.Submit == nil || r.Submit.Text != "look [Image #1] what is this?" || len(r.Submit.Images) != 1 ||
		string(r.Submit.Images[0].Data) != "PNG1" {
		t.Fatalf("submission %+v", r.Submit)
	}
	// Numbers go on through the session; text that looks like a chip of
	// an unknown image is plain text.
	typeText(m, "[Image #9] ")
	if n := m.AddImage("image/png", []byte("PNG3")); n != 3 {
		t.Fatalf("third image number %d", n)
	}
	m.EnsureImageBase(7)
	if n := m.AddImage("image/png", []byte("PNG8")); n != 8 {
		t.Fatalf("number after the transcript's highest: %d", n)
	}
	r = m.Do(ActionSubmit)
	if r.Submit == nil || len(r.Submit.Images) != 2 || !strings.Contains(r.Submit.Text, "[Image #9] [Image #3] [Image #8]") {
		t.Fatalf("submission %+v", r.Submit)
	}
}

// COMP-10 (review D): past 10,000 characters the draft keeps its first
// and last 500 and shows `[...Truncated text #N +L lines...]` for the
// middle (Claude Code's g1o); the prompt is sent whole.
func TestTruncatedTextChip(t *testing.T) {
	m := newTest(t)
	head, tail := strings.Repeat("a", 500), strings.Repeat("z", 500)
	middle := strings.Repeat("line\n", 2000) // 10,000 characters, 2000 newlines
	m.SetValue(head + middle + tail)
	want := head + "[...Truncated text #1 +2000 lines...]" + tail
	if m.Value() != want {
		t.Fatalf("draft is %d runes: %.60q…", len([]rune(m.Value())), m.Value())
	}
	r := m.Do(ActionSubmit)
	if r.Submit == nil || r.Submit.Text != head+middle+tail {
		t.Fatalf("the prompt was not sent whole (%d characters)", len(r.Submit.Text))
	}
	// At the limit nothing is cut.
	m.SetValue(strings.Repeat("b", TruncateAt))
	if strings.Contains(m.Value(), "Truncated") {
		t.Fatal("a draft at the limit was cut")
	}
}

// Claude Code 2.1.348 (#91929): a new line right after a pasted image
// does not leave the chip's space at the end of the line.
func TestNewlineAfterImageNoStraySpace(t *testing.T) {
	m := newTest(t)
	m.AddImage("image/png", []byte("PNG1"))
	m.Do(ActionNewline)
	typeText(m, "and this")
	if m.Value() != "[Image #1]\nand this" {
		t.Fatalf("draft %q", m.Value())
	}
	for i := 0; i < 5 && strings.Contains(m.Value(), "\n"); i++ {
		m.Do(ActionUndo)
	}
	if v := m.Value(); v != "[Image #1] " {
		t.Fatalf("after undo %q", v)
	}
	// "\" then Enter does the same.
	m2 := newTest(t)
	m2.AddImage("image/png", []byte("PNG1"))
	typeText(m2, "\\")
	m2.Do(ActionSubmit)
	if m2.Value() != "[Image #1]\n" {
		t.Fatalf("backslash newline %q", m2.Value())
	}
	// Text typed after the chip keeps its space.
	m3 := newTest(t)
	m3.AddImage("image/png", []byte("PNG1"))
	typeText(m3, "x")
	m3.Do(ActionNewline)
	if m3.Value() != "[Image #1] x\n" {
		t.Fatalf("typed %q", m3.Value())
	}
}
