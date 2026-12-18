package transcript

import (
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

// OWN-069 (CMD-116): a LevelAttached system row ("⎿  N skills
// available") hangs under the prompt with no blank row before it, and
// two such rows stack (Claude Code 2.1.341, capture
// cc-2.1.341/slash-a-l/add-dir-skills.txt); an ordinary notice keeps its
// blank row. The same holds in the ctrl+o view and the plain text.
func TestAttachedRowsHangUnderThePrompt(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.user("T1", "hello again")
	f.item("T1", state.ItemSystem, map[string]any{"text": "⎿ \u00a01 agent type available", "level": LevelAttached})
	f.item("T1", state.ItemSystem, map[string]any{"text": "⎿ \u00a02 skills available", "level": LevelAttached})
	f.assistant("T1", "Done.")
	f.item("T1", state.ItemSystem, map[string]any{"text": "a notice", "level": "notice"})
	want := "❯ hello again\n  ⎿ \u00a01 agent type available\n  ⎿ \u00a02 skills available\n\n● Done.\n\n  a notice"
	if scr := trimRows(screenText(m, f.s, 100, 30, opts())); !strings.Contains(scr, want) {
		t.Errorf("want\n%s\nin\n%s", want, scr)
	}
	// ctrl+o: a stamp row comes before the answer.
	o := opts()
	o.Detailed = true
	if scr := trimRows(screenText(m, f.s, 100, 30, o)); !strings.Contains(scr, "❯ hello again\n  ⎿ \u00a01 agent type available\n  ⎿ \u00a02 skills available\n\n") {
		t.Errorf("ctrl+o:\n%s", scr)
	}
	if txt := m.PlainText(f.s, 100, opts()); !strings.Contains(txt, want) {
		t.Errorf("plain text: want\n%s\nin\n%s", want, txt)
	}
}
