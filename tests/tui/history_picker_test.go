package tui

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// Ctrl+R is Claude Code 2.1.339's prompt history picker (COMP-06;
// internal/tui/dialogs/historypick, whose testdata holds the 2.1.339
// screens): typing filters, Ctrl+S cycles everywhere → session →
// project, Esc keeps the draft, Enter puts the prompt in the composer
// without sending it.

const (
	pickerTitle = "Search prompts · "
	pickerHints = "↑/↓ to navigate · ctrl+s to change scope · enter to use · esc to cancel"
)

// seedHistory writes prompts to the TUI's history file (~/.sxh), oldest
// first, as Claude Code's history.jsonl lines.
func seedHistory(t *testing.T, home string, lines ...[2]string) {
	t.Helper()
	dir := filepath.Join(home, ".sxh")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	var b strings.Builder
	now := time.Now()
	for i, l := range lines {
		raw, _ := json.Marshal(map[string]any{
			"display": l[0], "pastedContents": map[string]any{}, "project": l[1],
			"sessionId": "seeded-session", "timestamp": now.Add(time.Duration(i-len(lines)) * time.Hour).UnixMilli(),
		})
		b.Write(append(raw, '\n'))
	}
	if err := os.WriteFile(filepath.Join(dir, "history.jsonl"), []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
}

// focusedRow is the picker row that carries the pointer.
func focusedRow(s harness.Screen, text string) bool {
	r := s.Row(text)
	return r >= 0 && strings.Contains(strings.Split(s.String(), "\n")[r], promptGlyph+" ")
}

func TestHistoryPicker(t *testing.T) {
	f := newFixture(t)
	seedHistory(t, f.home,
		[2]string{"deploy the staging cluster", "/elsewhere"},
		[2]string{"fix the flaky parser test", realPath(t, f.workspace)},
		[2]string{"rename the helper to parseConfig", "/elsewhere"},
	)
	term := f.start(classic)

	// The draft pre-fills the filter; nothing matches it.
	term.Type("draft")
	term.WaitFor("draft")
	term.Send(harness.KeyCtrlR)
	s := term.WaitFor(harness.All(pickerTitle+"everywhere", `No prompts match "draft"`, "⌕ draft", "ctrl+s to change scope · esc to cancel"))
	term.Checkpoint("no-match")
	// Esc closes it and keeps the draft.
	term.Send(harness.KeyEsc)
	s = term.WaitGone(pickerTitle)
	if !s.Contains(promptGlyph + " draft") {
		t.Fatalf("Esc lost the draft:\n%s", s.Framed())
	}

	// Ctrl+U clears the filter: every prompt, the newest focused at the
	// bottom; Ctrl+S cycles the scope.
	term.Send(harness.KeyCtrlR)
	term.WaitFor("⌕ draft")
	term.Send(harness.Ctrl('u'))
	s = term.WaitFor(harness.All(pickerHints, "deploy the staging cluster"))
	if !focusedRow(s, "rename the helper to parseConfig") || s.Row("deploy the staging cluster") > s.Row("fix the flaky parser test") {
		t.Fatalf("want the newest prompt focused at the bottom:\n%s", s.Framed())
	}
	term.Checkpoint("everywhere")
	term.Send(harness.Ctrl('s'))
	term.WaitFor(harness.All(pickerTitle+"session", "No prompts yet"))
	term.Send(harness.Ctrl('s'))
	s = term.WaitFor(harness.All(pickerTitle+"project", "fix the flaky parser test"))
	if s.Contains("deploy the staging cluster") || s.Contains("rename the helper") {
		t.Fatalf("the project scope shows another workspace's prompts:\n%s", s.Framed())
	}
	term.Send(harness.Ctrl('s'))
	term.WaitFor(harness.All(pickerTitle+"everywhere", "deploy the staging cluster"))

	// Typing filters; ↑ moves to an older prompt; Enter puts it in the
	// composer, not sent.
	term.Type("e")
	term.WaitFor("⌕ e")
	term.Send(harness.KeyUp)
	term.WaitFor(func(s harness.Screen) bool { return focusedRow(s, "fix the flaky parser test") })
	term.Send(harness.KeyEnter)
	s = term.WaitGone(pickerTitle)
	if !s.Contains(promptGlyph + " fix the flaky parser test") {
		t.Fatalf("Enter did not put the prompt in the composer:\n%s", s.Framed())
	}
	term.Checkpoint("used")
}

// realPath resolves symlinks (macOS temp dirs live under /private).
func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
