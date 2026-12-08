package transcript

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// TUI: the total tokens reminder (a context item of source
// total_tokens_reminder) renders as nothing, in the detailed (ctrl+o)
// view too, as Claude Code drops its total_tokens_reminder attachment
// from the transcript. Other context items keep their rendering.
func TestTotalTokensReminderHidden(t *testing.T) {
	mk := func(source, text string) *state.Item {
		raw, _ := json.Marshal(map[string]any{"text": text, "source": source})
		return &state.Item{ID: "it", Type: ItemContext, Content: raw}
	}
	reminder := mk("total_tokens_reminder", "<system-reminder>\n<total_tokens>15000000 tokens left</total_tokens>\n</system-reminder>")
	for _, detailed := range []bool{false, true} {
		c := RenderCtx{W: 80, O: Options{Theme: theme.Default(), Glyphs: term.Unicode, Detailed: detailed}}
		if rows := renderItem(reminder, c); len(rows) != 0 {
			t.Fatalf("detailed=%v: reminder rendered as %q", detailed, rows)
		}
	}
	c := RenderCtx{W: 80, O: Options{Theme: theme.Default(), Glyphs: term.Unicode, Detailed: true}}
	if rows := renderItem(mk("other", "some context"), c); len(rows) == 0 {
		t.Fatal("another context item lost its rendering")
	}
}
