package statusline

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// toast-dropped-narrow: a toast outranks the hints; at 40 columns the
// double-press warning must show even with a long left side. A state
// segment (the permission mode) outranks the toast while the toast keeps
// at least minToast cells.
func TestToastOutranksHintsWhenNarrow(t *testing.T) {
	def := ctx(sessionWith(nil))
	def.Busy = true
	for _, w := range []int{40, 32} {
		got := plain(Footer(def, "Press Ctrl-C again to exit", w))
		if ansi.StringWidth(got) > w || !strings.Contains(got, "Press Ctrl-C again to exit") {
			t.Fatalf("%d cols, default mode: %q", w, got)
		}
	}
	c := ctx(sessionWith(map[string]string{"permission_mode": "acceptEdits"}))
	c.Busy = true
	for _, w := range []int{40, 32, 20} {
		got := plain(Footer(c, "Press Ctrl-C again to exit", w))
		if ansi.StringWidth(got) > w {
			t.Fatalf("%d cols: footer too wide: %q", w, got)
		}
		if !strings.Contains(got, "Press Ctrl-C") || strings.Contains(got, "esc to interrupt") {
			t.Fatalf("%d cols: toast dropped or hint kept: %q", w, got)
		}
		if w == 40 && !strings.Contains(got, "accept edits on") {
			t.Fatalf("40 cols: the mode stays beside a cut toast: %q", got)
		}
	}
	// Wide enough: the hint stays next to the toast.
	if got := plain(Footer(c, "Press Ctrl-C again to exit", 120)); !strings.Contains(got, "esc to interrupt") || !strings.Contains(got, "Press Ctrl-C again to exit") {
		t.Fatalf("wide footer %q", got)
	}
	// The bypass indicator is never hidden by a long toast at 80.
	b := ctx(sessionWith(map[string]string{"permission_mode": "bypassPermissions"}))
	if got := plain(Footer(b, "sxhd does not allow bypass permissions for this client", 80)); !strings.Contains(got, "bypass permissions on") || !strings.Contains(got, "sxhd does not allow") {
		t.Fatalf("bypass footer %q", got)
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
