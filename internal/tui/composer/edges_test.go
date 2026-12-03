package composer

import (
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
)

// The tests below follow the decision table of
// docs/cc-parity/research/composer-keys.md (rows U*, D*, V*); the rows
// about queued messages are tested in internal/tui/app.

// histModel is a composer with the prompts "one" and "two\nlines" in its
// history (oldest first).
func histModel(t *testing.T) *Model {
	t.Helper()
	m := newTest(t)
	tick := time.Date(2026, 12, 2, 10, 0, 0, 0, time.UTC)
	m.opts.Now = func() time.Time { tick = tick.Add(time.Second); return tick }
	for _, s := range []string{"one", "two\nlines"} {
		m.SetValue(s)
		m.Do(ActionSubmit)
	}
	return m
}

// U1 / D1: an open menu owns Up and Down.
func TestRowU1D1MenuOwnsArrows(t *testing.T) {
	m := histModel(t)
	m.AddMenuSource(commands)
	typeText(m, "/")
	if !m.MenuOpen() {
		t.Fatal("menu not open")
	}
	if m.UpEdge(key("up"), "") || m.DownEdge(key("down"), "") {
		t.Fatal("an open menu must own the arrows")
	}
	press(m, "down", "up")
	if m.Value() != "/" || m.Browsing() {
		t.Fatalf("arrows left the menu: %q browsing=%v", m.Value(), m.Browsing())
	}
}

// U2 / D2: in a multi-line draft Up and Down move the caret between rows
// (first, middle and last line) and leave the draft only at its edges.
func TestRowU2D2CaretMovesInsideDraft(t *testing.T) {
	m := histModel(t)
	m.SetValue("aaa\nbbb\nccc")
	if m.UpEdge(key("up"), "") || !m.DownEdge(key("down"), "") || !m.OnLastRow() {
		t.Fatal("caret on the last line: only Down is at the edge")
	}
	press(m, "up")
	if caret(m) != "aaa\nbbb|\nccc" || m.Browsing() {
		t.Fatalf("up from the last line: %q", caret(m))
	}
	if m.UpEdge(key("up"), "") || m.DownEdge(key("down"), "") {
		t.Fatal("caret on the middle line: no edge")
	}
	press(m, "up")
	if caret(m) != "aaa|\nbbb\nccc" || m.Browsing() {
		t.Fatalf("up from the middle line: %q", caret(m))
	}
	if !m.UpEdge(key("up"), "") || !m.UpEdge(key("ctrl+p"), ActionHistoryPrev) || m.DownEdge(key("down"), "") || !m.OnFirstRow() {
		t.Fatal("caret on the first line: only Up is at the edge")
	}
	press(m, "down", "down")
	if caret(m) != "aaa\nbbb\nccc|" || m.Browsing() {
		t.Fatalf("down to the last line: %q", caret(m))
	}
}

// U2 with wrapping: visual rows count, not only logical lines.
func TestRowU2WrappedRows(t *testing.T) {
	m := newTest(t)
	m.SetValue("aaaa bbbb cccc")
	m.lastAvail = 5
	if m.OnFirstRow() || m.UpEdge(key("up"), "") {
		t.Fatal("caret on the last wrapped row is not on the first row")
	}
	press(m, "up", "up")
	if !m.OnFirstRow() || !m.UpEdge(key("up"), "") || m.Value() != "aaaa bbbb cccc" {
		t.Fatalf("caret did not reach the first wrapped row: %q", caret(m))
	}
}

// U8: Up on the first row walks history with the caret at the end of
// each entry, saves the draft, and stays on the oldest entry.
func TestRowU8HistoryUp(t *testing.T) {
	m := histModel(t)
	typeText(m, "draft")
	press(m, "up")
	if caret(m) != "two\nlines|" {
		t.Fatalf("newest entry: %q", caret(m))
	}
	if pos, total, browsing := m.HistoryPosition(); !browsing || pos != 2 || total != 2 || m.RuleTitle() != "History 2/2" {
		t.Fatalf("position %d/%d %v title %q", pos, total, browsing, m.RuleTitle())
	}
	press(m, "up") // inside the two-line entry first
	if caret(m) != "two|\nlines" {
		t.Fatalf("caret inside the entry: %q", caret(m))
	}
	press(m, "up")
	if caret(m) != "one|" || m.RuleTitle() != "History 1/2" {
		t.Fatalf("older entry: %q %q", caret(m), m.RuleTitle())
	}
	press(m, "up")
	if caret(m) != "one|" {
		t.Fatalf("past the oldest entry: %q", caret(m))
	}
}

// D4: Down on the last row walks back with the caret at the start of
// each entry, and from the newest entry restores the draft.
func TestRowD4HistoryDownAndDraftRestore(t *testing.T) {
	m := histModel(t)
	typeText(m, "my draft")
	press(m, "up", "up", "up") // "one"
	press(m, "down")
	if caret(m) != "|two\nlines" {
		t.Fatalf("newer entry: %q", caret(m))
	}
	press(m, "down") // inside the entry
	if caret(m) != "two\n|lines" || !m.Browsing() {
		t.Fatalf("caret inside the entry: %q", caret(m))
	}
	press(m, "down")
	if caret(m) != "|my draft" || m.Browsing() {
		t.Fatalf("draft not restored: %q browsing=%v", caret(m), m.Browsing())
	}
	if m.RuleTitle() != "" {
		t.Fatalf("rule title after the walk: %q", m.RuleTitle())
	}
	// D6: nothing further down.
	if r := press(m, "down"); r.Handled || m.Value() != "my draft" {
		t.Fatalf("down past the draft: handled=%v %q", r.Handled, m.Value())
	}
}

// U3: the newest cleared draft is pending until Up restores it; a
// submit or a new value retires it.
func TestRowU3ClearedDraftFirst(t *testing.T) {
	m := histModel(t)
	typeText(m, "oops")
	m.Clear()
	if !m.ClearedDraftPending() {
		t.Fatal("cleared draft not pending")
	}
	press(m, "up")
	if caret(m) != "oops|" || m.ClearedDraftPending() {
		t.Fatalf("cleared draft not restored: %q", caret(m))
	}
	press(m, "down")
	if m.Value() != "" || m.ClearedDraftPending() {
		t.Fatalf("after walking back down: %q pending=%v", m.Value(), m.ClearedDraftPending())
	}
	typeText(m, "again")
	m.Clear()
	typeText(m, "x")
	if m.ClearedDraftPending() {
		t.Fatal("pending only on an empty composer")
	}
	m.Do(ActionSubmit)
	if m.ClearedDraftPending() {
		t.Fatal("a submit retires the pending cleared draft")
	}
	m.SetValue("")
	m.Clear() // nothing to clear
	if m.ClearedDraftPending() {
		t.Fatal("clearing an empty composer holds nothing")
	}
}

// The edge predicates are false while the history search or a disabled
// composer owns the keys.
func TestEdgesNeedFreeArrows(t *testing.T) {
	m := histModel(t)
	m.SetDisabled("observer")
	if m.UpEdge(key("up"), "") || m.DownEdge(key("down"), "") {
		t.Fatal("disabled composer")
	}
	m.SetDisabled("")
	m.Do(ActionSearch)
	if !m.Searching() || m.UpEdge(key("up"), "") || m.DownEdge(key("down"), "") {
		t.Fatal("history search owns the arrows")
	}
}

// V1 / V3: vim NORMAL `k` on the first logical line is Up (history);
// elsewhere, or with a count, it is the motion.
func TestRowV1VimKAtTop(t *testing.T) {
	m := histModel(t)
	m.SetVim(true, nil)
	m.SetValue("aaa\nbbb")
	m.Do(ActionVimNormal)
	if m.UpEdge(key("k"), "") {
		t.Fatal("k on the last line is a motion")
	}
	vim(m, "k")
	if caret(m) != "aa|a\nbbb" || m.Browsing() {
		t.Fatalf("k motion: %q", caret(m))
	}
	if !m.UpEdge(key("k"), "") {
		t.Fatal("k on the first line is the Up edge")
	}
	vim(m, "2")
	if m.UpEdge(key("k"), "") {
		t.Fatal("a pending count keeps k a motion")
	}
	vim(m, "k") // 2k on the first line: nowhere to go
	if m.Browsing() || m.Value() != "aaa\nbbb" {
		t.Fatalf("2k walked history: %q", m.Value())
	}
	vim(m, "k")
	if m.Value() != "two\nlines" || !m.Browsing() || m.VimMode() != "normal" {
		t.Fatalf("k at the top: %q browsing=%v mode=%s", m.Value(), m.Browsing(), m.VimMode())
	}
	if caret(m) != "two\nline|s" {
		t.Fatalf("NORMAL caret after recall: %q", caret(m))
	}
}

// V2: vim NORMAL `j` on the last logical line is Down: the newer history
// entry, the draft, then whatever takes Down past the end (the footer).
func TestRowV2VimJAtBottom(t *testing.T) {
	m := histModel(t)
	past := 0
	m.AddInterceptor(func(_ *Model, msg tea.KeyPressMsg) (Result, bool) {
		if msg.Keystroke() == "down" && !m.Browsing() && m.OnLastRow() {
			past++
			return Result{Handled: true}, true
		}
		return Result{}, false
	})
	m.SetVim(true, nil)
	m.SetValue("draft")
	m.Do(ActionVimNormal)
	vim(m, "k")
	if m.Value() != "two\nlines" {
		t.Fatalf("k: %q", m.Value())
	}
	if !m.DownEdge(key("j"), "") {
		t.Fatal("j on the last line is the Down edge")
	}
	vim(m, "j")
	if m.Value() != "draft" || m.Browsing() || past != 0 {
		t.Fatalf("j back to the draft: %q browsing=%v past=%d", m.Value(), m.Browsing(), past)
	}
	vim(m, "j")
	if past != 1 || m.Value() != "draft" {
		t.Fatalf("j past the end: past=%d %q", past, m.Value())
	}
}

// V4 / V5: the arrows keep working in NORMAL and INSERT.
func TestRowV4V5VimArrows(t *testing.T) {
	m := histModel(t)
	m.SetVim(true, nil)
	typeText(m, "x")
	if !m.UpEdge(key("up"), "") {
		t.Fatal("INSERT: Up on the first row is the edge")
	}
	m.Do(ActionVimNormal)
	if !m.UpEdge(key("up"), "") {
		t.Fatal("NORMAL: Up on the first row is the edge")
	}
	press(m, "up")
	if m.Value() != "two\nlines" {
		t.Fatalf("NORMAL Up: %q", m.Value())
	}
	vim(m, "v")
	if m.UpEdge(key("up"), "") || m.UpEdge(key("k"), "") {
		t.Fatal("VISUAL owns its keys")
	}
}
