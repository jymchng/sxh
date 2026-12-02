package statusline

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// toast-dropped-narrow: a toast outranks the hints; at 40 columns the
// double-press warning must show even with a long left side.
func TestToastOutranksHintsWhenNarrow(t *testing.T) {
	c := ctx(sessionWith(map[string]string{"permission_mode": "acceptEdits"}))
	c.Busy = true
	for _, w := range []int{40, 32, 20} {
		got := plain(Footer(c, "Press Ctrl-C again to exit", w))
		if ansi.StringWidth(got) > w {
			t.Fatalf("%d cols: footer too wide: %q", w, got)
		}
		if w >= 32 && !strings.Contains(got, "Press Ctrl-C again to exit") {
			t.Fatalf("%d cols: toast dropped: %q", w, got)
		}
		if !strings.Contains(got, "Press Ctrl-C") {
			t.Fatalf("%d cols: toast dropped: %q", w, got)
		}
	}
	// Wide enough: the hint stays next to the toast.
	if got := plain(Footer(c, "Press Ctrl-C again to exit", 120)); !strings.Contains(got, "esc to interrupt") || !strings.Contains(got, "Press Ctrl-C again to exit") {
		t.Fatalf("wide footer %q", got)
	}
}

// Observers cannot interrupt: no interrupt hint for them.
func TestInterruptHintNotForObservers(t *testing.T) {
	c := ctx(sessionWith(nil))
	c.Busy, c.Role = true, "observer"
	if got := plain(Footer(c, "", 80)); strings.Contains(got, "interrupt") {
		t.Fatalf("observer footer %q", got)
	}
}
