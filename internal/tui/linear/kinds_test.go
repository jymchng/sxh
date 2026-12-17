package linear

import (
	"bytes"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/state"
)

type lin struct {
	t   *testing.T
	s   *state.Session
	out *bytes.Buffer
	p   *Printer
	seq int64
}

func newLin(t *testing.T) *lin {
	s := state.New()
	s.Load(state.Snapshot{Session: state.SessionInfo{ID: "s"}})
	var out bytes.Buffer
	return &lin{t: t, s: s, out: &out, p: New(&out), seq: 0}
}

func (l *lin) add(id, typ string, c map[string]any) {
	l.seq++
	l.s.Apply(created(l.seq, state.Item{ID: id, TurnID: "t1", Type: typ, Content: content(c)}))
}

func (l *lin) update(id, typ string, c map[string]any) {
	l.seq++
	e := created(l.seq, state.Item{ID: id, TurnID: "t1", Type: typ, Content: content(c)})
	e.Type = "message.updated"
	l.s.Apply(e)
}

func (l *lin) event(typ string, payload any) {
	l.seq++
	l.s.Apply(ev(l.seq, typ, payload))
}

// flush syncs and returns what was printed since the last flush.
func (l *lin) flush() string {
	l.p.Sync(l.s)
	got := l.out.String()
	l.out.Reset()
	return got
}

func (l *lin) want(got string, lines ...string) {
	l.t.Helper()
	w := strings.Join(lines, "\n") + "\n"
	if got != w {
		l.t.Fatalf("got:\n%s\nwant:\n%s", got, w)
	}
}

func TestLinearLabelsEveryKind(t *testing.T) {
	l := newLin(t)
	l.add("u", state.ItemUser, map[string]any{"text": "go"})
	l.add("r", state.ItemReasoning, map[string]any{"summary": "Planning the change\nmore"})
	l.add("a", state.ItemAssistant, map[string]any{"text": "Results:\n\n| Name | Size |\n|---|---:|\n| a.go | 10 |\n| b.go | 20 |\n\nDone."})
	l.add("c", state.ItemToolCall, map[string]any{"call_id": "c1", "name": "Edit", "arguments": map[string]any{"path": "calc.py", "old_string": "def f():\n    return 1\n", "new_string": "def f():\n    return 2\n"}})
	l.add("cr", state.ItemToolResult, map[string]any{"call_id": "c1", "output": "ok"})
	l.add("b", state.ItemToolCall, map[string]any{"call_id": "c2", "name": "Bash", "arguments": map[string]any{"command": "false"}})
	l.add("br", state.ItemToolResult, map[string]any{"call_id": "c2", "output": map[string]any{"output": "boom\nmore", "is_error": true}})
	l.add("sys", state.ItemSystem, map[string]any{"text": "Model switched to luna"})
	l.add("sk", state.ItemSystem, map[string]any{"text": "⎿  1 skill available", "level": "attached"})
	l.add("sh", itemUserShell, map[string]any{"command": "git status", "stdout": "clean\n", "exit_code": 0})
	l.add("sh2", itemUserShell, map[string]any{"command": "make", "stderr": "no rule\n", "exit_code": 2})
	l.add("td", itemTodoList, map[string]any{"todos": []map[string]any{
		{"content": "Write tests", "status": "completed"},
		{"content": "Fix bug", "active_form": "Fixing bug", "status": "in_progress"},
		{"content": "Ship", "status": "pending"}}})
	l.add("cp", itemCompaction, map[string]any{"summary": "…"})
	l.add("st", itemSteer, map[string]any{"text": "also update docs"})
	l.add("in", itemInbound, map[string]any{"text": "from parent: hurry"})
	l.add("sa", itemSubagent, map[string]any{"name": "explorer", "status": "completed", "summary": "Found 3 call sites"})
	l.add("cx", itemContext, map[string]any{"text": "hidden model context"})
	l.add("zz", "future_kind", map[string]any{"text": "something new"})
	l.want(l.flush(),
		"you: go",
		"thinking: Planning the change",
		"assistant: Results:",
		"  Name: a.go. Size: 10.",
		"  Name: b.go. Size: 20.",
		"  Done.",
		"tool: Update(calc.py)",
		"  removed line 2:     return 1",
		"  added line 2:     return 2",
		"result: ok",
		"tool: Bash(false)",
		"tool error: boom",
		"system: Model switched to luna",
		"system: 1 skill available",
		"shell: !git status",
		"result: clean",
		"shell: !make",
		"tool error: exit code 2: no rule",
		"todos: 1 of 3 done",
		"  done: Write tests",
		"  in progress: Fixing bug",
		"  pending: Ship",
		"status: conversation compacted",
		"you (while running): also update docs",
		"message: from parent: hurry",
		"agent: explorer · completed",
		"agent result: Found 3 call sites",
		"future_kind: something new",
	)
}

func TestLinearNumberedApprovalWithScopes(t *testing.T) {
	l := newLin(t)
	l.p.Grants = true
	l.add("c", state.ItemToolCall, map[string]any{"call_id": "c1", "name": "Bash", "arguments": map[string]any{"command": "npm test"}})
	l.event("permission.requested", map[string]any{"approval_id": "a1", "turn_id": "t1", "call_id": "c1", "tool": "Bash", "state": "PENDING", "scopes": []string{"once", "session", "workspace"}})
	l.want(l.flush(),
		"tool: Bash(npm test)",
		"Permission Required: Bash(npm test)",
		"  1. Yes",
		"  2. Yes, and don't ask again for this command this session",
		"  3. Yes, and don't ask again for this command in this workspace",
		"  4. No",
		"Type 1-4 and Enter (y or n also work). To add a note, type 1 or 4, then Tab.",
	)
	if !l.p.Pending() {
		t.Fatal("a prompt waits")
	}
	if r, ok := l.p.Input(l.s, "7"); !ok || r != nil || !strings.Contains(l.out.String(), `warning: "7" isn't an option. Enter a number between 1 and 4.`) {
		t.Fatalf("out of range: %v %v %q", r, ok, l.out.String())
	}
	// Enter alone chooses nothing and says so (Claude Code's
	// screen-reader menus).
	if r, ok := l.p.Input(l.s, ""); !ok || r != nil || !strings.Contains(l.out.String(), "warning: Nothing was chosen. Enter a number between 1 and 4.") {
		t.Fatalf("Enter alone: %v %v %q", r, ok, l.out.String())
	}
	cases := map[string]Reply{
		"1": {Kind: ReplyDecide, ID: "a1", Approve: true},
		"y": {Kind: ReplyDecide, ID: "a1", Approve: true},
		"3": {Kind: ReplyDecide, ID: "a1", Approve: true, Scope: "workspace"},
		// A plain "No" stops the turn, as Claude Code's does.
		"4": {Kind: ReplyDecide, ID: "a1", CancelTurn: true, SessionID: l.s.ID(), TurnID: "t1"},
		"N": {Kind: ReplyDecide, ID: "a1", CancelTurn: true, SessionID: l.s.ID(), TurnID: "t1"},
	}
	for in, want := range cases {
		if r, ok := l.p.Input(l.s, in); !ok || r == nil || !reflect.DeepEqual(*r, want) {
			t.Fatalf("%q: %+v", in, r)
		}
	}
	if _, ok := l.p.Input(l.s, "/exit"); ok {
		t.Fatal("commands pass through a prompt")
	}
	l.out.Reset()
	l.p.Rejected(l.s, errors.New("approval already decided"))
	if !strings.Contains(l.out.String(), "error: approval already decided") || !strings.Contains(l.out.String(), "  1. Yes") {
		t.Fatalf("rejected reply re-shows the prompt: %q", l.out.String())
	}
}

// PERM-33: auto mode's choice about reads outside the working
// directories in linear mode: Claude Code's four answers.
func TestLinearOutsideReadsChoice(t *testing.T) {
	l := newLin(t)
	l.p.Grants = true
	l.add("c", state.ItemToolCall, map[string]any{"call_id": "c1", "name": "Read", "arguments": map[string]any{"path": "/etc/hostname"}})
	l.event("permission.requested", map[string]any{"approval_id": "a1", "turn_id": "t1", "call_id": "c1", "tool": "Read", "state": "PENDING",
		"title": "Read outside the working directories", "reason": "Auto mode and the sandbox read outside the working directories without asking.",
		"grant_options": []map[string]any{
			{"scope": "outside_reads", "label": "Yes, and keep allowing any reads outside the working directories"},
			{"scope": "once", "label": "Yes, but ask again next time"}},
		"deny_options": []map[string]any{
			{"id": "block_outside_reads", "label": "No, and block reads outside the working directories from now on"},
			{"id": "", "label": "No, and ask again next time"}}})
	out := l.flush()
	for _, want := range []string{
		"Permission Required: Read outside the working directories: Read(/etc/hostname)",
		"  Auto mode and the sandbox read outside the working directories without asking.",
		"  Allow this read outside the working directories?",
		"  1. Yes, and keep allowing any reads outside the working directories",
		"  2. No, and block reads outside the working directories from now on",
		"  3. No, and ask again next time",
		"  4. Yes, but ask again next time",
		"Type 1-4 and Enter (y allows this read, n refuses it).",
	} {
		if !strings.Contains(out, want) {
			t.Fatalf("choice prompt lacks %q:\n%s", want, out)
		}
	}
	cases := map[string]Reply{
		"1": {Kind: ReplyDecide, ID: "a1", Approve: true, Scope: "outside_reads"},
		"2": {Kind: ReplyDecide, ID: "a1", Deny: "block_outside_reads"},
		"3": {Kind: ReplyDecide, ID: "a1"},
		"n": {Kind: ReplyDecide, ID: "a1"},
		"4": {Kind: ReplyDecide, ID: "a1", Approve: true},
		"y": {Kind: ReplyDecide, ID: "a1", Approve: true},
	}
	for in, want := range cases {
		if r, ok := l.p.Input(l.s, in); !ok || r == nil || !reflect.DeepEqual(*r, want) {
			t.Fatalf("%q: %+v", in, r)
		}
	}
	if r, ok := l.p.Input(l.s, "5"); !ok || r != nil || !strings.Contains(l.out.String(), `warning: "5" isn't an option. Enter a number between 1 and 4.`) {
		t.Fatalf("out of range: %v %v", r, ok)
	}
}

func questionContent(state string, answer any) map[string]any {
	c := map[string]any{
		"interaction_id": "int_1", "kind": "question", "state": state,
		"questions": []map[string]any{
			{"question": "Which database?", "header": "Database", "options": []map[string]any{
				{"label": "SQLite", "description": "Embedded"}, {"label": "Postgres"}}},
			{"question": "Which features?", "multi_select": true, "options": []map[string]any{
				{"label": "auth"}, {"label": "export"}, {"label": "audit"}}},
		},
	}
	if answer != nil {
		c["answer"] = answer
	}
	return c
}

func TestLinearQuestionByNumbers(t *testing.T) {
	l := newLin(t)
	l.add("tc", state.ItemToolCall, map[string]any{"call_id": "q1", "name": "AskUserQuestion", "arguments": map[string]any{"questions": []any{}}})
	l.add("q", itemQuestion, questionContent("PENDING", nil))
	l.want(l.flush(),
		"Question 1 of 2: Database: Which database?",
		"  1. SQLite - Embedded",
		"  2. Postgres",
		"  3. Type something else",
		"Type 1-3 and Enter, or type your own answer. 0 declines.",
	)
	if r, ok := l.p.Input(l.s, "2"); !ok || r != nil {
		t.Fatalf("first of two questions: %+v", r)
	}
	l.want(l.out.String(),
		"Selected: Postgres", // what was chosen is said (D345-29)
		"Question 2 of 2: Which features?",
		"  1. auth",
		"  2. export",
		"  3. audit",
		"  4. Type something else",
		"Type one or more of 1-4 separated by commas, or your own answer. 0 declines.",
	)
	l.out.Reset()
	if r, ok := l.p.Input(l.s, "1, 9"); !ok || r != nil || !strings.Contains(l.out.String(), `warning: "1, 9" isn't an option. Enter numbers between 1 and 4, comma- or space-separated.`) {
		t.Fatalf("a number out of range among several: %v %q", r, l.out.String())
	}
	l.out.Reset()
	r, _ := l.p.Input(l.s, "1, 3")
	want := map[string]any{"answers": map[string]any{"Which database?": "Postgres", "Which features?": []string{"auth", "audit"}}}
	if r == nil || r.Kind != ReplyAnswer || r.ID != "int_1" || !reflect.DeepEqual(r.Answer, want) {
		t.Fatalf("answer: %+v", r)
	}
	// The daemon records the answer; the tool call and result stay silent.
	l.update("q", itemQuestion, questionContent("ANSWERED", map[string]any{"answers": map[string]any{"Which database?": "Postgres", "Which features?": []string{"auth", "audit"}}}))
	l.add("tr", state.ItemToolResult, map[string]any{"call_id": "q1", "output": "Which database? Postgres"})
	l.want(l.flush(),
		"Selected: auth, audit",
		"answer: Database: Postgres",
		"answer: Which features?: auth, audit",
	)
	if l.p.Pending() {
		t.Fatal("answered: no prompt")
	}
}

func TestLinearQuestionFreeTextAndDecline(t *testing.T) {
	l := newLin(t)
	l.add("q", itemQuestion, questionContent("PENDING", nil))
	l.flush()
	if r, _ := l.p.Input(l.s, "3"); r != nil || !strings.Contains(l.out.String(), "Type your answer") {
		t.Fatal("the last option asks for text")
	}
	l.p.Input(l.s, "MariaDB")
	r, _ := l.p.Input(l.s, "ship it all") // own answer typed directly
	want := map[string]any{"answers": map[string]any{"Which database?": map[string]any{"other": "MariaDB"}, "Which features?": map[string]any{"other": "ship it all"}}}
	if r == nil || !reflect.DeepEqual(r.Answer, want) {
		t.Fatalf("free text: %+v", r)
	}
	l2 := newLin(t)
	l2.add("q", itemQuestion, questionContent("PENDING", nil))
	l2.flush()
	if r, _ := l2.p.Input(l2.s, "0"); r == nil || r.Kind != ReplyCancel || r.ID != "int_1" {
		t.Fatalf("0 declines: %+v", r)
	}
	l2.update("q", itemQuestion, map[string]any{"interaction_id": "int_1", "kind": "question", "state": "CANCELLED", "note": "declined by user"})
	l2.want(l2.flush(), "status: question declined (declined by user)")
}

func TestLinearPlanApproval(t *testing.T) {
	l := newLin(t)
	l.event("session.config_changed", map[string]any{"changed": map[string]any{"permission_mode": "plan"}})
	l.add("p", itemPlan, map[string]any{"interaction_id": "int_2", "kind": "plan", "state": "PENDING", "plan": "# Plan\n1. Add tests\n2. Fix bug"})
	l.want(l.flush(),
		"[plan mode on]",
		"plan: Ready to code? Here is the plan:",
		"  # Plan",
		"  1. Add tests",
		"  2. Fix bug",
		"  1. Yes, auto-accept edits",
		"  2. Yes, manually approve edits",
		"  3. No, keep planning",
		"Type 1-3 and Enter. After 3 you can say what to change.",
	)
	if r, _ := l.p.Input(l.s, "1"); r == nil || !reflect.DeepEqual(r.Answer, map[string]any{"approved": true, "next_mode": "acceptEdits"}) {
		t.Fatalf("approve: %+v", r)
	}
	if r, _ := l.p.Input(l.s, "3"); r != nil {
		t.Fatal("3 asks for feedback first")
	}
	if r, _ := l.p.Input(l.s, "split step 2"); r == nil || !reflect.DeepEqual(r.Answer, map[string]any{"approved": false, "feedback": "split step 2"}) {
		t.Fatalf("reject: %+v", r)
	}
	if !strings.Contains(l.out.String(), "What should change?") {
		t.Fatal("feedback is asked for")
	}
	l.out.Reset()
	l.update("p", itemPlan, map[string]any{"interaction_id": "int_2", "kind": "plan", "state": "ANSWERED", "answer": map[string]any{"approved": true, "next_mode": "acceptEdits"}})
	l.event("session.config_changed", map[string]any{"changed": map[string]any{"permission_mode": "acceptEdits"}})
	l.want(l.flush(), "[accept edits on]", "status: plan approved")
}

func TestLinearHistoryInteractionsAndPrime(t *testing.T) {
	l := newLin(t)
	l.add("q", itemQuestion, questionContent("ANSWERED", map[string]any{"answers": map[string]any{"Which database?": "SQLite", "Which features?": []string{"auth"}}}))
	l.want(l.flush(),
		"Question: Database: Which database?",
		"Question: Which features?",
		"answer: Database: SQLite",
		"answer: Which features?: auth",
	)
	// A primed (attached) session does not repeat resolved questions but
	// shows one still pending.
	l2 := newLin(t)
	l2.add("q", itemQuestion, questionContent("ANSWERED", map[string]any{"answers": map[string]any{}}))
	l2.add("q2", itemQuestion, map[string]any{"interaction_id": "int_9", "kind": "question", "state": "PENDING",
		"questions": []map[string]any{{"question": "Proceed?", "options": []map[string]any{{"label": "yes"}, {"label": "no"}}}}})
	l2.p.Prime(l2.s)
	if got := l2.flush(); !strings.HasPrefix(got, "Question: Proceed?\n  1. yes\n") || strings.Contains(got, "Which database") {
		t.Fatalf("primed: %q", got)
	}
}

func TestPlainMarkdownLeavesCodeAlone(t *testing.T) {
	// The fences go (Claude Code 2.1.351 reads a code block's lines only).
	md := "```\n| a | b |\n|---|---|\n```\nplain | pipe"
	if got := plainMarkdown(md); got != "| a | b |\n|---|---|\nplain | pipe" {
		t.Fatalf("fenced tables and lone pipes stay: %q", got)
	}
}

// PERM-08: linear mode announces a mode with the footer's indicator
// text, Claude Code's words.
func TestModeAnnouncementAsFooter(t *testing.T) {
	for mode, want := range map[string]string{
		"bypassPermissions": "[bypass permissions on]", "auto": "[auto mode on]", "dontAsk": "[don't ask on]",
		"acceptEdits": "[accept edits on]", "plan": "[plan mode on]",
	} {
		if got := modeAnnouncement(mode, "default"); got != want {
			t.Errorf("%s: got %q, want %q", mode, got, want)
		}
	}
}

// D348-05 (Claude Code 2.1.348; live 2.1.351 in screen reader mode): a
// note on a permission prompt. Select an option, then Tab: Tab alone
// says which options take one, another option says it takes none, "Yes"
// and "No" ask for the text (Escape goes back), and the note goes with
// the decision; a "No" with a note does not stop the turn.
func TestLinearApprovalNote(t *testing.T) {
	l := newLin(t)
	l.p.Grants = true
	l.add("c", state.ItemToolCall, map[string]any{"call_id": "c1", "name": "Bash", "arguments": map[string]any{"command": "npm test"}})
	l.event("permission.requested", map[string]any{"approval_id": "a1", "turn_id": "t1", "call_id": "c1", "tool": "Bash", "state": "PENDING", "scopes": []string{"once", "session", "workspace"}})
	l.flush()
	l.out.Reset()
	step := func(in, want string) *Reply {
		t.Helper()
		l.out.Reset()
		r, ok := l.p.Input(l.s, in)
		if !ok || !strings.Contains(l.out.String(), want) {
			t.Fatalf("%q: %v %q, want %q", in, ok, l.out.String(), want)
		}
		return r
	}
	if r := step("\t", "To add a note, select 1 or 4, then Tab."); r != nil {
		t.Fatal(r)
	}
	if r := step("2\t", "Option 2 doesn't take a note."); r != nil {
		t.Fatal(r)
	}
	if r := step("9\t", `"9" isn't an option. Enter a number between 1 and 4.`); r != nil {
		t.Fatal(r)
	}
	if r := step("4\t", "Enter text for option 4 (No), or Escape for the list."); r != nil {
		t.Fatal(r)
	}
	if r := step("", "Enter some text, or Escape for the list."); r != nil {
		t.Fatal(r)
	}
	if r := step("\x1b", "Type 1-4 and Enter"); r != nil {
		t.Fatal(r)
	}
	step("4\t", "Enter text for option 4 (No)")
	r := step("use a different name", "")
	if r == nil || !reflect.DeepEqual(*r, Reply{Kind: ReplyDecide, ID: "a1", Note: "use a different name"}) {
		t.Fatalf("note on No: %+v", r)
	}
	r = step("1\tand print it", "")
	if r == nil || !reflect.DeepEqual(*r, Reply{Kind: ReplyDecide, ID: "a1", Approve: true, Note: "and print it"}) {
		t.Fatalf("note on Yes: %+v", r)
	}
}

// D347-54 (Claude Code 2.1.347; live 2.1.351 in screen reader mode): a
// reply is read with what its parts are: headings and quotes say so,
// links give their address, marks and fences go, table rows read
// "Header: value."
func TestPlainMarkdownAsScreenReader(t *testing.T) {
	in := "# Title One\n\nSome text.\n## Sub Two\n> quoted line\n> > nested **bold**\n- item a\n1. first\n" +
		"See [docs](https://example.com/docs) and `code` and *ital* and ~~gone~~.\n" +
		"Visit <https://a.example/x> or [https://b.example](https://b.example).\n" +
		"```go\nfmt.Println(1) // [x](y)\n```\n" +
		"| Name | Size | Note |\n|:--|--:|---|\n| x.go | 10 | first |\n| y.go | 20 | |\n- [ ] todo\n---"
	want := []string{
		"heading level 1: Title One", "", "Some text.", "heading level 2: Sub Two",
		"quoted: quoted line", "quoted: quoted: nested bold", "- item a", "1. first",
		"See docs (https://example.com/docs) and code and ital and ~~gone~~.",
		"Visit https://a.example/x or https://b.example.",
		"fmt.Println(1) // [x](y)",
		"Name: x.go. Size: 10. Note: first.", "Name: y.go. Size: 20. Note: .",
		"- [ ] todo", "---",
	}
	if got := strings.Split(plainMarkdown(in), "\n"); !reflect.DeepEqual(got, want) {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
}
