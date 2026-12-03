package dialogs

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func diffKinds(rows []paneDiffRow) string {
	var b strings.Builder
	for _, r := range rows {
		if r.kind == 0 {
			b.WriteString("~|")
			continue
		}
		b.WriteByte(r.kind)
		b.WriteString(r.text)
		b.WriteByte('|')
	}
	return b.String()
}

// Side-by-side 6.1 (bug B4): a replaced line lists the removed line before
// the lines that replace it.
func TestPaneLineDiffRemovedBeforeAdded(t *testing.T) {
	cases := []struct{ old, nw, want string }{
		{"    return sum(values) // len(values)", "    if not values:\n        return 0\n    return sum(values) / len(values)",
			"-    return sum(values) // len(values)|+    if not values:|+        return 0|+    return sum(values) / len(values)|"},
		{"a\nb\nc", "a\nx\nc", " a|-b|+x| c|"},
		{"a\nb\nc\nd", "a\nx\ny\nd", " a|-b|-c|+x|+y| d|"},
		{"a\nb\nc\nd", "b\nX\nd\ne", "-a| b|-c|+X| d|+e|"},
		{"a\nc", "a\nb\nc", " a|+b| c|"},
	}
	for _, c := range cases {
		if got := diffKinds(paneLineDiff(splitKeep(c.old), splitKeep(c.nw), 1, 1)); got != c.want {
			t.Errorf("diff(%q, %q) = %q, want %q", c.old, c.nw, got, c.want)
		}
	}
	// Numbers: a removed line carries the old file's number, the others
	// the new file's.
	rows := paneLineDiff([]string{"a", "b", "c"}, []string{"a", "x", "y", "c"}, 10, 20)
	got := ""
	for _, r := range rows {
		got += string(r.kind) + itoaTest(r.n) + " "
	}
	if want := " 20 -11 +21 +22  23 "; got != want {
		t.Errorf("numbers %q, want %q", got, want)
	}
}

func itoaTest(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}

func TestPaneContextKeepsThreeLines(t *testing.T) {
	old := strings.Split("1 2 3 4 5 6 7 8 9 10 11 12 13 14 15 16", " ")
	nw := append([]string{}, old...)
	nw[1], nw[14] = "two", "fifteen"
	rows := paneContext(paneLineDiff(old, nw, 1, 1), 3)
	if got, want := diffKinds(rows), " 1|-2|+two| 3| 4| 5|~| 12| 13| 14|-15|+fifteen| 16|"; got != want {
		t.Errorf("context rows = %q, want %q", got, want)
	}
}

// The edit prompt of the side-by-side study: removed first, snippet
// numbers without hunks.
func TestPermissionEditPromptOrder(t *testing.T) {
	s := session(t, "edit_file", map[string]any{"path": "calc.py",
		"old_string": "    return sum(values) // len(values)",
		"new_string": "    if not values:\n        return 0\n    return sum(values) / len(values)"}, nil)
	e := env(s)
	p := NewPermission(e, s.Approval("ap-1"), PermissionOptions{CanApprove: true})
	got := plain(p.View(e, 80, 40))
	want := " 1 -    return sum(values) // len(values)\n" +
		" 1 +    if not values:\n" +
		" 2 +        return 0\n" +
		" 3 +    return sum(values) / len(values)\n"
	if !strings.Contains(got, want) {
		t.Fatalf("edit prompt diff:\n%s\nwant:\n%s", got, want)
	}
}

// With the daemon's hunks (tool.preview) the prompt shows the file's line
// numbers and three lines of context on each side (tui/13).
func TestPermissionEditPromptUsesPreviewHunks(t *testing.T) {
	args := map[string]any{"path": "calc.py", "old_string": "\n\ndef div(a, b):", "new_string": "\n\ndef mod(a, b):\n    return a % b\n\n\ndef div(a, b):"}
	raw, _ := json.Marshal(map[string]any{"call_id": "c1", "name": "edit_file", "arguments": args})
	s := state.New()
	s.Load(state.Snapshot{
		Session: state.SessionInfo{ID: "ses-1"},
		Items:   []state.Item{{ID: "it-1", SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemToolCall, Content: raw, Seq: 1}},
		Turns:   []state.Turn{{ID: "turn-1", Status: state.TurnWaitingForApproval}},
		Approvals: []state.Approval{{ID: "ap-1", TurnID: "turn-1", Tool: "edit_file", CallID: "c1", State: state.ApprovalPending,
			ExpiresAt: now.Add(10 * time.Minute)}},
	})
	old := []string{"def mul(a, b):", "    # product", "    return a * b", "", "", "def div(a, b):", "    if b == 0:", "        raise ZeroDivisionError(\"division by zero\")", "    return a / b"}
	nw := append(append(append([]string{}, old[:5]...), "def mod(a, b):", "    return a % b", "", ""), old[5:]...)
	payload, _ := json.Marshal(map[string]any{"turn_id": "turn-1", "call_id": "c1", "tool": "edit_file", "preview": map[string]any{
		"edit": map[string]any{"path": "calc.py", "replacements": 1, "hunks": []map[string]any{
			{"old_start": 11, "new_start": 11, "old_lines": old, "new_lines": nw}}}}})
	s.Apply(state.Event{Envelope: events.Envelope{Type: "tool.preview", Payload: payload}})
	e := env(s)
	p := NewPermission(e, s.Approval("ap-1"), PermissionOptions{CanApprove: true})
	got := plain(p.View(e, 120, 40))
	want := " 13      return a * b\n" +
		" 14\n" +
		" 15\n" +
		" 16 +def mod(a, b):\n" +
		" 17 +    return a % b\n" +
		" 18 +\n" +
		" 19 +\n" +
		" 20  def div(a, b):\n" +
		" 21      if b == 0:\n" +
		" 22          raise ZeroDivisionError(\"division by zero\")\n"
	if !strings.Contains(got, want) {
		t.Fatalf("edit prompt with hunks:\n%s\nwant:\n%s", got, want)
	}
	if strings.Contains(got, "# product") || strings.Contains(got, "return a / b") {
		t.Fatalf("more than three context lines:\n%s", got)
	}
	for _, w := range []int{40, 60, 80} {
		checkWidth(t, p.View(e, w, 40), w)
	}
}
