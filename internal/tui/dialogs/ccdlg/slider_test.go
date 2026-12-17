package ccdlg

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// D347-53 (Claude Code 2.1.351 live, /scroll-speed at 80 columns): the
// folded slider's arrows take a click on their cell and the cell either
// side; the full slider takes a click on its track or labels and moves
// to the nearest stop.
func TestSliderClick(t *testing.T) {
	env := dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default()}
	var stops []Stop
	for _, l := range []string{"0.25", "0.5", "0.75", "1", "2", "3", "4", "5", "6", "7", "8", "9", "10"} {
		stops = append(stops, Stop{Label: l})
	}
	s := Slider{Label: "Speed", Stops: stops, Index: 11, Reading: "9 lines per notch", Note: "auto is 1"}
	line := term.StripANSI(s.View(env, 80, 14)[0])
	if line != "  Speed: ‹ 9 lines per notch ›  (auto is 1)" {
		t.Fatalf("folded: %q", line)
	}
	// "‹" is column 9 (0-based), "›" column 29: 8-10 and 28-30 hit.
	for _, c := range []struct {
		x, want int
	}{{9, 10}, {8, 9}, {10, 8}, {11, 8}, {7, 8}, {2, 8}} {
		s.Reading = ""
		s.View(env, 80, 14)
		s.Click(c.x, 0)
		if s.Index != c.want {
			t.Fatalf("click at %d: stop %d, want %d", c.x, s.Index, c.want)
		}
	}
	s.Index, s.Reading = 5, "6 lines per notch"
	s.View(env, 80, 14)
	for _, c := range []struct {
		x, want int
	}{{27, 5}, {28, 6}, {30, 7}, {31, 7}} {
		s.Click(c.x, 0)
		if s.Index != c.want {
			t.Fatalf("click at %d: stop %d, want %d", c.x, s.Index, c.want)
		}
	}
	// Full form: the labels row and the track row.
	s.Index, s.Reading = 3, ""
	rows := s.View(env, 80, 40)
	if len(rows) != 3 {
		t.Fatalf("full form: %q", rows)
	}
	if !s.Click(s.marks[8], 2) || s.Index != 8 {
		t.Fatalf("labels click: %d", s.Index)
	}
	if !s.Click(s.marks[11]+1, 1) || s.Index != 11 {
		t.Fatalf("track click: %d", s.Index)
	}
	if s.Click(s.marks[2], 0) {
		t.Fatal("the head row is not a target")
	}
}
