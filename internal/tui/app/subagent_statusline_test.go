package app

import (
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// CONF-179: subagentStatusLine replaces an agent panel row's text with
// the content the command prints for its id.
func TestSubagentStatusLine(t *testing.T) {
	f := tui5Fixture(t)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	f.m.prefs = f.m.prefs.With(prefs.SubagentStatusLine, map[string]any{"type": "command",
		"command": `while read -r l; do :; done; printf '{"id":"ses-c1","content":"custom row for c1"}\n'`})
	subagents(f)
	f.advance(time.Second)
	f.advance(time.Second)
	s := f.screen()
	if !strings.Contains(s, "custom row for c1") || !strings.Contains(s, "List project functions") && !strings.Contains(s, "Explore") {
		t.Fatalf("decorated row:\n%s", s)
	}
}
