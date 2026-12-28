package transcript

import (
	"fmt"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func screenText(m *Model, s *state.Session, w, h int, o Options) string {
	return strings.Join(strip(m.View(s, w, h, o)), "\n")
}

func TestGroupReadsAndSearches(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "look around")
	f.runTool("T1", "c1", "Read", map[string]any{"path": "a.go"}, "package a\n", false)
	f.runTool("T1", "c2", "Read", map[string]any{"path": "b.go"}, "package b\n", false)
	f.runTool("T1", "c3", "Grep", map[string]any{"query": "greet"}, "a.go:1: greet\n", false)
	f.runTool("T1", "c4", "Read", map[string]any{"path": "missing.go"}, "no such file", true)
	f.assistant("T1", "Done.")
	f.finish("T1", state.TurnCompleted, "")
	o := opts()
	scr := screenText(m, f.s, 100, 30, o)
	// CC order (search before read), distinct files, the failed read stays
	// in the group as "· 1 failed".
	if !strings.Contains(scr, "  Searched for 1 pattern, read 3 files · 1 failed") {
		t.Fatalf("reads and searches should fold into one line:\n%s", scr)
	}
	if strings.Contains(scr, "Read(missing.go)") {
		t.Fatalf("a failed read stays in the group:\n%s", scr)
	}
	o.Detailed = true
	scr = screenText(m, f.s, 100, 40, o)
	for _, want := range []string{"● Read(a.go)", "● Read(b.go)", "● Grep(greet)", "Read 1 line", "● Read(missing.go)", "Error: no such file"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("detailed view should expand the group (%q):\n%s", want, scr)
		}
	}
}

func TestGroupRunningShowsLatest(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Second)
	f.startTurn("T1", "look")
	f.runTool("T1", "c1", "Read", map[string]any{"path": "a.go"}, "x\n", false)
	f.call("T1", "c2", "Read", map[string]any{"path": "README.md"})
	o := opts()
	scr := screenText(m, f.s, 80, 12, o)
	if !strings.Contains(scr, "● Reading 2 files…") || !strings.Contains(scr, "  ⎿  README.md") {
		t.Fatalf("running group (tui/08):\n%s", scr)
	}
	if !m.Animating(f.s, o) {
		t.Fatal("a running group blinks with full motion")
	}
	o.Motion = anim.MotionOff
	if m.Animating(f.s, o) {
		t.Fatal("nothing animates with motion off")
	}
}

func TestThoughtSegments(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-20 * time.Second)
	f.startTurn("T1", "why?")
	f.thinking("T1", "Look at the zero check.")
	f.tick(7 * time.Second)
	f.thinking("T1", " Then the docs.")
	o := opts()
	o.Now = f.at
	scr := screenText(m, f.s, 80, 12, o)
	if !strings.Contains(scr, "Thinking for 7s…") {
		t.Fatalf("live thinking row:\n%s", scr)
	}
	o.Detailed = true
	if scr = screenText(m, f.s, 80, 12, o); !strings.Contains(scr, "∴ Look at the zero check. Then the docs.") || strings.Contains(scr, "∴ Thinking") {
		t.Fatalf("detailed live thinking:\n%s", scr)
	}
	f.tick(2 * time.Second)
	f.delta("T1", "Because b can be zero.\n")
	o.Detailed = false
	o.Now = f.at
	scr = screenText(m, f.s, 80, 12, o)
	if !strings.Contains(scr, "  Thought for 9s") || !strings.Contains(scr, "● Because b can be zero.") {
		t.Fatalf("finished thinking (tui/11):\n%s", scr)
	}
	// A second segment after a shell command folds with it and the first
	// segment into one group (the answer text is streamed, not an item).
	f.runTool("T1", "c1", "Bash", map[string]any{"command": "make"}, "ok\n", false)
	f.thinking("T1", "Now verify.")
	f.tick(3 * time.Second)
	f.delta("T1", " Verified.")
	f.finish("T1", state.TurnCompleted, "")
	o.Now = f.at
	scr = screenText(m, f.s, 80, 20, o)
	if strings.Count(scr, "Thought for") != 1 || !strings.Contains(scr, "  Thought for 12s, ran 1 shell command") {
		t.Fatalf("one group with both reasoning segments expected:\n%s", scr)
	}
	o.Detailed = true
	if scr = screenText(m, f.s, 80, 30, o); strings.Count(scr, "∴ ") != 2 || !strings.Contains(scr, "∴ Now verify.") || strings.Contains(scr, "Thought for") {
		t.Fatalf("two reasoning segments in the detailed view:\n%s", scr)
	}
}

// A quick answer is stored before the thought is drawn (events of one
// batch): the thought still goes above it, as in Claude Code 2.1.358.
func TestThoughtOfAQuickAnswerStaysAboveIt(t *testing.T) {
	for _, tool := range []bool{false, true} {
		m := New()
		f := newFx(t).withModel(m)
		f.at = t0.Add(-20 * time.Second)
		f.startTurn("T1", "why?")
		f.m = nil // one batch: nothing is drawn until its end
		id := fmt.Sprintf("item-%03d", f.n+1)
		f.live("agent.thinking", map[string]any{"turn_id": "T1", "item_id": id, "delta": "Look at the zero check."})
		f.tick(time.Second)
		f.live("message.delta", map[string]any{"turn_id": "T1", "item_id": id, "kind": "text", "delta": "Because b can be zero."})
		f.assistant("T1", "Because b can be zero.")
		if tool {
			f.runTool("T1", "c1", "Write", map[string]any{"file_path": "/w/a.txt", "content": "x"}, "ok\n", false)
			f.s.Tool("c1").ModelItem = id
		}
		f.m = m
		f.sync(state.Change{Stream: true})
		o := opts()
		o.Now = f.at
		scr := screenText(m, f.s, 80, 20, o)
		thought, answer := strings.Index(scr, "Thought for 1s"), strings.Index(scr, "Because b can be zero.")
		if thought < 0 || answer < 0 || thought > answer {
			t.Fatalf("tool=%v: the thought goes above its answer:\n%s", tool, scr)
		}
	}
}

func TestPersistedReasoningReplacesObserved(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-20 * time.Second)
	f.startTurn("T1", "why?")
	f.thinking("T1", "Look at the zero check.")
	f.tick(4 * time.Second)
	f.reasoning("T1", "Look at the zero check.")
	o := opts()
	o.Now = f.at
	scr := screenText(m, f.s, 80, 12, o)
	if strings.Count(scr, "Thought for") != 1 || strings.Contains(scr, "Thinking for") {
		t.Fatalf("the persisted reasoning item replaces the observed segment:\n%s", scr)
	}
}

func TestSearchHighlightsAndCycles(t *testing.T) {
	m := New()
	f := longSession(t, m, 12)
	o := opts()
	o.Detailed = true
	m.View(f.s, 60, 10, o)
	m.Top() // search runs forward from the top of the view
	m.View(f.s, 60, 10, o)
	if n := searchAll(m, "line two"); n != 12 {
		t.Fatalf("matches = %d, want 12", n)
	}
	// Claude Code 2.1.358 (live): a search opens on its last match,
	// wherever the view stands.
	if cur, total := m.Matches(); cur != 12 || total != 12 {
		t.Fatalf("Matches = %d/%d", cur, total)
	}
	raw := m.View(f.s, 60, 10, o)
	found := false
	for _, l := range raw {
		if strings.Contains(ansi.Strip(l), "line two") && strings.Contains(l, "\x1b[") {
			found = true
		}
	}
	if !found {
		t.Fatalf("the last match should be on screen and highlighted")
	}
	m.NextMatch()
	if cur, _ := m.Matches(); cur != 1 {
		t.Fatalf("n from the last match wraps to the first, got %d", cur)
	}
	m.PrevMatch()
	if cur, _ := m.Matches(); cur != 12 {
		t.Fatalf("N from the first match wraps to the last, got %d", cur)
	}
	m.NextMatch()
	m.NextMatch()
	if cur, _ := m.Matches(); cur != 2 {
		t.Fatalf("n moves forward, got %d", cur)
	}
	if n := searchAll(m, "LINE"); n != 0 {
		t.Fatalf("an upper-case query is case sensitive, got %d", n)
	}
	if n := searchAll(m, "ANSWER 1 line"); n != 0 {
		t.Fatalf("got %d", n)
	}
	if n := searchAll(m, "answer 1 line"); n != 2 {
		t.Fatalf("smart case: %d", n)
	}
	m.Search("")
	if _, total := m.Matches(); total != 0 {
		t.Fatal("an empty query clears the matches")
	}
}

func TestPromptJumpsAndStickyHeader(t *testing.T) {
	m := New()
	f := longSession(t, m, 6)
	o := opts()
	const w, h = 60, 8
	m.View(f.s, w, h, o)
	m.Top()
	m.View(f.s, w, h, o)
	if !m.NextPrompt() {
		t.Fatal("NextPrompt from the top")
	}
	rows := strip(m.View(f.s, w, h, o))
	if !strings.HasPrefix(rows[0], "❯ question 2") {
		t.Fatalf("} should put the next prompt on the first row: %q", rows[0])
	}
	m.NextPrompt()
	m.PrevPrompt()
	if rows = strip(m.View(f.s, w, h, o)); !strings.HasPrefix(rows[0], "❯ question 2") {
		t.Fatalf("{ back: %q", rows[0])
	}
	m.ScrollBy(3) // into the answer: the prompt scrolls away
	rows = strip(m.View(f.s, w, h, o))
	if !strings.HasPrefix(rows[0], "❯ question 2") || m.HitTest(0).Kind != HitSticky {
		t.Fatalf("sticky header (TERM-09): %q", rows[0])
	}
	// The sticky header is a user message: it sits on the user band
	// (REND-02), full width, like the prompt it stands for.
	raw := m.View(f.s, w, h, o)
	bg := o.Theme.Spec(theme.UserMessageBg).BG
	on, _, _ := strings.Cut(theme.Spec{BG: bg}.Style().Styled("x"), "x")
	params := strings.TrimSuffix(strings.TrimPrefix(on, "\x1b["), "m") // e.g. 48;5;235
	if bg == nil || params == "" || !strings.Contains(raw[0], params+"m") {
		t.Fatalf("sticky header without the user band: %q", raw[0])
	}
	if got := term.Width(raw[0]); got != w {
		t.Fatalf("sticky header is %d cells, want the full width %d", got, w)
	}
	if !m.JumpToSticky() {
		t.Fatal("a click on the sticky header jumps to its prompt")
	}
	if rows = strip(m.View(f.s, w, h, o)); !strings.HasPrefix(rows[0], "❯ question 2") || m.HitTest(0).Kind == HitSticky {
		t.Fatalf("after the jump the prompt itself is the first row: %q", rows[0])
	}
	for m.NextPrompt() {
		if m.Following() {
			break
		}
	}
	if !m.Following() {
		t.Fatal("past the last prompt } returns to the bottom")
	}
}

func TestClickExpandsCollapsedTool(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "count")
	f.runTool("T1", "c1", "count_to", map[string]any{"n": 9}, numbers(9), false)
	f.finish("T1", state.TurnCompleted, "")
	o := opts()
	rowOf := func(text string) int {
		y := -1
		for i, r := range strip(m.View(f.s, 60, 20, o)) {
			if strings.Contains(r, text) {
				y = i
			}
		}
		return y
	}
	h := m.HitTest(rowOf(`count_to({"n":9})`))
	if h.Kind != HitBlock || !h.Collapsible || h.Expanded {
		t.Fatalf("hit = %+v", h)
	}
	if !m.Toggle(h.Key) {
		t.Fatal("toggle")
	}
	scr := screenText(m, f.s, 60, 20, o)
	if !strings.Contains(scr, "     9") || strings.Contains(scr, "+6 lines") {
		t.Fatalf("a click expands the tool (claude-code/24):\n%s", scr)
	}
	m.Toggle(h.Key)
	if scr = screenText(m, f.s, 60, 20, o); !strings.Contains(scr, "… +6 lines") {
		t.Fatalf("a second click collapses it:\n%s", scr)
	}

	// A click on a group expands its members (REND-24).
	f.startTurn("T2", "count again")
	f.runTool("T2", "c2", "Bash", map[string]any{"command": "seq 1 9"}, numbers(9), false)
	f.finish("T2", state.TurnCompleted, "")
	h = m.HitTest(rowOf("Ran 1 shell command"))
	if h.Kind != HitBlock || !h.Collapsible || h.Expanded || !m.Toggle(h.Key) {
		t.Fatalf("group hit = %+v", h)
	}
	if scr = screenText(m, f.s, 60, 20, o); !strings.Contains(scr, "● Bash(seq 1 9)") || strings.Contains(scr, "Ran 1 shell command") {
		t.Fatalf("a click expands the group:\n%s", scr)
	}
	// The prompt is not collapsible.
	if hp := m.HitTest(rowOf("❯ count again")); hp.Kind != HitBlock || hp.Collapsible {
		t.Fatalf("prompt hit = %+v", hp)
	}
}

func TestSelectionText(t *testing.T) {
	m := New()
	f := longSession(t, m, 2)
	o := opts()
	rows := strip(m.View(f.s, 60, 20, o))
	ya, yb := -1, -1
	for i, r := range rows {
		if strings.HasPrefix(r, "● answer 2 line one") {
			ya = i
		}
		if strings.HasPrefix(r, "  answer 2 line two") {
			yb = i
		}
	}
	a, ok1 := m.PointAt(2, ya)
	b, ok2 := m.PointAt(10, yb)
	if !ok1 || !ok2 {
		t.Fatal("points")
	}
	m.SetSelection(b, a) // backwards drag
	// The reply's two-cell indent is not copied (Claude Code 2.1.351,
	// D347-41 probe).
	if got := m.SelectedText(); got != "answer 2 line one\n\nanswer 2" {
		t.Fatalf("selection = %q", got)
	}
	raw := m.View(f.s, 60, 20, o)
	if !strings.Contains(raw[ya], "\x1b[") {
		t.Fatal("the selection is highlighted")
	}
	p, _ := m.PointAt(5, ya)
	m.SelectWord(p)
	if got := m.SelectedText(); got != "answer" {
		t.Fatalf("double click selects a word: %q", got)
	}
	m.SelectLine(p)
	if got := m.SelectedText(); got != "answer 2 line one" {
		t.Fatalf("triple click selects the row: %q", got)
	}
	m.ClearSelection()
	if m.HasSelection() || m.SelectedText() != "" {
		t.Fatal("clear")
	}
}

func TestScrollSaveRestore(t *testing.T) {
	m := New()
	f := longSession(t, m, 10)
	o := opts()
	m.View(f.s, 60, 10, o)
	m.ScrollBy(-17)
	saved := m.Scroll()
	before := screenText(m, f.s, 60, 10, o)
	if saved.Follow || saved.Key == "" {
		t.Fatalf("saved = %+v", saved)
	}
	m.Bottom()
	m.SetScroll(saved)
	if got := screenText(m, f.s, 60, 10, o); got != before {
		t.Fatalf("restored view differs:\n%s\nwant:\n%s", got, before)
	}
	// A reattach (Reset) keeps the position (tui/94).
	m.Sync(f.s, state.Change{Reset: true})
	if got := screenText(m, f.s, 60, 10, o); got != before {
		t.Fatalf("reset moved the view:\n%s", got)
	}
	m.SetScroll(ScrollPos{Key: "gone"})
	if !m.Following() {
		t.Fatal("an unknown key follows")
	}
}

func TestFocusView(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Hour)
	f.startTurn("T1", "first")
	f.assistant("T1", "first answer")
	f.finish("T1", state.TurnCompleted, "")
	f.startTurn("T2", "second")
	f.runTool("T2", "c1", "Read", map[string]any{"path": "a.go"}, "x\n", false)
	f.runTool("T2", "c2", "Edit", map[string]any{"path": "a.go", "old_string": "x", "new_string": "y\nz"}, "ok", false)
	f.runTool("T2", "c3", "Bash", map[string]any{"command": "make"}, "ok\n", false)
	f.assistant("T2", "second answer")
	f.finish("T2", state.TurnCompleted, "")
	o := opts()
	o.Focus = true
	scr := screenText(m, f.s, 100, 20, o)
	for _, bad := range []string{"first", "Bash(make)"} {
		if strings.Contains(scr, bad) {
			t.Fatalf("focus view shows only the current turn's prompt, summary and answer (%q):\n%s", bad, scr)
		}
	}
	for _, want := range []string{"❯ second", "⎿ \u00a03 tool calls · Read ×1 · Update ×1 (+2 −1) · Bash ×1", "● second answer"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("focus view missing %q:\n%s", want, scr)
		}
	}
	o.Focus = false
	if scr = screenText(m, f.s, 100, 30, o); !strings.Contains(scr, "first answer") {
		t.Fatalf("leaving the focus view restores everything:\n%s", scr)
	}
}

func TestPlainTextProjection(t *testing.T) {
	m := New()
	f := longSession(t, m, 3)
	o := opts()
	o.Detailed = true
	txt := m.PlainText(f.s, 60, o)
	if strings.Contains(txt, "\x1b") {
		t.Fatal("plain text has escapes")
	}
	for _, want := range []string{"❯ question 1", "● answer 3 line one", "✻ "} {
		if !strings.Contains(txt, want) {
			t.Fatalf("missing %q:\n%s", want, txt)
		}
	}
	if !strings.Contains(txt, "10:5") && !strings.Contains(txt, "11:0") {
		t.Fatalf("detailed stamps missing:\n%s", txt)
	}
}

func TestDetailedStampRow(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "hi")
	f.assistant("T1", "hello")
	o := opts()
	o.Detailed = true
	rows := strip(m.View(f.s, 60, 10, o))
	want := "11:59 AM claude-sonnet-4-5"
	found := false
	for _, r := range rows {
		if strings.HasSuffix(r, want) && strings.HasPrefix(r, " ") {
			found = true
		}
	}
	if !found {
		t.Fatalf("right-aligned stamp %q missing:\n%s", want, strings.Join(rows, "\n"))
	}
	o.Clock = anim.Clock24()
	if scr := screenText(m, f.s, 60, 10, o); !strings.Contains(scr, "11:59 claude-sonnet-4-5") {
		t.Fatalf("24-hour stamp:\n%s", scr)
	}
}

func TestHyperlinkFallbackAndSyntaxToggle(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "links")
	f.assistant("T1", "See [the docs](https://example.com/docs).\n\n```go\nfunc main() {}\n```")
	o := opts()
	o.Hyperlinks = false
	raw := strings.Join(m.View(f.s, 80, 12, o), "\n")
	// Claude Code 2.1.358 (live under tmux): "text (url)", plain, the
	// url itself inside OSC 8.
	if !strings.Contains(raw, "the docs (\x1b]8;;https://example.com/docs") || !strings.Contains(ansi.Strip(raw), "the docs (https://example.com/docs)") {
		t.Fatalf("without OSC 8 support a link reads text (url):\n%q", raw)
	}
	o.Hyperlinks = true
	raw = strings.Join(m.View(f.s, 80, 12, o), "\n")
	if !strings.Contains(raw, "\x1b]8;;https://example.com/docs") || strings.Contains(ansi.Strip(raw), "(https://") {
		t.Fatal("with OSC 8 the url is the link target")
	}
	line := func(o Options) string {
		for _, l := range m.View(f.s, 80, 12, o) {
			if strings.Contains(ansi.Strip(l), "func main") {
				return l
			}
		}
		return ""
	}
	on := line(o)
	o.NoSyntax = true
	off := line(o)
	if on == off || strings.Count(off, "\x1b[") >= strings.Count(on, "\x1b[") {
		t.Fatalf("syntax toggle has no effect:\non:  %q\noff: %q", on, off)
	}
}

func TestRunningTailAndTimeout(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-9 * time.Second)
	f.startTurn("T1", "wait")
	f.call("T1", "c1", "Bash", map[string]any{"command": "sleep 20", "timeout": 30})
	f.toolStarted("T1", "c1", "Bash")
	o := opts()
	// Collapsed, a running command is a group naming it (REND-24).
	scr := screenText(m, f.s, 80, 10, o)
	if !strings.Contains(scr, "Running sleep 20 · 9s") || !strings.Contains(scr, "  ⎿  $ sleep 20 (9s)") {
		t.Fatalf("running group:\n%s", scr)
	}
	o.Detailed = true
	scr = screenText(m, f.s, 80, 10, o)
	if !strings.Contains(scr, "⎿ \u00a0Running… (9s · timeout 30s)") {
		t.Fatalf("tui/21 running row:\n%s", scr)
	}
	for i := 1; i <= 6; i++ {
		f.toolOutput("c1", "tick "+itoa(i)+"\n")
	}
	scr = screenText(m, f.s, 80, 12, o)
	for _, want := range []string{"Running… (9s · timeout 30s)", "tick 1", "tick 6"} {
		if !strings.Contains(scr, want) {
			t.Fatalf("live tail missing %q:\n%s", want, scr)
		}
	}
	o.Detailed = false
	if scr = screenText(m, f.s, 80, 12, o); !strings.Contains(scr, "  ⎿  $ sleep 20 (9s · 6 lines)") || strings.Contains(scr, "tick") {
		t.Fatalf("collapsed, the tail is a line count:\n%s", scr)
	}
	f.result("T1", "c1", "done", false)
	f.toolEnded("T1", "c1", "Bash", false)
	o.Detailed = true
	if scr = screenText(m, f.s, 80, 12, o); !strings.Contains(scr, "⎿ \u00a0(timeout 30s)") {
		t.Fatalf("finished call keeps its timeout row (tui/20):\n%s", scr)
	}
}

func TestExitCodeAndReadLines(t *testing.T) {
	m := New()
	f := newFx(t).withModel(m)
	f.at = t0.Add(-time.Minute)
	f.startTurn("T1", "go")
	f.call("T1", "c1", "Bash", map[string]any{"command": "make fail"})
	f.item("T1", state.ItemToolResult, map[string]any{"call_id": "c1", "output": "boom", "is_error": true, "exit_code": 2})
	f.call("T1", "c2", "Bash", map[string]any{"command": "ls"})
	f.result("T1", "c2", "a.go\tfile\t10\nlonger_name.go\tfile\t2000\n", false)
	o := opts()
	scr := screenText(m, f.s, 80, 20, o)
	if !strings.Contains(scr, "  Listed 1 directory, ran 1 shell command · 1 failed") {
		t.Fatalf("collapsed group:\n%s", scr)
	}
	o.Detailed = true
	scr = screenText(m, f.s, 80, 20, o)
	if !strings.Contains(scr, "⎿ \u00a0Error: Exit code 2") || !strings.Contains(scr, "     boom") {
		t.Fatalf("exit code row (tui/17):\n%s", scr)
	}
	if !strings.Contains(scr, "a.go            file  10") || !strings.Contains(scr, "longer_name.go  file  2000") {
		t.Fatalf("tab-separated output is aligned by display width:\n%s", scr)
	}

	m2 := New()
	g := newFx(t).withModel(m2)
	g.startTurn("T1", "read")
	g.call("T1", "c1", "Read", map[string]any{"path": "calc.py"})
	g.result("T1", "c1", strings.Repeat("line\n", 23), false)
	g.call("T1", "c2", "Bash", map[string]any{"command": "true"}) // joins the group
	o.Detailed = true
	if scr = screenText(m2, g.s, 80, 20, o); !strings.Contains(scr, "⎿ \u00a0Read 23 lines") || strings.Contains(scr, "     line") {
		t.Fatalf("detailed Read shows a line count (tui/12):\n%s", scr)
	}
	o.ShowAll = true
	if scr = screenText(m2, g.s, 80, 40, o); !strings.Contains(scr, "     line") {
		t.Fatalf("show all (ctrl+e) adds the content:\n%s", scr)
	}
}
