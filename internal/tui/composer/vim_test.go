package composer

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// vimModel is a composer in vim mode with text typed in INSERT and Esc
// pressed (NORMAL, caret on the last character).
func vimModel(t *testing.T, text string) *Model {
	t.Helper()
	m := newTest(t)
	m.SetVim(true, map[string]string{"jj": "esc"})
	m.SetValue(text)
	m.Do(ActionVimNormal)
	return m
}

// vim feeds NORMAL/VISUAL keys (each grapheme a key; "<esc>" is Esc).
func vim(m *Model, keys string) {
	for _, part := range strings.SplitAfter(keys, ">") {
		pre, special, _ := strings.Cut(part, "<")
		typeText(m, pre)
		if special != "" {
			switch k := strings.TrimSuffix(special, ">"); k {
			case "esc":
				m.Do(ActionVimNormal)
			default:
				press(m, k)
			}
		}
	}
}

// COMP-27's minimum set: 0 dw u v e x i A, plus the jj remap.
func TestVimRequiredCommands(t *testing.T) {
	m := vimModel(t, "foo bar baz")
	if m.VimMode() != "normal" || caret(m) != "foo bar ba|z" {
		t.Fatalf("after esc: %s %q", m.VimMode(), caret(m))
	}
	vim(m, "0")
	if caret(m) != "|foo bar baz" {
		t.Fatalf("0: %q", caret(m))
	}
	vim(m, "dw")
	if caret(m) != "|bar baz" {
		t.Fatalf("dw: %q", caret(m))
	}
	vim(m, "u")
	if m.Value() != "foo bar baz" {
		t.Fatalf("u: %q", m.Value())
	}
	vim(m, "0e")
	if caret(m) != "fo|o bar baz" {
		t.Fatalf("e: %q", caret(m))
	}
	vim(m, "x")
	if caret(m) != "fo| bar baz" {
		t.Fatalf("x: %q", caret(m))
	}
	vim(m, "ve")
	if m.VimMode() != "visual" || m.RuleLabel() != "-- VISUAL --" {
		t.Fatalf("v: %s", m.VimMode())
	}
	vim(m, "d")
	if m.Value() != "fo baz" || m.VimMode() != "normal" {
		t.Fatalf("visual d: %q", m.Value())
	}
	vim(m, "A")
	if m.VimMode() != "insert" || m.Cursor() != len([]rune(m.Value())) {
		t.Fatalf("A: %s %q", m.VimMode(), caret(m))
	}
	typeText(m, "!jj") // jj leaves INSERT and is not inserted
	if m.VimMode() != "normal" || !strings.HasSuffix(m.Value(), "!") || strings.Contains(m.Value(), "j") {
		t.Fatalf("jj: %s %q", m.VimMode(), m.Value())
	}
	vim(m, "0i")
	typeText(m, ">")
	if !strings.HasPrefix(m.Value(), ">") || m.VimMode() != "insert" {
		t.Fatalf("i: %q", m.Value())
	}
}

func TestVimOperatorsAndObjects(t *testing.T) {
	cases := []struct{ text, keys, want string }{
		{"one two three", "0w2dw", "one| "},
		{"one two three", "0wcwTWO<esc>", "one TW|O three"},
		{"say \"hello world\" now", "0fhdi\"", "say \"|\" now"},
		{"call(a, b) end", "0f(ldi(", "call(|) end"},
		{"call(a, b) end", "0f(lda(", "call| end"},
		{"alpha beta", "0wciwBETA<esc>", "alpha BET|A"},
		{"abc", "0~~", "AB|c"},
		{"abcdef", "0feD", "abc|d"},
		{"line one\nline two", "ggddp", "line two\n|line one"},
		{"x y z", "0dwP", "x| y z"},
		{"aaa", "0rb", "|baa"},
		{"one\ntwo", "ggJ", "one| two"},
		{"a b c d", "0dw..", "|d"},
		{"hello", "0yl$p", "hello|h"},
	}
	for _, c := range cases {
		m := vimModel(t, c.text)
		vim(m, c.keys)
		if got := caret(m); got != c.want {
			t.Errorf("%q + %q = %q, want %q", c.text, c.keys, got, c.want)
		}
	}
}

func TestVimNormalNeverTypesAndPassesKeys(t *testing.T) {
	m := vimModel(t, "abc")
	vim(m, "q") // not a command: nothing happens, nothing is typed
	if m.Value() != "abc" {
		t.Fatalf("q typed: %q", m.Value())
	}
	// Up/Down in NORMAL still walk history (composer keys).
	m.SetValue("")
	_ = m.history.Append(HistoryEntry{Workspace: "/ws", Text: "older"})
	press(m, "up")
	if m.Value() != "older" {
		t.Fatalf("up in NORMAL = %q", m.Value())
	}
	// Redo is ctrl+r in NORMAL (the keymap sends composer:redo).
	m.SetVim(false, nil)
	m.SetValue("")
	if m.VimEnabled() || m.RuleLabel() != "" {
		t.Fatal("SetVim(false) kept vim mode")
	}
}

func TestVimVisualHighlightAndLabel(t *testing.T) {
	m := vimModel(t, "abcdef")
	vim(m, "0vl")
	lines, _, _ := m.View(40, 3)
	if !strings.Contains(lines[0], "ab") || ansi.Strip(lines[0]) != "❯\u00a0abcdef" {
		t.Fatalf("visual line %q", ansi.Strip(lines[0]))
	}
	marks := m.marks()
	if len(marks) != 1 || marks[0].start != 0 || marks[0].end != 2 {
		t.Fatalf("visual marks %+v", marks)
	}
	vim(m, "<esc>V")
	if m.RuleLabel() != "-- VISUAL LINE --" {
		t.Fatalf("V label %q", m.RuleLabel())
	}
}
