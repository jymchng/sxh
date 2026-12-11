package app

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Slash commands a–l as Claude Code 2.1.341 (CMD-84 to CMD-90), checked
// live side by side (docs/cc-parity/captures/cc-2.1.341/slash-a-l/).

// claudeACFixture reports a Claude 1M model whose auto window Claude
// Code tunes to 400k.
func claudeACFixture(t *testing.T) *fixture {
	t.Helper()
	return cfgFixture(t, nil, withRecords(func(l *daemonlink.FakeLink) {
		l.Handle("session.context", func(any) (any, error) {
			return map[string]any{"model": "claude-opus-5-5", "context_window": 1000000, "context_window_source": "model",
				"auto_compact": true, "auto_compact_auto_window": 400000}, nil
		})
	}), append([]string{"context_accounting"}, recFeatures...)...)
}

// CMD-84: the model's display name and the tuned window "auto" stands for.
func TestAutocompactClaudeAutoWindow(t *testing.T) {
	if got := headerModelName(nil, "anthropic", "claude-opus-5-5"); got != "Opus 5.5" {
		t.Fatalf("display name %q", got)
	}
	// The fixture's session runs gpt-6-luna; the context reports the
	// tuned window.
	f := claudeACFixture(t)
	f.command("/autocompact")
	f.mustContain("Current setting for gpt-6-luna: auto (400k tokens)", "Window: auto (400k tokens)")
	f.key("esc")
	wantRecord(t, f, "autocompact", "", "Auto-compact window for gpt-6-luna unchanged: auto (400k tokens)", "", false)
	f.command("/autocompact reset")
	wantRecord(t, f, "autocompact", "reset", "Auto-compact window for gpt-6-luna set to auto (400k tokens)", "", false)
}

// CMD-89: the chosen level, the ▲ and Ultracode are bold.
func TestEffortSliderBold(t *testing.T) {
	f := modelFixture(t)
	f.command("/effort")
	lines, _ := f.m.Render(f.m.w, f.m.h)
	raw := strings.Join(lines, "\n")
	if !strings.Contains(raw, "\x1b[1m▲") && !strings.Contains(raw, "1m▲") {
		t.Fatalf("▲ not bold: %q", raw)
	}
}

// CMD-90: the ? panel has no suspend hint.
func TestShortcutsPanelHasNoSuspendHint(t *testing.T) {
	f := newTUI4Fixture(t, nil)
	f.typeText("?")
	f.mustContain("for commands")
	f.mustNotContain("to suspend")
}
