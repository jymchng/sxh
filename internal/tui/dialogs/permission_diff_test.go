package dialogs

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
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
	s := session(t, "Edit", map[string]any{"path": "calc.py",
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
	raw, _ := json.Marshal(map[string]any{"call_id": "c1", "name": "Edit", "arguments": args})
	s := state.New()
	s.Load(state.Snapshot{
		Session: state.SessionInfo{ID: "ses-1"},
		Items:   []state.Item{{ID: "it-1", SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemToolCall, Content: raw, Seq: 1}},
		Turns:   []state.Turn{{ID: "turn-1", Status: state.TurnWaitingForApproval}},
		Approvals: []state.Approval{{ID: "ap-1", TurnID: "turn-1", Tool: "Edit", CallID: "c1", State: state.ApprovalPending,
			ExpiresAt: now.Add(10 * time.Minute)}},
	})
	old := []string{"def mul(a, b):", "    # product", "    return a * b", "", "", "def div(a, b):", "    if b == 0:", "        raise ZeroDivisionError(\"division by zero\")", "    return a / b"}
	nw := append(append(append([]string{}, old[:5]...), "def mod(a, b):", "    return a % b", "", ""), old[5:]...)
	payload, _ := json.Marshal(map[string]any{"turn_id": "turn-1", "call_id": "c1", "tool": "Edit", "preview": map[string]any{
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

// The prompt of an Edit as Claude Code 2.1.358 draws it (live): the
// title bold in the dialog's colour, the path grey, the diff rows in the
// conversation's colours with bands that end at the text, the file name
// of the question bold.
func TestPromptDiffAs358(t *testing.T) {
	s := session(t, "Edit", map[string]any{"path": "a.txt", "old_string": "line two", "new_string": "line two with more words"}, nil)
	e := env(s)
	p := NewPermission(e, s.Approval("ap-1"), PermissionOptions{CanApprove: true})
	raw := strings.Join(p.View(e, 80, 40), "\n")
	for _, want := range []string{
		"\x1b[1;38;5;153mEdit file\x1b[m",
		"\x1b[38;5;248ma.txt\x1b[m",
		"\x1b[38;5;174;48;5;52m 1 -\x1b[m\x1b[38;5;231;48;5;52mline two\x1b[m\n",
		"\x1b[38;5;114;48;5;22m 1 +\x1b[m\x1b[38;5;231;48;5;22mline two with more words\x1b[m\n",
		"Do you want to make this edit to \x1b[1ma.txt\x1b[m?",
	} {
		if !strings.Contains(raw, want) {
			t.Errorf("no %q in:\n%q", want, raw)
		}
	}
}

// The values an answer names are bold.
func TestLabelBolds(t *testing.T) {
	for label, want := range map[string][]string{
		"Yes, and don't ask again for cp a.txt b.txt and touch c.txt commands in /w/p": {"cp a.txt b.txt", "touch c.txt", "/w/p"},
		"Yes, and don't ask again for example.com":                                     {"example.com"},
		"Yes, and always allow access to /tmp/x from this project":                     {"/tmp/x"},
		"Yes, allow reading from /etc during this session":                             {"/etc"},
		"Yes, and always allow access to /tmp for this session (shift+tab)":            {"(shift+tab)", "/tmp"},
		"Yes, and don't ask again for this tool in this project":                       nil,
		// The answers of a compound command that names a folder
		// (Claude Code 2.1.358, live).
		"Yes, and allow access to /etc and exit 3 commands":                               {"/etc", "exit 3"},
		"Yes, and allow /etc and /usr/lib access and make test * commands":                {"/etc", "/usr/lib", "make test *"},
		"Yes, and allow /etc access and cat /nonexistent-file-x and make test * commands": {"/etc", "cat /nonexistent-file-x", "make test *"},
		"Yes, and always allow access to /w/p and /etc from this project":                 {"/w/p", "/etc"},
		"Yes": nil,
	} {
		if got := labelBolds(label); strings.Join(got, "|") != strings.Join(want, "|") {
			t.Errorf("%q: bold %q, want %q", label, got, want)
		}
	}
	th := theme.Default()
	got := boldPart(th, false, theme.Text, "for cp a and touch c commands in /w", "cp a", "touch c", "/w")
	if want := "for \x1b[1mcp a\x1b[m and \x1b[1mtouch c\x1b[m commands in \x1b[1m/w\x1b[m"; got != want {
		t.Errorf("boldPart = %q, want %q", got, want)
	}
}

// A Read's prompt: "Read(/etc/hostname)" between the rules, no path line.
func TestReadPromptBody(t *testing.T) {
	s := session(t, "Read", map[string]any{"file_path": "/etc/hostname"}, nil)
	e := env(s)
	p := NewPermission(e, s.Approval("ap-1"), PermissionOptions{CanApprove: true})
	got := plain(p.View(e, 80, 40))
	if !strings.Contains(got, "\n Read(/etc/hostname)\n") || strings.Contains(got, "file_path") {
		t.Errorf("read prompt:\n%s", got)
	}
}

// A Write over an existing file (the daemon's preview carries hunks):
// the diff one column in and "Do you want to overwrite a.txt?".
func TestPermissionOverwritePrompt(t *testing.T) {
	args := map[string]any{"path": "a.txt", "content": "one\n2\n"}
	raw, _ := json.Marshal(map[string]any{"call_id": "c1", "name": "Write", "arguments": args})
	s := state.New()
	s.Load(state.Snapshot{
		Session: state.SessionInfo{ID: "ses-1"},
		Items:   []state.Item{{ID: "it-1", SessionID: "ses-1", TurnID: "turn-1", Type: state.ItemToolCall, Content: raw, Seq: 1}},
		Turns:   []state.Turn{{ID: "turn-1", Status: state.TurnWaitingForApproval}},
		Approvals: []state.Approval{{ID: "ap-1", TurnID: "turn-1", Tool: "Write", CallID: "c1", State: state.ApprovalPending,
			ExpiresAt: now.Add(10 * time.Minute)}},
	})
	e := env(s)
	p := NewPermission(e, s.Approval("ap-1"), PermissionOptions{CanApprove: true})
	if got := plain(p.View(e, 80, 40)); !strings.Contains(got, "  1 one\n  2 2\n") || !strings.Contains(got, "Do you want to create a.txt?") {
		t.Fatalf("new file prompt:\n%s", got)
	}
	payload, _ := json.Marshal(map[string]any{"turn_id": "turn-1", "call_id": "c1", "tool": "Write", "preview": map[string]any{
		"edit": map[string]any{"path": "a.txt", "replacements": 1, "hunks": []map[string]any{
			{"old_start": 1, "new_start": 1, "old_lines": []string{"one", "two"}, "new_lines": []string{"one", "2"}}}}}})
	s.Apply(state.Event{Envelope: events.Envelope{Type: "tool.preview", Payload: payload}})
	got := plain(p.View(e, 80, 40))
	if !strings.Contains(got, "  1  one\n  2 -two\n  2 +2\n") || !strings.Contains(got, "Do you want to overwrite a.txt?") {
		t.Fatalf("overwrite prompt:\n%s", got)
	}
}
