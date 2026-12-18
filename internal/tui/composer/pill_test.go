package composer

import (
	"strings"
	"testing"
)

// 01:104: the connected editor's selection is a pill before the draft
// (Claude Code 2.1.346: "❯ [⧉ 2 lines selected] typed"), also in the
// empty box; the caret column counts it; Backspace at the draft's start
// removes it and reports PillDeleted, and the draft is untouched.
func TestLeadingPill(t *testing.T) {
	m := newTest(t)
	m.SetLeadingPill("[⧉ 2 lines selected] ")
	lines, x, _ := m.View(60, 3)
	if got := stripAll(lines); len(got) != 1 || !strings.HasPrefix(got[0], "❯\u00a0[⧉ 2 lines selected] ") {
		t.Fatalf("empty box %q", got)
	}
	if x != len([]rune("❯\u00a0[⧉ 2 lines selected] ")) {
		t.Fatalf("caret column %d", x)
	}
	typeText(m, "explain")
	lines, x, _ = m.View(60, 3)
	if got := stripAll(lines); strings.TrimRight(got[0], " ") != "❯\u00a0[⧉ 2 lines selected] explain" {
		t.Fatalf("draft %q", got)
	}
	if x != len([]rune("❯\u00a0[⧉ 2 lines selected] explain")) {
		t.Fatalf("caret column %d", x)
	}
	press(m, "home")
	if r := press(m, "backspace"); !r.PillDeleted || m.LeadingPill() != "" || m.Value() != "explain" {
		t.Fatalf("backspace on the pill: %+v, pill %q, draft %q", r, m.LeadingPill(), m.Value())
	}
	if r := press(m, "backspace"); r.PillDeleted {
		t.Fatal("a second backspace deleted a pill")
	}
}
