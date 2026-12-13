package app

import (
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// 01:104: Claude Code's pill texts for the editor selection.
func TestIDEPill(t *testing.T) {
	for _, c := range []struct {
		sel  *daemonlink.IDESelection
		want string
	}{
		{nil, ""},
		{&daemonlink.IDESelection{FilePath: "/w/a.txt", Text: "x\ny\n", LineStart: 2, LineCount: 2}, "[⧉ 2 lines selected] "},
		{&daemonlink.IDESelection{FilePath: "/w/a.txt", Text: "x", LineStart: 2, LineCount: 1}, "[⧉ 1 line selected] "},
		{&daemonlink.IDESelection{FilePath: "/w/a.txt"}, "[⧉ In a.txt] "},
		{&daemonlink.IDESelection{FilePath: "/w/x]y.txt"}, "[⧉ In x)y.txt] "},
		{&daemonlink.IDESelection{FilePath: "/w/a-very-long-file-name-for-the-pill.txt"}, "[⧉ In a-very-lo…e-for-the-pill.txt] "},
	} {
		if got := idePill(c.sel); got != c.want {
			t.Errorf("idePill(%+v) = %q, want %q", c.sel, got, c.want)
		}
	}
}
