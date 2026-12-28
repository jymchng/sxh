package app

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// familyModels is model.list of an anthropic provider that serves Claude
// Code's family rows: the rows are the aliases, the session's model the
// id the Opus row stands for.
func familyModels(l *daemonlink.FakeLink) {
	levels := []string{"low", "medium", "high", "xhigh", "max"}
	row := func(alias, id, name, blurb string, def bool) map[string]any {
		return map[string]any{"provider": "anthropic", "model": alias, "display": name, "resolved": id, "source": "alias",
			"description": blurb, "supports_effort": true, "effort_levels": levels, "default_effort": "medium",
			"aliases": []string{alias}, "default": def}
	}
	l.Respond("model.list", map[string]any{
		"default": map[string]any{"provider": "anthropic", "model": "claude-opus-5-6"},
		"models": []map[string]any{
			row("opus", "claude-opus-5-6", "Opus", "Opus 5.6 · For complex work and everyday tasks", true),
			row("sonnet", "claude-sonnet-5-6", "Sonnet", "Sonnet 5.6 · Most efficient for simpler tasks", false),
		},
		"effort_levels": levels,
		"session":       map[string]any{"provider": "anthropic", "model": "claude-opus-5-6"},
	})
}

// Claude Code 2.1.358, live (OWN-122): with no effort chosen on Opus 5.6
// "/effort current" says "Effort level: auto (currently medium)" and the
// slider opens on medium. The session's model is the id a family row
// stands for, not a row of its own.
func TestEffortOfFamilyRowModel(t *testing.T) {
	f := cfgFixture(t, nil, withRecords(familyModels), append([]string{"model_switch", "turn_effort", "model_default_effort"}, recFeatures...)...)
	f.command("/effort current")
	wantRecord(t, f, "effort", "current", "Effort level: auto (currently medium)", "", false)
	f.command("/effort")
	if f.topID() != "effort" {
		t.Fatalf("slider not open: %q", f.topID())
	}
	var bar, names string
	for _, l := range strings.Split(ansi.Strip(f.screen()), "\n") {
		if strings.Contains(l, "▲") {
			bar = l
		}
		if strings.Contains(l, "medium") && strings.Contains(l, "xhigh") {
			names = l
		}
	}
	col := func(s, sub string) int {
		i := strings.Index(s, sub)
		if i < 0 {
			return -1
		}
		return len([]rune(s[:i]))
	}
	at, lo, hi := col(bar, "▲"), col(names, "medium"), col(names, "high")
	if bar == "" || names == "" || at < lo || at >= hi {
		t.Fatalf("the slider is not on medium:\n%s\n%s", bar, names)
	}
}
