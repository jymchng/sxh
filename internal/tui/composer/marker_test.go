package composer

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/theme"
)

// AddMarker styles ranges of the draft; the text stays the same, bad
// ranges are ignored and the composer's own marks are drawn over it.
func TestAddMarkerStylesTheDraft(t *testing.T) {
	m := newTest(t)
	th := theme.Default()
	m.opts.Theme = th
	m.AddMarker(func(buf []rune) []Mark {
		i := strings.Index(string(buf), "magic")
		if i < 0 {
			return nil
		}
		start := len([]rune(string(buf)[:i]))
		return []Mark{{Start: start, End: start + 5, Tok: theme.Error}, {Start: -1, End: 99, Tok: theme.Error}}
	})
	typeText(m, "say magic now")
	lines, _, _ := m.View(60, 3)
	if got := ansi.Strip(lines[0]); !strings.Contains(got, "say magic now") {
		t.Fatalf("text changed: %q", got)
	}
	if !strings.Contains(lines[0], th.Render(theme.Error, "magic")) {
		t.Fatalf("mark not drawn: %q", lines[0])
	}
	m.SetValue("plain")
	lines, _, _ = m.View(60, 3)
	if strings.Contains(lines[0], th.Render(theme.Error, "plain")) {
		t.Fatal("marked text without a match")
	}
}
