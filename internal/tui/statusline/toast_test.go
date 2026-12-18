package statusline

import (
	"strings"
	"testing"
	"time"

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
	if got := plain(Footer(b, "sxh-daemon does not allow bypass permissions for this client", 80)); !strings.Contains(got, "⏵⏵ bypass permissions on") || !strings.Contains(got, "sxh-daemon does not allow") {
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

// toast-dropped-narrow: a toast the one-row footer would cut wraps onto a
// second row instead, so it is readable whole at 40 and 60 columns; it
// sits beside the state segment when there is room, never takes more than
// two rows, and every row fits the width.
func TestFooterRowsWrapLongToast(t *testing.T) {
	const long = "permission modes needs daemon support (permission_modes)"
	flat := func(rows []string) string {
		var ps []string
		for _, r := range rows {
			ps = append(ps, strings.TrimSpace(plain(r)))
		}
		return strings.Join(ps, " ")
	}
	check := func(name string, rows []string, w int) {
		t.Helper()
		if len(rows) == 0 || len(rows) > maxToastRows {
			t.Fatalf("%s: %d rows", name, len(rows))
		}
		for i, r := range rows {
			if ansi.StringWidth(r) > w {
				t.Fatalf("%s: row %d is %d cells (> %d): %q", name, i, ansi.StringWidth(r), w, plain(r))
			}
		}
	}
	def := ctx(sessionWith(nil))
	for _, w := range []int{40, 60} {
		rows := FooterRows(def, long, w)
		check("default", rows, w)
		if got := flat(rows); got != long {
			t.Fatalf("%d cols: toast not whole: %q", w, got)
		}
	}
	// Fits on one row: exactly Footer.
	if rows := FooterRows(def, long, 80); len(rows) != 1 || rows[0] != Footer(def, long, 80) {
		t.Fatalf("80 cols: %q", rows)
	}
	if rows := FooterRows(def, "", 40); len(rows) != 1 || rows[0] != Footer(def, "", 40) {
		t.Fatalf("no toast: %q", rows)
	}
	// Beside the permission mode when there is room; the second row is
	// indented under the toast.
	c := ctx(sessionWith(map[string]string{"permission_mode": "acceptEdits"}))
	rows := FooterRows(c, long, 60)
	check("mode", rows, 60)
	if len(rows) != 2 || !strings.HasPrefix(plain(rows[0]), "  ⏵⏵ accept edits on  permission") {
		t.Fatalf("60 cols with mode: %q", rows)
	}
	if got := flat(rows); !strings.Contains(got, "accept edits on") || !strings.HasSuffix(got, long) {
		t.Fatalf("60 cols with mode: %q", got)
	}
	// Too long for two rows: cut with "…".
	huge := strings.Repeat("word ", 40)
	rows = FooterRows(def, huge, 40)
	check("huge", rows, 40)
	if len(rows) != maxToastRows || !strings.HasSuffix(plain(rows[1]), "…") {
		t.Fatalf("huge toast: %q", rows)
	}
	// Hostile toast text stays inert.
	rows = FooterRows(def, "\x1b]52;c;ZXZpbA==\x07"+long+"\x1b[2J", 40)
	check("hostile", rows, 40)
	for _, r := range rows {
		if strings.Contains(r, "\x1b]") || strings.Contains(r, "\x1b[2J") {
			t.Fatalf("escape leaked: %q", r)
		}
	}
}

// Claude Code's low-priority notices ("1 teammate started") wait for the
// notice on the row and then show for their own time; a key-replaced
// notice keeps its place in the queue.
func TestToastsShowQueuedWaitsForTheRow(t *testing.T) {
	t0 := time.Unix(1000, 0)
	var ts Toasts
	ts.ShowQueued("alone", t0, 5*time.Second)
	if got := ts.Current(t0); got != "alone" {
		t.Fatalf("empty row: %q", got)
	}
	ts.Show("◐ medium · /effort", t0, 10*time.Second)
	ts.ShowQueued("1 teammate started", t0.Add(2*time.Second), 5*time.Second)
	if got := ts.Current(t0.Add(3 * time.Second)); got != "◐ medium · /effort" {
		t.Fatalf("while the effort notice shows: %q", got)
	}
	if !ts.ReplaceQueued("1 teammate started", "2 teammates started", t0.Add(4*time.Second)) {
		t.Fatal("waiting notice not replaced")
	}
	if d := ts.DeadlineAt(t0.Add(10 * time.Second)); !d.Equal(t0.Add(15 * time.Second)) {
		t.Fatalf("deadline %v", d.Sub(t0))
	}
	if got := ts.Current(t0.Add(12 * time.Second)); got != "2 teammates started" {
		t.Fatalf("after the effort notice: %q", got)
	}
	if got := ts.Current(t0.Add(15 * time.Second)); got != "" {
		t.Fatalf("after its 5 s: %q", got)
	}
	ts.Show("x", t0, 10*time.Second)
	ts.ShowQueued("y", t0, time.Second)
	ts.Clear()
	if got := ts.Current(t0.Add(20 * time.Second)); got != "" {
		t.Fatalf("cleared: %q", got)
	}
}
