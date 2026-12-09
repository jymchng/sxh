package dialogs

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// The hint drops "↑/↓ to navigate" when the line does not fit in the
// width less four cells, then wraps (Claude Code 2.1.339 at 50-53
// columns).
func TestSetupHintRows(t *testing.T) {
	parts := []string{"↑/↓ to navigate", "Space to toggle", "Esc to cancel"}
	if got := setupHintRows(term.Unicode, parts, 53); len(got) != 1 || got[0] != "  ↑/↓ to navigate · Space to toggle · Esc to cancel" {
		t.Fatalf("53: %q", got)
	}
	if got := setupHintRows(term.Unicode, parts, 52); len(got) != 1 || got[0] != "  Space to toggle · Esc to cancel" {
		t.Fatalf("52: %q", got)
	}
	if got := setupHintRows(term.Unicode, parts, 22); len(got) != 2 || got[0] != "  Space to toggle ·" || got[1] != "  Esc to cancel" {
		t.Fatalf("22: %q", got)
	}
}

// The review lists each section's entries as "    · entry" wrapping back
// to the margin; "$defaults" is not shown; an empty section says "none
// suggested".
func TestSetupReviewRows(t *testing.T) {
	e := env(nil)
	d := NewSetupReview(SetupProposal{
		Environment: []string{"Trusted internal domains: *.example.internal"},
		Allow:       []string{"$defaults", "Deploying to the staging cluster via `make deploy-staging` is routine"},
	})
	var rows []string
	for _, l := range d.View(e, 50, 60) {
		rows = append(rows, strings.TrimRight(ansi.Strip(l), " "))
	}
	got := strings.Join(rows, "\n")
	for _, want := range []string{
		"  Review proposed auto-mode setup\n\n  Environment\n    · Trusted internal domains:\n  *.example.internal\n",
		"  Allow carve-outs\n    · Deploying to the staging cluster via `make\n  deploy-staging` is routine\n",
		"  Extra soft blocks\n   none suggested\n",
		"  ❯ Looks good — save it\n    Discard and exit\n\n  Enter to confirm · Esc to cancel",
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "$defaults") {
		t.Fatalf("$defaults shown:\n%s", got)
	}
}
