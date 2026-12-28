package composer

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ---- helpers ----

func newTest(t *testing.T) *Model {
	t.Helper()
	th, _ := theme.Builtin("dark")
	if th == nil {
		th = theme.Default()
	}
	return New(Options{
		Glyphs:    term.Unicode,
		Theme:     th.WithNoColor(),
		Workspace: "/ws",
		SessionID: "s1",
		Now:       func() time.Time { return time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC) },
	})
}

func key(s string) tea.KeyPressMsg {
	special := map[string]rune{
		"backspace": tea.KeyBackspace, "delete": tea.KeyDelete, "left": tea.KeyLeft,
		"right": tea.KeyRight, "up": tea.KeyUp, "down": tea.KeyDown, "home": tea.KeyHome,
		"end": tea.KeyEnd, "enter": tea.KeyEnter, "tab": tea.KeyTab,
	}
	var mod tea.KeyMod
	for {
		switch {
		case strings.HasPrefix(s, "ctrl+"):
			mod |= tea.ModCtrl
			s = s[5:]
			continue
		case strings.HasPrefix(s, "alt+"):
			mod |= tea.ModAlt
			s = s[4:]
			continue
		}
		break
	}
	if c, ok := special[s]; ok {
		return tea.KeyPressMsg{Code: c, Mod: mod}
	}
	r := []rune(s)[0]
	if mod != 0 {
		return tea.KeyPressMsg{Code: r, Mod: mod}
	}
	return tea.KeyPressMsg{Code: r, Text: s}
}

func typeText(m *Model, s string) {
	for _, g := range graphemes(s) {
		m.HandleKey(tea.KeyPressMsg{Code: []rune(g)[0], Text: g})
	}
}

func graphemes(s string) []string {
	rs := []rune(s)
	b := graphemeBounds(rs)
	var out []string
	for i := 0; i+1 < len(b); i++ {
		out = append(out, string(rs[b[i]:b[i+1]]))
	}
	return out
}

func press(m *Model, keys ...string) Result {
	var r Result
	for _, k := range keys {
		r = m.HandleKey(key(k))
	}
	return r
}

// caret renders the draft with "|" at the caret.
func caret(m *Model) string {
	rs := []rune(m.Value())
	return string(rs[:m.Cursor()]) + "|" + string(rs[m.Cursor():])
}

func commands() []MenuItem {
	return []MenuItem{
		{Name: "help", Description: "Show help and available commands"},
		{Name: "clear", Aliases: []string{"reset", "new"}, Description: "Clear conversation history and free up context"},
		{Name: "compact", ArgHint: "[instructions]", Description: "Clear conversation history but keep a summary in context. Optional: pass summarization instructions"},
		{Name: "config", Description: "Open config panel"},
		{Name: "context", Description: "Visualize current context usage as a colored grid"},
		{Name: "cost", Description: "Show the total cost and duration of the current session"},
		{Name: "model", ArgHint: "[model]", Description: "Set the AI model"},
		{Name: "resume", Description: "Resume a conversation"},
		{Name: "rewind", Description: "Restore the code and/or conversation to a previous point", Unavailable: "needs checkpoints"},
		{Name: "exit", Aliases: []string{"quit"}, Description: "Exit the REPL"},
	}
}

func assertWidths(t *testing.T, lines []string, w int, ctx string) {
	t.Helper()
	for i, l := range lines {
		if got := ansi.StringWidth(l); got > w {
			t.Fatalf("%s: line %d width %d > %d: %q", ctx, i, got, w, l)
		}
	}
}

// ---- editing ----

func TestTypingAndCursorMovement(t *testing.T) {
	tests := []struct {
		name  string
		text  string
		keys  []string
		want  string
		width int // display width of text before caret
	}{
		{"ascii-left", "hello", []string{"left", "left"}, "hel|lo", 3},
		{"ascii-home-end", "hello", []string{"ctrl+a", "right", "ctrl+e", "ctrl+b"}, "hell|o", 4},
		{"cjk", "你好世界", []string{"left"}, "你好世|界", 6},
		{"emoji-zwj", "a👨‍👩‍👧b", []string{"left", "left"}, "a|👨‍👩‍👧b", 1},
		{"flag", "x🇯🇵y", []string{"home", "right", "right"}, "x🇯🇵|y", 3},
		{"combining", "éa", []string{"home", "right"}, "é|a", 1},
		{"skin-tone", "👍🏽!", []string{"left", "left"}, "|👍🏽!", 0},
		{"word-left", "foo bar.baz", []string{"alt+b"}, "foo bar.|baz", 8},
		{"word-left-twice", "foo bar.baz", []string{"alt+b", "alt+b"}, "foo |bar.baz", 4},
		{"word-right", "foo bar", []string{"home", "alt+f"}, "foo| bar", 3},
		{"word-cjk", "日本語 テキスト", []string{"alt+b"}, "日本語 |テキスト", 7},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTest(t)
			typeText(m, tt.text)
			if m.Value() != tt.text {
				t.Fatalf("value %q want %q", m.Value(), tt.text)
			}
			press(m, tt.keys...)
			if got := caret(m); got != tt.want {
				t.Fatalf("caret %q want %q", got, tt.want)
			}
			if got := term.Width(string([]rune(m.Value())[:m.Cursor()])); got != tt.width {
				t.Fatalf("caret column %d want %d", got, tt.width)
			}
		})
	}
}

func TestGraphemeBackspaceDelete(t *testing.T) {
	tests := []struct {
		name, text string
		keys       []string
		want       string
	}{
		{"backspace-ascii", "abc", []string{"backspace"}, "ab|"},
		{"backspace-zwj", "a👨‍👩‍👧", []string{"backspace"}, "a|"},
		{"backspace-flag", "🇯🇵🇫🇷", []string{"backspace"}, "🇯🇵|"},
		{"backspace-combining", "xé", []string{"backspace"}, "x|"},
		{"delete-cjk", "你好", []string{"home", "delete"}, "|好"},
		{"ctrl+d-emoji", "👍🏽x", []string{"home", "ctrl+d"}, "|x"},
		{"backspace-at-start", "ab", []string{"home", "backspace"}, "|ab"},
		{"delete-at-end", "ab", []string{"delete"}, "ab|"},
		{"backspace-newline", "a\nb", []string{"left", "backspace"}, "a|b"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTest(t)
			m.SetValue(tt.text)
			if r := press(m, tt.keys...); !r.Handled {
				t.Fatal("not handled")
			}
			if got := caret(m); got != tt.want {
				t.Fatalf("got %q want %q", got, tt.want)
			}
		})
	}
}

func TestKillsAndYank(t *testing.T) {
	tests := []struct {
		name, text string
		keys       []string
		want       string
		killed     string
	}{
		{"ctrl+w", "git commit -m", []string{"ctrl+w"}, "git commit |", "-m"},
		{"ctrl+w-trailing-space", "foo bar  ", []string{"ctrl+w"}, "foo |", "bar  "},
		{"alt+backspace", "path/to/file", []string{"alt+backspace"}, "path/to/|", "file"},
		{"alt+d", "foo bar baz", []string{"ctrl+a", "alt+f", "alt+d"}, "foo| baz", " bar"},
		{"ctrl+k", "hello world", []string{"ctrl+a", "alt+f", "ctrl+k"}, "hello|", " world"},
		{"ctrl+k-eol-joins", "ab\ncd", []string{"ctrl+a", "up", "ctrl+e", "ctrl+k"}, "ab|cd", "\n"},
		{"ctrl+u", "one\ntwo three", []string{"ctrl+u"}, "one\n|", "two three"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTest(t)
			m.SetValue(tt.text)
			press(m, tt.keys...)
			if got := caret(m); got != tt.want {
				t.Fatalf("got %q want %q", got, tt.want)
			}
			if got := m.KillRing().Top(); got != tt.killed {
				t.Fatalf("killed %q want %q", got, tt.killed)
			}
			press(m, "ctrl+y")
			if m.Value() != tt.text {
				t.Fatalf("yank restored %q want %q", m.Value(), tt.text)
			}
		})
	}
}

func TestCtrlUToast(t *testing.T) {
	m := newTest(t)
	m.SetValue("abc")
	r := press(m, "ctrl+u")
	if !r.Handled || r.Toast == "" || r.ToastFor <= 0 {
		t.Fatalf("want a toast, got %+v", r)
	}
	if r := press(m, "ctrl+u"); r.Toast != "" {
		t.Fatalf("nothing killed, want no toast: %+v", r)
	}
}

func TestKillRingRotate(t *testing.T) {
	k := &KillRing{}
	if k.Top() != "" || k.Rotate() != "" {
		t.Fatal("empty ring")
	}
	k.Push("a")
	k.Push("b")
	k.Push("")
	k.Push("c")
	if k.Len() != 3 || k.Top() != "c" {
		t.Fatalf("len %d top %q", k.Len(), k.Top())
	}
	if got := k.Rotate(); got != "b" {
		t.Fatalf("rotate %q", got)
	}
	if got := k.Rotate(); got != "a" {
		t.Fatalf("rotate %q", got)
	}
	for i := 0; i < 40; i++ {
		k.Push("x")
	}
	if k.Len() != killRingSize {
		t.Fatalf("len %d", k.Len())
	}
}

func TestUndoWordGrouping(t *testing.T) {
	m := newTest(t)
	typeText(m, "hello world")
	if r := m.Do(ActionUndo); !r.Handled {
		t.Fatal("undo unhandled")
	}
	if got := m.Value(); got != "hello " {
		t.Fatalf("after 1 undo %q", got)
	}
	m.Do(ActionUndo)
	if got := m.Value(); got != "hello" {
		t.Fatalf("after 2 undos %q", got)
	}
	m.Do(ActionUndo)
	if got := m.Value(); got != "" {
		t.Fatalf("after 3 undos %q", got)
	}
	m.Do(ActionUndo) // empty stack: no-op
	typeText(m, "abc")
	press(m, "backspace", "backspace")
	m.Do(ActionUndo)
	if got := caret(m); got != "ab|" {
		t.Fatalf("undo backspace %q", got)
	}
	// Moving the caret breaks a typing group.
	m.Clear()
	m.Do(ActionUndo) // undo the clear
	if m.Value() != "ab" {
		t.Fatalf("undo clear %q", m.Value())
	}
	typeText(m, "cd")
	press(m, "left")
	typeText(m, "x")
	m.Do(ActionUndo)
	if got := caret(m); got != "abc|d" {
		t.Fatalf("group break %q", got)
	}
}

func TestNewlineAndBackslashEnter(t *testing.T) {
	m := newTest(t)
	typeText(m, "line1")
	if r := m.Do(ActionNewline); !r.Handled || r.Submit != nil {
		t.Fatalf("newline %+v", r)
	}
	typeText(m, "line2\\")
	r := m.Do(ActionSubmit)
	if r.Submit != nil {
		t.Fatal("backslash-enter submitted")
	}
	typeText(m, "line3")
	if got := m.Value(); got != "line1\nline2\nline3" {
		t.Fatalf("value %q", got)
	}
	// A backslash before the caret but not at line end does submit.
	m.SetValue(`a\b`)
	press(m, "left")
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Text != `a\b` {
		t.Fatalf("want submit, got %+v", r)
	}
}

func TestSubmit(t *testing.T) {
	tests := []struct {
		name, text   string
		queue        bool
		wantText     string
		wantCmd      string
		wantArgs     string
		wantNoSubmit bool
	}{
		{name: "plain", text: "fix the bug", wantText: "fix the bug"},
		{name: "trailing-newlines", text: "hi\n\n", wantText: "hi"},
		{name: "empty", text: "", wantNoSubmit: true},
		{name: "whitespace", text: "  \n ", wantNoSubmit: true},
		{name: "command", text: "/Model gpt-6-luna", wantText: "/Model gpt-6-luna", wantCmd: "model", wantArgs: "gpt-6-luna"},
		{name: "command-multiline-args", text: "/compact\nkeep the plan", wantText: "/compact\nkeep the plan", wantCmd: "compact", wantArgs: "keep the plan"},
		{name: "slash-space-is-text", text: "/ not a command", wantText: "/ not a command"},
		{name: "queued", text: "later", queue: true, wantText: "later"},
		{name: "bidi-stripped", text: "a‮b", wantText: "ab"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTest(t)
			m.SetValue(tt.text)
			m.CloseMenu()
			action := ActionSubmit
			if tt.queue {
				action = ActionQueueSubmit
			}
			r := m.Do(action)
			if !r.Handled {
				t.Fatal("unhandled")
			}
			if tt.wantNoSubmit {
				if r.Submit != nil {
					t.Fatalf("unexpected submit %+v", r.Submit)
				}
				return
			}
			s := r.Submit
			if s == nil {
				t.Fatal("no submit")
			}
			if s.Text != tt.wantText || s.Command != tt.wantCmd || s.Args != tt.wantArgs || s.Queue != tt.queue {
				t.Fatalf("got %+v", *s)
			}
			if !m.Empty() {
				t.Fatalf("draft not cleared: %q", m.Value())
			}
		})
	}
}

func TestSubmitInvisibleToast(t *testing.T) {
	m := newTest(t)
	m.SetValue("x​y")
	r := m.Do(ActionSubmit)
	if r.Submit == nil || r.Submit.Text != "xy" || !strings.Contains(r.Toast, "1 invisible") {
		t.Fatalf("got %+v %+v", r, r.Submit)
	}
}

func TestDoUnknownAndDeferredActions(t *testing.T) {
	m := newTest(t)
	for _, a := range []string{"app:exit", "transcript:toggle", ActionExternalEdit, ActionMenuAccept, ActionMenuNext, ActionMenuPrev, ActionMenuDismiss, ActionVimNormal} {
		if r := m.Do(a); r.Handled {
			t.Fatalf("%s handled", a)
		}
	}
	if r := m.HandleKey(key("enter")); r.Handled {
		t.Fatal("enter must reach the keymap via Do")
	}
	if r := m.HandleKey(key("ctrl+o")); r.Handled {
		t.Fatal("unbound ctrl key handled")
	}
}

func TestInterceptor(t *testing.T) {
	m := newTest(t)
	m.AddInterceptor(func(m *Model, msg tea.KeyPressMsg) (Result, bool) {
		if msg.Text == "!" && m.Empty() {
			return Result{Handled: true, Toast: "shell mode"}, true
		}
		return Result{}, false
	})
	if r := m.HandleKey(key("!")); r.Toast != "shell mode" || !m.Empty() {
		t.Fatalf("interceptor not run: %+v", r)
	}
	typeText(m, "a!")
	if m.Value() != "a!" {
		t.Fatalf("value %q", m.Value())
	}
	m.SetCursor(1)
	m.InsertText("\x1bZ")
	if caret(m) != "aZ|!" {
		t.Fatalf("InsertText %q", caret(m))
	}
}

// ---- history ----

func TestHistoryPersistAndBrowse(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sub", "history.jsonl")
	m := newTest(t)
	m.opts.HistoryPath = path
	m.history = NewHistory(path)

	for _, s := range []string{"first", "second", "first", "third"} {
		m.SetValue(s)
		if r := m.Do(ActionSubmit); r.Submit == nil {
			t.Fatalf("submit %q", s)
		}
	}
	// Persisted as JSONL with workspace and session.
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(data)), "\n")
	if len(lines) != 4 {
		t.Fatalf("%d lines", len(lines))
	}
	// Claude Code's history.jsonl line shape (STORE-02).
	var e struct {
		Display        string         `json:"display"`
		PastedContents map[string]any `json:"pastedContents"`
		Timestamp      int64          `json:"timestamp"`
		Project        string         `json:"project"`
		SessionID      string         `json:"sessionId"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &e); err != nil {
		t.Fatal(err)
	}
	if e.Display != "first" || e.Project != "/ws" || e.SessionID != "s1" || e.Timestamp == 0 || e.PastedContents == nil {
		t.Fatalf("entry %+v", e)
	}

	// A fresh composer (new process) reads it back; another workspace's
	// entries are not walked by Up (side-by-side 2026-12-03 B10; Claude
	// Code keeps history per working directory).
	h := NewHistory(path)
	_ = h.Append(HistoryEntry{Workspace: "/other", Text: "elsewhere"})
	m2 := newTest(t)
	m2.history = NewHistory(path)
	typeText(m2, "draft")
	if pos, total, browsing := m2.HistoryPosition(); browsing || total != 3 || pos != 0 {
		t.Fatalf("position %d/%d %v", pos, total, browsing)
	}
	want := []string{"third", "first", "second"}
	for i, w := range want {
		if r := m2.Do(ActionHistoryPrev); !r.Handled {
			t.Fatalf("prev %d unhandled", i)
		}
		if m2.Value() != w {
			t.Fatalf("prev %d = %q want %q", i, m2.Value(), w)
		}
		pos, total, browsing := m2.HistoryPosition()
		if !browsing || total != 3 || pos != 3-i {
			t.Fatalf("position %d/%d %v at %d", pos, total, browsing, i)
		}
	}
	m2.Do(ActionHistoryPrev) // oldest: stays
	if m2.Value() != "second" {
		t.Fatalf("past oldest %q", m2.Value())
	}
	for range want {
		m2.HandleKey(key("down"))
	}
	if got := caret(m2); got != "|draft" { // Down restores with the caret at the start
		t.Fatalf("draft not restored: %q", got)
	}
	if r := m2.Do(ActionHistoryNext); r.Handled {
		t.Fatal("next past the draft should be unhandled")
	}
}

// Editing a recalled entry keeps browsing (readline style): the edit is
// kept while walking, and Down still brings the draft back.
func TestHistoryEditKeepsBrowsing(t *testing.T) {
	m := newTest(t)
	tick := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	m.opts.Now = func() time.Time { tick = tick.Add(time.Second); return tick }
	for _, s := range []string{"one", "two"} {
		m.SetValue(s)
		m.Do(ActionSubmit)
	}
	typeText(m, "draft")
	m.Do(ActionHistoryPrev)
	typeText(m, "!")
	if _, _, browsing := m.HistoryPosition(); !browsing {
		t.Fatal("editing a recalled entry ended browsing")
	}
	if m.Value() != "two!" {
		t.Fatalf("value %q", m.Value())
	}
	m.Do(ActionHistoryPrev)
	if m.Value() != "one" {
		t.Fatalf("older %q", m.Value())
	}
	m.Do(ActionHistoryNext)
	if m.Value() != "two!" {
		t.Fatalf("edit not kept: %q", m.Value())
	}
	m.Do(ActionHistoryNext)
	if caret(m) != "|draft" {
		t.Fatalf("draft lost: %q", caret(m))
	}
	// Submitting a recalled entry keeps the hidden draft for Up.
	m.Do(ActionHistoryPrev)
	typeText(m, "?")
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Text != "two?" {
		t.Fatalf("submit %+v", r.Submit)
	}
	m.Do(ActionHistoryPrev)
	if m.Value() != "two?" {
		t.Fatalf("newest %q", m.Value())
	}
	m.Do(ActionHistoryPrev)
	if m.Value() != "draft" {
		t.Fatalf("hidden draft not recallable: %q", m.Value())
	}
}

func TestHistoryCorruptLinesSkipped(t *testing.T) {
	path := filepath.Join(t.TempDir(), "h.jsonl")
	content := `{"ts":"2026-01-01T00:00:00Z","workspace":"/ws","text":"good"}
not json
{"text":""}

{"display":"good2","pastedContents":{},"timestamp":1767225600000,"project":"/ws","sessionId":"s"}
{"display":"","pastedContents":{},"timestamp":1767225600000,"project":"/ws"}
`
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	// The first line has the shape versions up to 0.1.27 wrote: it is
	// not read any more (the files are moved and converted by hand).
	h := NewHistory(path)
	if n := len(h.Entries()); n != 1 {
		t.Fatalf("%d entries", n)
	}
	if got := h.Browse("/ws"); len(got) != 1 || got[0] != "good2" {
		t.Fatalf("browse %v", got)
	}
	if got := NewHistory(filepath.Join(t.TempDir(), "missing")).Browse("/ws"); len(got) != 0 {
		t.Fatalf("missing file %v", got)
	}
}

func TestClearThenUpRestores(t *testing.T) {
	m := newTest(t)
	m.SetValue("old")
	m.Do(ActionSubmit)
	typeText(m, "unsent draft")
	m.Clear()
	if !m.Empty() {
		t.Fatal("not cleared")
	}
	m.Do(ActionHistoryPrev)
	if m.Value() != "unsent draft" {
		t.Fatalf("up after clear %q", m.Value())
	}
	m.Do(ActionHistoryPrev)
	if m.Value() != "old" {
		t.Fatalf("second up %q", m.Value())
	}
	if m.KillRing().Top() != "unsent draft" {
		t.Fatal("clear not in kill ring")
	}
}

// ---- paste ----

func TestPasteSmallInline(t *testing.T) {
	m := newTest(t)
	typeText(m, "x")
	r := m.HandlePaste("a\r\nb\rc\td\x1b[31mred\x1b[0m‮!\x07")
	// The bidi override is invisible: removed with a notice (COMP-11).
	if !r.Handled || r.Toast != "removed 1 invisible characters" {
		t.Fatalf("%+v", r)
	}
	if got := m.Value(); got != "xa\nb\nc   dred!" {
		t.Fatalf("%q", got)
	}
}

func TestPasteSanitize(t *testing.T) {
	tests := []struct{ in, want string }{
		{"plain", "plain"},
		{"a\r\nb", "a\nb"},
		{"\x1b]0;title\x07x", "x"},
		{"\tx", "    x"},
		{"ab\tc", "ab  c"},
		{"z​w", "zw"},
		{"👨‍👩", "👨‍👩"},
		{"⁦evil⁩", "evil"},
		{"\u0085junk", "junk"},
	}
	for _, tt := range tests {
		if got := SanitizePaste(tt.in); got != tt.want {
			t.Errorf("SanitizePaste(%q) = %q want %q", tt.in, got, tt.want)
		}
	}
}

func TestPasteCollapseAndExpandOnSubmit(t *testing.T) {
	m := newTest(t)
	typeText(m, "see ")
	big := "l1\nl2\nl3\nl4\nl5"
	r := m.HandlePaste(big)
	if !r.Handled || r.Toast == "" {
		t.Fatalf("%+v", r)
	}
	// Claude Code counts the line breaks (live 2.1.358: twelve lines
	// read "+11 lines") and names none for a single long line.
	if got := m.Value(); got != "see [Pasted text #1 +4 lines]" {
		t.Fatalf("value %q", got)
	}
	long := strings.Repeat("x", PasteMaxChars+1)
	m.HandlePaste(long)
	if got := m.Value(); got != "see [Pasted text #1 +4 lines][Pasted text #2]" {
		t.Fatalf("value %q", got)
	}
	exact := strings.Repeat("y", PasteMaxChars)
	m.HandlePaste(" " + exact[1:])
	if strings.Contains(m.Value(), "#3") {
		t.Fatal("800 chars must not collapse")
	}
	m.SetValue("see [Pasted text #1 +4 lines] and [Pasted text #9 +2 lines]")
	r = m.Do(ActionSubmit)
	if r.Submit == nil || r.Submit.Text != "see "+big+" and [Pasted text #9 +2 lines]" {
		t.Fatalf("submit %+v", r.Submit)
	}
	// Placeholder numbering restarts after a submit.
	m.HandlePaste(big)
	if m.Value() != "[Pasted text #1 +4 lines]" {
		t.Fatalf("after submit %q", m.Value())
	}
}

func TestPasteAgainExpandsInPlace(t *testing.T) {
	m := newTest(t)
	big := "a\nb\nc\nd"
	m.HandlePaste(big)
	typeText(m, "!")
	press(m, "left")
	m.HandlePaste(big)
	if got := caret(m); got != big+"|!" {
		t.Fatalf("got %q", got)
	}
	if m.Expanded() != big+"!" {
		t.Fatalf("expanded %q", m.Expanded())
	}
}

func TestPlaceholderIsAtomic(t *testing.T) {
	m := newTest(t)
	typeText(m, "a")
	m.HandlePaste("1\n2\n3\n4\n5")
	typeText(m, "b")
	press(m, "left", "left")
	if got := caret(m); got != "a|[Pasted text #1 +4 lines]b" {
		t.Fatalf("left over placeholder %q", got)
	}
	press(m, "right")
	if got := caret(m); got != "a[Pasted text #1 +4 lines]|b" {
		t.Fatalf("right over placeholder %q", got)
	}
	press(m, "backspace")
	if got := caret(m); got != "a|b" {
		t.Fatalf("backspace placeholder %q", got)
	}
	m.Do(ActionUndo)
	press(m, "ctrl+w")
	if got := caret(m); got != "a|b" {
		t.Fatalf("ctrl+w placeholder %q", got)
	}
	// Placeholder-looking text the user typed is plain text.
	m2 := newTest(t)
	m2.SetValue("[Pasted text #1 +4 lines]")
	press(m2, "left")
	if got := caret(m2); got != "[Pasted text #1 +4 lines|]" {
		t.Fatalf("typed placeholder %q", got)
	}
}

// ---- disabled / placeholder ----

func TestPlaceholderAndDisabled(t *testing.T) {
	m := newTest(t)
	m.SetPlaceholder(`Try "fix lint errors"`)
	lines, x, y := m.View(40, 5)
	if len(lines) != 1 || ansi.Strip(lines[0]) != `❯ Try "fix lint errors"` || x != 2 || y != 0 {
		t.Fatalf("%q %d %d", lines, x, y)
	}
	lines, _, _ = m.View(12, 5)
	assertWidths(t, lines, 12, "placeholder")
	if !strings.HasSuffix(ansi.Strip(lines[0]), "…") {
		t.Fatalf("placeholder not truncated: %q", lines[0])
	}
	m.SetDisabled("reconnecting…")
	if m.Disabled() == "" {
		t.Fatal("Disabled()")
	}
	lines, x, y = m.View(40, 5)
	if ansi.Strip(lines[0]) != "❯\u00a0reconnecting…" || x != -1 || y != -1 {
		t.Fatalf("%q %d %d", lines, x, y)
	}
	if r := press(m, "a"); !r.Handled || !m.Empty() {
		t.Fatal("typing while disabled")
	}
	if r := m.HandlePaste("x"); !r.Handled || !m.Empty() {
		t.Fatal("paste while disabled")
	}
	if r := m.Do(ActionSubmit); r.Submit != nil {
		t.Fatal("submit while disabled")
	}
	m.SetDisabled("")
	press(m, "a")
	if m.Value() != "a" {
		t.Fatal("re-enable")
	}
}

// ---- slash menu ----

func menuModel(t *testing.T) *Model {
	m := newTest(t)
	m.opts.Commands = commands
	return m
}

func TestMenuFilterNavigateAccept(t *testing.T) {
	m := menuModel(t)
	if m.MenuOpen() {
		t.Fatal("open on empty draft")
	}
	typeText(m, "/c")
	if !m.MenuOpen() {
		t.Fatal("menu closed")
	}
	// Claude Code 2.1.337: the shortest name the query starts comes first.
	if it, _ := m.selectedItem(); it.Name != "cost" {
		t.Fatalf("first %q", it.Name)
	}
	m.Do(ActionMenuNext)
	press(m, "down")
	if it, _ := m.selectedItem(); it.Name != "config" {
		t.Fatalf("after 2 down %q", it.Name)
	}
	press(m, "up")
	if it, _ := m.selectedItem(); it.Name != "clear" {
		t.Fatalf("after up %q", it.Name)
	}
	m.SetValue("/comp")
	if r := m.Do(ActionMenuAccept); !r.Handled {
		t.Fatal("accept unhandled")
	}
	if got := caret(m); got != "/compact |" || m.MenuOpen() {
		t.Fatalf("accepted %q open=%v", got, m.MenuOpen())
	}
	// The argument hint shows after "/compact ".
	lines, x, _ := m.View(60, 3)
	if ansi.Strip(lines[0]) != "❯\u00a0/compact [instructions]" || x != 11 {
		t.Fatalf("hint %q x=%d", lines[0], x)
	}
	// Typing changes the query and resets the selection.
	m.SetValue("/co")
	m.Do(ActionMenuNext)
	typeText(m, "n")
	if it, _ := m.selectedItem(); it.Name != "config" {
		t.Fatalf("reset selection %q", it.Name)
	}
	// An alias match shows "/exit (quit)" and completes the alias.
	m.SetValue("/qu")
	if it, _ := m.selectedItem(); it.Name != "exit" {
		t.Fatalf("alias %q", it.Name)
	}
	if got := stripAll(m.SlashMenuView(60)); len(got) < 2 || !strings.HasPrefix(got[1], "  ❯ /exit (q…") {
		t.Fatalf("alias row %q", got)
	}
	m.Do(ActionMenuAccept)
	if m.Value() != "/quit " {
		t.Fatalf("alias accepted %q", m.Value())
	}
	// Nothing typed: local commands by name; Up wraps to the last.
	m.SetValue("/")
	m.Do(ActionMenuPrev)
	if it, _ := m.selectedItem(); it.Name != "resume" {
		t.Fatalf("wrap %q", it.Name)
	}
	// A fuzzy-only best row is not selected until an arrow moves.
	m.SetValue("/cmpact")
	if _, ok := m.selectedItem(); ok {
		t.Fatal("fuzzy row selected")
	}
	m.Do(ActionMenuNext)
	if it, _ := m.selectedItem(); it.Name != "compact" {
		t.Fatalf("after down %q", it.Name)
	}
}

func TestMenuSubmitSelected(t *testing.T) {
	m := menuModel(t)
	typeText(m, "/he")
	r := m.Do(ActionSubmit)
	if r.Submit == nil || r.Submit.Command != "help" || r.Submit.Text != "/help" {
		t.Fatalf("%+v", r.Submit)
	}
	// A command this daemon cannot run is not listed (Claude Code leaves
	// out the commands it turned off); typed in full it is submitted and
	// the app says why it cannot run.
	typeText(m, "/rewind")
	if m.MenuOpen() && len(m.rowsFor(m.activeToken())) > 0 {
		if it, ok := m.selectedItem(); ok && it.Name == "rewind" {
			t.Fatal("unavailable command listed")
		}
	}
	if r = m.Do(ActionSubmit); r.Submit == nil || r.Submit.Command != "rewind" {
		t.Fatalf("unavailable: %+v", r.Submit)
	}
	// Unknown commands submit as typed (the app answers "did you mean").
	m.SetValue("/zzz")
	r = m.Do(ActionSubmit)
	if r.Submit == nil || r.Submit.Command != "zzz" {
		t.Fatalf("unknown %+v", r.Submit)
	}
}

func TestCloseMenuReopensOnEdit(t *testing.T) {
	m := menuModel(t)
	typeText(m, "/mo")
	m.CloseMenu()
	if m.MenuOpen() || m.MenuView(80, 5) != nil {
		t.Fatal("still open")
	}
	if m.Value() != "/mo" {
		t.Fatal("text lost")
	}
	// Up/Down go to history (none) while dismissed.
	if r := m.Do(ActionHistoryPrev); r.Handled {
		t.Fatal("history with no entries")
	}
	typeText(m, "d")
	if !m.MenuOpen() {
		t.Fatal("not reopened")
	}
	typeText(m, " ")
	if m.MenuOpen() {
		t.Fatal("open after space")
	}
	m.SetValue("/model x")
	press(m, "home")
	if m.MenuOpen() {
		t.Fatal("open with arguments")
	}
}

func TestMenuView(t *testing.T) {
	m := menuModel(t)
	typeText(m, "/c")
	for _, w := range []int{12, 40, 60, 80, 120} {
		got := m.SlashMenuView(w)
		assertWidths(t, got, w, "menu")
		if len(got) < 2 || len(got) > 6 || got[0] != "" {
			t.Fatalf("w=%d rows %q", w, got)
		}
	}
	// 120 columns: a blank row, then the rows; the name column is the
	// longest name + 6 ("context" → 13).
	m.SetValue("/comp")
	got := stripAll(m.SlashMenuView(120))
	want := []string{"", "  ❯ /compact   Clear conversation history but keep a summary in context. Optional: pass summarization instructions"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("120:\n%s", strings.Join(got, "\n"))
	}
	// 40 columns: every long description wraps once; five rows at most.
	m.SetValue("/c")
	m.Do(ActionMenuNext) // select clear (index 1)
	got = stripAll(m.SlashMenuView(40))
	want = []string{
		"",
		"    /cost      Show the total cost and",
		"               duration of the curren…",
		"  ❯ /clear     Clear conversation",
		"               history and free up co…",
		"    /config    Open config panel",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("40:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// Scrolls to keep the selection visible, two rows above it.
	for i := 0; i < 3; i++ {
		m.Do(ActionMenuNext)
	}
	got = stripAll(m.SlashMenuView(40))
	if !strings.Contains(strings.Join(got, "\n"), "❯ /context") {
		t.Fatalf("selection not visible:\n%s", strings.Join(got, "\n"))
	}
	// No match.
	m.SetValue("/xyz")
	got = stripAll(m.SlashMenuView(60))
	if len(got) != 2 || got[1] != `  No commands match "/xyz"` {
		t.Fatalf("no match %q", got)
	}
	// ASCII glyphs.
	m.SetValue("/c")
	m.SetGlyphs(term.ASCIIGlyphs)
	if got := stripAll(m.SlashMenuView(60)); !strings.HasPrefix(got[1], "  > /cost") {
		t.Fatalf("ascii %q", got[1])
	}
}

func stripAll(ls []string) []string {
	out := make([]string, len(ls))
	for i, l := range ls {
		out[i] = ansi.Strip(l)
	}
	return out
}

func TestSuggest(t *testing.T) {
	items := commands()
	tests := map[string]string{
		"/hlep":   "help",
		"modle":   "model",
		"/comp":   "compact",
		"/qiut":   "exit",
		"/resme":  "resume",
		"/zzzzzz": "",
		"":        "",
	}
	for in, want := range tests {
		if got := Suggest(in, items); got != want {
			t.Errorf("Suggest(%q) = %q want %q", in, got, want)
		}
	}
}

// ---- view ----

var viewSamples = []string{
	"",
	"short",
	"The quick brown fox jumps over the lazy dog and keeps running far beyond the edge of the terminal window",
	"line one\nline two\n\nline four",
	"你好世界你好世界你好世界你好世界你好世界你好世界你好世界你好世界",
	"emoji 👨‍👩‍👧 family 🇯🇵 flags 👍🏽 thumbs and more 👨‍👩‍👧👨‍👩‍👧👨‍👩‍👧👨‍👩‍👧👨‍👩‍👧",
	"averyveryveryveryveryverylongwordwithoutanyspacesatallthatmustbreakatgraphemes",
	"trailing spaces      ",
	"mixed 日本語 text with ｆｕｌｌｗｉｄｔｈ letters and é combining marks",
}

func TestViewWidthsBounded(t *testing.T) {
	for _, s := range viewSamples {
		for w := 1; w <= 130; w++ {
			for _, cur := range []int{0, len([]rune(s)) / 2, len([]rune(s))} {
				m := newTest(t)
				m.SetValue(s)
				m.SetCursor(cur)
				for _, maxH := range []int{1, 40} {
					lines, x, y := m.View(w, maxH)
					assertWidths(t, lines, w, "view")
					if len(lines) > maxH || len(lines) == 0 {
						t.Fatalf("w=%d maxH=%d got %d lines", w, maxH, len(lines))
					}
					if h := m.Height(w, maxH); h != len(lines) {
						t.Fatalf("Height %d != %d lines (w=%d %q)", h, len(lines), w, s)
					}
					if w >= 3 && (x < 0 || x >= w || y < 0 || y >= len(lines)) {
						t.Fatalf("cursor (%d,%d) outside %dx%d for %q", x, y, w, len(lines), s)
					}
				}
			}
		}
	}
}

func TestViewCursorCoordinates(t *testing.T) {
	tests := []struct {
		name   string
		text   string
		cur    int // rune index; -1 = end
		w      int
		lines  []string
		cx, cy int
	}{
		{"empty-40", "", -1, 40, []string{"❯\u00a0"}, 2, 0},
		{"ascii-40", "hello", -1, 40, []string{"❯\u00a0hello"}, 7, 0},
		{"ascii-mid-120", "hello", 2, 120, []string{"❯\u00a0hello"}, 4, 0},
		{"cjk-40", "你好", -1, 40, []string{"❯\u00a0你好"}, 6, 0},
		{"emoji-120", "a👨‍👩‍👧b", 1 + len([]rune("👨‍👩‍👧")), 120, []string{"❯\u00a0a👨‍👩‍👧b"}, 5, 0},
		{"multiline-40", "ab\ncd", -1, 40, []string{"❯\u00a0ab", "  cd"}, 4, 1},
		{"multiline-start-of-2nd", "ab\ncd", 3, 40, []string{"❯\u00a0ab", "  cd"}, 2, 1},
		{"empty-last-line", "ab\n", -1, 40, []string{"❯\u00a0ab", "  "}, 2, 1},
		{
			"wrap-words-40",
			"The quick brown fox jumps over the lazy dog again",
			-1, 40,
			[]string{"❯\u00a0The quick brown fox jumps over the ", "  lazy dog again"},
			16, 1,
		},
		{
			"wrap-cjk-40",
			strings.Repeat("你", 20),
			-1, 40,
			[]string{"❯\u00a0" + strings.Repeat("你", 18), "  你你"},
			6, 1,
		},
		{
			"exact-fill-40", // 36 columns fill the row: the caret stands in the margin
			strings.Repeat("x", 36),
			-1, 40,
			[]string{"❯\u00a0" + strings.Repeat("x", 36)},
			38, 0,
		},
		{
			"exact-fill-caret-before-last-40",
			strings.Repeat("x", 36),
			35, 40,
			[]string{"❯\u00a0" + strings.Repeat("x", 36)},
			37, 0,
		},
		{
			"wrap-120",
			strings.Repeat("word ", 30),
			-1, 120,
			[]string{"❯\u00a0" + strings.TrimSpace(strings.Repeat("word ", 23)) + " ", "  " + strings.Repeat("word ", 7)},
			37, 1,
		},
		{
			// Claude Code 2.1.341 at 100 columns (capture 74 and the h96/h97
			// probe): 96 columns fit, the caret after them at column 98.
			"fill-96-at-100",
			strings.Repeat("x", 96),
			-1, 100,
			[]string{"❯\u00a0" + strings.Repeat("x", 96)},
			98, 0,
		},
		{
			"wrap-97-at-100",
			strings.Repeat("x", 97),
			-1, 100,
			[]string{"❯\u00a0" + strings.Repeat("x", 96), "  x"},
			3, 1,
		},
		{
			"hanging-space-40",
			strings.Repeat("y", 36) + " z",
			-1, 40,
			[]string{"❯\u00a0" + strings.Repeat("y", 36), "  z"},
			3, 1,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newTest(t)
			m.SetValue(tt.text)
			if tt.cur >= 0 {
				m.SetCursor(tt.cur)
			}
			lines, x, y := m.View(tt.w, 10)
			got := stripAll(lines)
			if strings.Join(got, "\n") != strings.Join(tt.lines, "\n") {
				t.Fatalf("lines:\n%q\nwant:\n%q", got, tt.lines)
			}
			if x != tt.cx || y != tt.cy {
				t.Fatalf("cursor (%d,%d) want (%d,%d)", x, y, tt.cx, tt.cy)
			}
			assertWidths(t, lines, tt.w, tt.name)
		})
	}
}

func TestViewScrollKeepsCaretVisible(t *testing.T) {
	m := newTest(t)
	var parts []string
	for i := 0; i < 10; i++ {
		parts = append(parts, "line"+string(rune('0'+i)))
	}
	m.SetValue(strings.Join(parts, "\n"))
	lines, _, y := m.View(40, 3)
	if got := stripAll(lines); got[0] != "  line7" || got[2] != "  line9" || y != 2 {
		t.Fatalf("bottom: %q y=%d", got, y)
	}
	m.SetCursor(0)
	lines, x, y := m.View(40, 3)
	if got := stripAll(lines); got[0] != "❯\u00a0line0" || x != 2 || y != 0 {
		t.Fatalf("top: %q (%d,%d)", got, x, y)
	}
	// Moving down one line inside the window does not scroll.
	press(m, "down")
	lines, _, y = m.View(40, 3)
	if got := stripAll(lines); got[0] != "❯\u00a0line0" || y != 1 {
		t.Fatalf("no scroll: %q y=%d", got, y)
	}
	if m.Height(40, 3) != 3 || m.Height(40, 0) != 0 {
		t.Fatal("Height bound")
	}
}

func TestVisualUpDown(t *testing.T) {
	m := newTest(t)
	m.SetValue("prev")
	m.Do(ActionSubmit)
	text := strings.Repeat("abcd ", 12) // wraps at 20 columns
	m.SetValue(text)
	m.View(22, 10) // lays out at 20 text columns
	press(m, "home")
	press(m, "right", "right")
	press(m, "down")
	lines, x, y := m.View(22, 10)
	_ = lines
	if y != 1 || x != 4 {
		t.Fatalf("down to row 1: (%d,%d)", x, y)
	}
	press(m, "up")
	if _, x, y := m.View(22, 10); y != 0 || x != 4 {
		t.Fatalf("up to row 0: (%d,%d)", x, y)
	}
	// Up on the first row goes to history; Down comes back.
	press(m, "up")
	if m.Value() != "prev" {
		t.Fatalf("history %q", m.Value())
	}
	press(m, "down")
	if m.Value() != text {
		t.Fatalf("restored %q", m.Value())
	}
	// Multiline logical lines keep the display column (CJK).
	m.SetValue("你好世界\nabcdefgh")
	m.View(40, 10)
	press(m, "up")
	if got := caret(m); got != "你好世界|\nabcdefgh" {
		t.Fatalf("up into cjk: %q", got)
	}
	m.SetCursor(len([]rune("你好世界\nabc")))
	press(m, "up")
	if got := caret(m); got != "你|好世界\nabcdefgh" {
		t.Fatalf("snap to grapheme col: %q", got)
	}
}

func TestSetThemeAndSession(t *testing.T) {
	m := newTest(t)
	m.SetTheme(nil)
	m.SetGlyphs(nil)
	m.SetTheme(theme.Default())
	m.SetSession("s2")
	m.SetValue("x")
	m.Do(ActionSubmit)
	if e := m.History().Entries(); len(e) != 1 || e[0].SessionID != "s2" {
		t.Fatalf("%+v", e)
	}
	// Colours render without breaking width accounting.
	m.SetValue("hello")
	lines, _, _ := m.View(10, 2)
	if ansi.StringWidth(lines[0]) != 7 {
		t.Fatalf("%q", lines[0])
	}
}

// STORE-02: a prompt with a collapsed paste is kept as typed, the paste
// beside it (a long one in paste-cache/), and Up brings the whole text
// back in a new process.
func TestHistoryKeepsPastesLikeClaudeCode(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "history.jsonl")
	m := newTest(t)
	m.opts.HistoryPath = path
	m.history = NewHistory(path)
	long := strings.Repeat("lorem ipsum dolor\n", 200)
	m.HandlePaste(long)
	typeText(m, " explain")
	r := m.Do(ActionSubmit)
	if r.Submit == nil || !strings.Contains(r.Submit.Text, "lorem ipsum") {
		t.Fatalf("submit %+v", r.Submit)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Display        string `json:"display"`
		PastedContents map[string]struct {
			ID          int    `json:"id"`
			Type        string `json:"type"`
			Content     string `json:"content"`
			ContentHash string `json:"contentHash"`
		} `json:"pastedContents"`
	}
	if err := json.Unmarshal(data, &rec); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rec.Display, "[Pasted text #1 +") || !strings.HasSuffix(rec.Display, " explain") {
		t.Fatalf("display %q", rec.Display)
	}
	pc := rec.PastedContents["1"]
	if pc.ID != 1 || pc.Type != "text" || pc.Content != "" || pc.ContentHash == "" {
		t.Fatalf("pasted %+v", pc)
	}
	cached, err := os.ReadFile(filepath.Join(dir, "paste-cache", pc.ContentHash+".txt"))
	if err != nil || !strings.HasPrefix(string(cached), "lorem ipsum dolor") {
		t.Fatalf("paste cache: %v", err)
	}
	if fi, _ := os.Stat(filepath.Join(dir, "paste-cache", pc.ContentHash+".txt")); fi.Mode().Perm() != 0o600 {
		t.Fatalf("paste mode %v", fi.Mode())
	}
	got := NewHistory(path).Browse("/ws")
	if len(got) != 1 || got[0] != r.Submit.Text {
		t.Fatalf("recalled %d entries; first %.40q", len(got), got)
	}
}

// PROMPT-26: a prompt's parts mark its pastes, collapsed or left as text
// (at least ccprompt.PasteMinChars), as Claude Code's composer tags them.
func TestSubmissionPasteParts(t *testing.T) {
	m := newTest(t)
	typeText(m, "fix ")
	m.HandlePaste("l1\nl2\nl3\nl4")
	typeText(m, " and ")
	m.HandlePaste("an inline paste of some length")
	typeText(m, " ok")
	m.HandlePaste("short")
	r := m.Do(ActionSubmit)
	if r.Submit == nil {
		t.Fatal("no submission")
	}
	var got []string
	for _, p := range r.Submit.Parts {
		mark := "T:"
		if p.Paste {
			mark = "P:"
		}
		got = append(got, mark+p.Text)
	}
	want := []string{"T:fix ", "P:l1\nl2\nl3\nl4", "T: and ", "P:an inline paste of some length", "T: okshort"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("parts %q", got)
	}
	// A slash command has no parts.
	m.SetValue("/help")
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Parts != nil {
		t.Fatalf("command %+v", r.Submit)
	}
}

// Claude Code 2.1.339 always edits words as Bash (readline) does
// (keybindingFlavor is a deprecated no-op): an ASCII word is letters and
// digits, so "_" separates words; Ctrl+W stays whitespace-delimited. The
// "ctrl+y to paste deleted text" hint follows a Ctrl+U kill of three
// characters or more.
func TestReadlineWords(t *testing.T) {
	m := newTest(t)
	typeText(m, "run foo_bar.baz")
	press(m, "alt+b")
	if got := caret(m); got != "run foo_bar.|baz" {
		t.Fatalf("alt+b: %q", got)
	}
	press(m, "alt+b")
	if got := caret(m); got != "run foo_|bar.baz" {
		t.Fatalf("alt+b twice: %q", got)
	}
	press(m, "alt+f")
	if got := caret(m); got != "run foo_bar|.baz" {
		t.Fatalf("alt+f: %q", got)
	}
	press(m, "end", "alt+backspace")
	if got := caret(m); got != "run foo_bar.|" {
		t.Fatalf("alt+backspace: %q", got)
	}
	press(m, "ctrl+w")
	if got := caret(m); got != "run |" {
		t.Fatalf("ctrl+w: %q", got)
	}
	if r := press(m, "ctrl+u"); r.Toast != "ctrl+y to paste deleted text" {
		t.Fatalf("ctrl+u of 4 runes: toast %q", r.Toast)
	}
	typeText(m, "ab")
	if r := press(m, "ctrl+u"); r.Toast != "" || m.Value() != "" {
		t.Fatalf("ctrl+u of 2 runes: toast %q value %q", r.Toast, m.Value())
	}
}

// CMD-113: "❯" is the terminal's default colour while no turn runs
// (SetPromptLit) and dim otherwise (Claude Code 2.1.341, live).
func TestPromptGlyphColour(t *testing.T) {
	m := newTest(t)
	th, _ := theme.Builtin("dark")
	m.SetTheme(th)
	dim := th.Render(theme.Subtle, "❯")
	lines, _, _ := m.View(80, 3)
	if !strings.HasPrefix(lines[0], dim) {
		t.Fatalf("not lit: %q", lines[0])
	}
	m.SetPromptLit(true)
	lines, _, _ = m.View(80, 3)
	if strings.HasPrefix(lines[0], dim) || !strings.HasPrefix(lines[0], th.Render(theme.Text, "❯")) {
		t.Fatalf("lit: %q", lines[0])
	}
}

// TestPlainPromptGapAsAgentsView: the main prompt writes a no-break space
// after "❯" (Claude Code 2.1.351); the agents view inputs a plain space.
func TestPlainPromptGapAsAgentsView(t *testing.T) {
	for _, tc := range []struct {
		plain bool
		want  string
	}{{false, "❯ hi"}, {true, "❯ hi"}} {
		m := New(Options{PlainPromptGap: tc.plain})
		m.SetValue("hi")
		lines, _, _ := m.View(40, 5)
		if got := ansi.Strip(lines[0]); !strings.HasPrefix(got, tc.want) {
			t.Errorf("plain=%v: row %q, want prefix %q", tc.plain, got, tc.want)
		}
	}
}

// Alt+Left and Alt+Right move by word, as Alt+B and Alt+F do (Claude
// Code 2.1.358, live).
func TestAltArrowsMoveByWord(t *testing.T) {
	m := newTest(t)
	typeText(m, "one two three")
	press(m, "alt+left")
	if got := caret(m); got != "one two |three" {
		t.Fatalf("alt+left %q", got)
	}
	press(m, "alt+left", "alt+right")
	if got := caret(m); got != "one two| three" {
		t.Fatalf("alt+right %q", got)
	}
}
