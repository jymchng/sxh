package app

import (
	"errors"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// TERM-14: the program runs between a push and a pop of the terminal's
// title stack, so the user's title comes back on exit (also on an
// error); with titles off nothing is written.
func TestTitleStackAroundRun(t *testing.T) {
	var out strings.Builder
	err := withSavedTitle(&out, true, func() error {
		out.WriteString("<run>")
		return errors.New("boom")
	})
	if err == nil || err.Error() != "boom" {
		t.Fatalf("error lost: %v", err)
	}
	if got, want := out.String(), term.PushTitle+"<run>"+term.PopTitle; got != want {
		t.Fatalf("got %q want %q", got, want)
	}
	if term.PushTitle != "\x1b[22;0t" || term.PopTitle != "\x1b[23;0t" {
		t.Fatal("XTWINOPS 22/23")
	}
	out.Reset()
	_ = withSavedTitle(&out, false, func() error { out.WriteString("<run>"); return nil })
	if out.String() != "<run>" {
		t.Fatalf("titles off: %q", out.String())
	}
}
