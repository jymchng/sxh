package mods

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// D346-32 (Claude Code 2.1.346, live; the same in 2.1.341): a toast's
// box is at most 44 columns wide and holds at most three lines of text,
// the last cut with "…", so it covers at most six rows. The rows are
// those of docs/cc-parity/captures/cc-2.1.346/mod-floating-boxes
// (toast-queued-2.1.346.txt).
func TestToastBoxClampedAsClaudeCode(t *testing.T) {
	words := make([]string, 60)
	for i := range words {
		words[i] = "word" + string(rune('0'+i/10)) + string(rune('0'+i%10))
		if i < 10 {
			words[i] = "word" + string(rune('0'+i))
		}
	}
	box := ToastBox(theme.Default(), "tp", "T "+strings.Join(words, " "), 100)
	var got []string
	for _, l := range box {
		got = append(got, term.StripANSI(l))
	}
	want := []string{
		"╭──────────────────────────────────────────╮",
		"│ tp                                       │",
		"│ T word0 word1 word2 word3 word4 word5    │",
		"│ word6 word7 word8 word9 word10 word11    │",
		"│ word12 word13 word14 word15 word16  wor… │",
		"╰──────────────────────────────────────────╯",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("toast box:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// A short toast is as wide as its text (capture 04-probe-toast).
	short := ToastBox(theme.Default(), "probe", "probe: a toast", 100)
	if len(short) != 4 || term.StripANSI(short[2]) != "│ probe: a toast │" {
		t.Fatalf("short toast = %q", short)
	}
}
