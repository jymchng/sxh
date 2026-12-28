package app

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// TestStatusSettingSourcesRowWithNone: /status keeps the "Setting
// sources:" row, with nothing after it, when no settings file is loaded
// (Claude Code 2.1.358, live with an empty settings.json).
func TestStatusSettingSourcesRowWithNone(t *testing.T) {
	f := newTUI4Fixture(t, func(l *daemonlink.FakeLink) {
		scriptContext(l)
		l.Respond("settings.get", map[string]any{"scopes": []map[string]any{
			{"scope": "user", "exists": false, "loaded": true},
			{"scope": "project", "exists": true, "loaded": false},
		}})
	}, "instructions", "memory", "mcp", "model_list", "effort", "settings", "workspace_roots")
	f.send(tea.WindowSizeMsg{Width: 120, Height: 50})
	f.command("/status")
	f.mustContain("Setting sources:", "Auto mode server:")
	for _, line := range strings.Split(f.screen(), "\n") {
		if strings.Contains(line, "Setting sources:") && strings.TrimSpace(line) != "Setting sources:" {
			t.Fatalf("the row names a source: %q", line)
		}
	}
}
