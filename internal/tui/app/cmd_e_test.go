package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Group E commands (Claude Code 2.1.337 commands sxh lacked): golden
// texts from the bundle (docs/cc-parity/commands-audit.md §4).

func TestRadioStickersStub(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/radio")
	wantRecord(t, f, "radio", "", "/radio comes from Extras, which isn't running in this session.", "", false)
	f.command("/stickers")
	wantRecord(t, f, "stickers", "", "/stickers comes from Extras, which isn't running in this session.", "", false)
	for _, e := range f.m.commandEntries() {
		if e.Name == "radio" || e.Name == "stickers" {
			t.Fatalf("/%s is listed; Claude Code hides it", e.Name)
		}
	}
}

func TestTUICommand(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(nil), recFeatures...)
	f.command("/tui")
	wantRecord(t, f, "tui", "", "Current renderer: fullscreen. Usage: /tui <classic|fullscreen>", "system", false)
	f.command("/tui Weird")
	wantRecord(t, f, "tui", "Weird", `Unknown renderer "weird". Usage: /tui <classic|fullscreen>`, "system", false)
	f.command("/tui classic")
	wantRecord(t, f, "tui", "classic", "sxh only has the fullscreen renderer.", "system", false)
	f.command("/tui fullscreen")
	wantRecord(t, f, "tui", "fullscreen", "Already using the fullscreen renderer.", "system", false)
	raw, err := os.ReadFile(filepath.Join(f.m.o.ConfigDir, "settings.json"))
	if err != nil || !strings.Contains(string(raw), `"tui": "fullscreen"`) {
		t.Fatalf("settings.json %s (%v); want tui fullscreen", raw, err)
	}
}

func TestRecapCommand(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(func(l *daemonlink.FakeLink) {
		l.Respond("session.side_query", map[string]any{"answer": "  Fixing the parser; next: tests.  "})
	}), append([]string{gateSidePurpose}, recFeatures...)...)
	f.command("/recap")
	wantRecord(t, f, "recap", "", "Nothing to recap yet — send a message first.", "", false)
	it := item("it-1", "turn-1", state.ItemUser, 1, map[string]any{"text": "fix the parser"})
	f.m.s.PutLocalItem(it)
	f.command("/recap")
	wantRecord(t, f, "recap", "", "Fixing the parser; next: tests.", "", false)
	var p map[string]any
	lastParams(t, f.link, "session.side_query", &p)
	if p["purpose"] != "away_summary" {
		t.Fatalf("side_query params %v", p)
	}
	f.link.Respond("session.side_query", map[string]any{"answer": ""})
	f.command("/recap")
	wantRecord(t, f, "recap", "", "Couldn't generate a recap. Run with --debug for details.", "", false)
}
