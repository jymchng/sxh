package composer

import (
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
)

// ---- kill ring, yank-pop, redo (COMP-02/03) ----

func TestConsecutiveKillsJoinAndYankPop(t *testing.T) {
	m := newTest(t)
	typeText(m, "alpha beta gamma")
	press(m, "ctrl+w", "ctrl+w") // consecutive backward kills join
	if m.KillRing().Len() != 1 || m.KillRing().Top() != "beta gamma" {
		t.Fatalf("joined kill = %q (%d entries)", m.KillRing().Top(), m.KillRing().Len())
	}
	typeText(m, "x")
	press(m, "ctrl+u") // a new kill after typing starts a new entry
	if m.KillRing().Len() != 2 || m.KillRing().Top() != "alpha x" {
		t.Fatalf("second kill = %q", m.KillRing().Top())
	}
	press(m, "ctrl+y")
	if m.Value() != "alpha x" {
		t.Fatalf("yank = %q", m.Value())
	}
	press(m, "alt+y") // yank-pop: replace with the older kill
	if m.Value() != "beta gamma" {
		t.Fatalf("yank-pop = %q", m.Value())
	}
	press(m, "alt+y") // and around the ring
	if m.Value() != "alpha x" {
		t.Fatalf("second yank-pop = %q", m.Value())
	}
	typeText(m, "!")
	press(m, "alt+y") // not straight after a yank: nothing
	if m.Value() != "alpha x!" {
		t.Fatalf("alt+y after typing = %q", m.Value())
	}
}

func TestRedo(t *testing.T) {
	m := newTest(t)
	typeText(m, "one two")
	m.Do(ActionUndo)
	if m.Value() != "one " {
		t.Fatalf("undo = %q", m.Value())
	}
	m.Do(ActionRedo)
	if m.Value() != "one two" {
		t.Fatalf("redo = %q", m.Value())
	}
	m.Do(ActionUndo)
	typeText(m, "three") // a new edit drops the redo stack
	m.Do(ActionRedo)
	if m.Value() != "one three" {
		t.Fatalf("redo after a new edit = %q", m.Value())
	}
}

// ---- stash (COMP-07) ----

func TestStashToggleSwapAndPersist(t *testing.T) {
	dir := t.TempDir()
	mk := func() *Model {
		m := newTest(t)
		m.opts.HistoryPath = filepath.Join(dir, "history.jsonl")
		m.loadDrafts()
		return m
	}
	m := mk()
	if r := m.Do(ActionStash); r.Toast != "nothing to stash" {
		t.Fatalf("empty stash = %+v", r)
	}
	typeText(m, "first draft")
	press(m, "left", "left")
	if r := m.Do(ActionStash); r.Toast != "draft stashed" || !m.Empty() || !m.HasStash() {
		t.Fatalf("stash = %+v, value %q", r, m.Value())
	}
	typeText(m, "second")
	if r := m.Do(ActionStash); r.Toast != "draft stashed · stash restored" || caret(m) != "first dra|ft" {
		t.Fatalf("swap = %+v, %q", r, caret(m))
	}
	// The stash (and the unsent draft) survive a restart.
	if err := m.SaveDraft(); err != nil {
		t.Fatal(err)
	}
	m2 := mk()
	if caret(m2) != "first dra|ft" || !m2.HasStash() {
		t.Fatalf("restored draft %q stash %v", caret(m2), m2.HasStash())
	}
	m2.Clear()
	if r := m2.Do(ActionStash); r.Toast != "stash restored" || m2.Value() != "second" {
		t.Fatalf("restore = %+v %q", r, m2.Value())
	}
}

// ---- Ctrl+R search (COMP-06) ----

func searchModel(t *testing.T) *Model {
	m := newTest(t)
	tick := time.Date(2026, 12, 2, 9, 0, 0, 0, time.UTC)
	m.opts.Now = func() time.Time { tick = tick.Add(time.Second); return tick }
	add := func(ws, sid, text string) {
		_ = m.history.Append(HistoryEntry{TS: m.opts.Now(), Workspace: ws, SessionID: sid, Text: text})
	}
	add("/ws", "s1", "run the tests")
	add("/other", "s9", "deploy the test cluster")
	add("/ws", "s2", "fix the flaky test")
	add("/ws", "s1", "write docs")
	return m
}

func TestSearchScopesHighlightAndCancel(t *testing.T) {
	m := searchModel(t)
	m.opts.Workspace, m.opts.SessionID = "/ws", "s1"
	typeText(m, "my draft")
	m.Do(ActionSearch)
	if !m.Searching() || !slices.Equal(m.Contexts(), []string{CtxHistorySearch}) {
		t.Fatalf("contexts = %v", m.Contexts())
	}
	// Claude Code 2.1.336: Ctrl+R searches every prompt (all projects,
	// all sessions), newest first.
	typeText(m, "test")
	if m.Value() != "fix the flaky test" {
		t.Fatalf("newest match = %q", m.Value())
	}
	if hl := m.searchHighlight(); string([]rune(m.Value())[hl.start:hl.end]) != "test" {
		t.Fatalf("highlight %+v", hl)
	}
	if got := ansi.Strip(m.SearchLine(80)); got != "  search prompts: test" {
		t.Fatalf("search line %q", got)
	}
	m.Do(ActionSearchNext)
	if m.Value() != "deploy the test cluster" {
		t.Fatalf("older match (other workspace) = %q", m.Value())
	}
	m.Do(ActionSearchScope) // session
	if got := ansi.Strip(m.SearchLine(80)); got != "  search prompts (session): test" || m.Value() != "run the tests" {
		t.Fatalf("session scope %q / %q", got, m.Value())
	}
	m.Do(ActionSearchScope) // project
	if !strings.Contains(m.SearchLine(80), "(project)") || m.Value() != "fix the flaky test" {
		t.Fatalf("project scope newest = %q", m.Value())
	}
	m.Do(ActionSearchNext)
	if m.Value() != "run the tests" {
		t.Fatalf("project scope older = %q", m.Value())
	}
	typeText(m, "zzz")
	if got := ansi.Strip(m.SearchLine(80)); got != "  no matching prompt (project): testzzz" {
		t.Fatalf("no-match line %q", got)
	}
	m.Do(ActionSearchCancel)
	if m.Searching() || m.Value() != "my draft" {
		t.Fatalf("cancel restored %q", m.Value())
	}
	// The scope is remembered for the next search; accept keeps the match.
	m.Do(ActionSearch)
	if !strings.Contains(m.SearchLine(80), "(project)") {
		t.Fatalf("scope not remembered: %q", ansi.Strip(m.SearchLine(80)))
	}
	m.Do(ActionSearchScope) // back to everywhere
	if got := ansi.Strip(m.SearchLine(80)); got != "  search prompts: " {
		t.Fatalf("everywhere again: %q", got)
	}
	typeText(m, "docs")
	m.Do(ActionSearchAccept)
	if m.Searching() || m.Value() != "write docs" {
		t.Fatalf("accept = %q", m.Value())
	}
	m.Do(ActionUndo) // the search is one undo step
	if m.Value() != "my draft" {
		t.Fatalf("undo after accept = %q", m.Value())
	}
}

// Up walks this session's prompts first, then the workspace's other
// sessions' prompts, never another workspace's (Claude Code 2.1.336
// history readForProject).
func TestHistoryBrowseSessionFirst(t *testing.T) {
	m := searchModel(t)
	m.opts.Workspace, m.opts.SessionID = "/ws", "s1"
	var got []string
	for range 4 {
		m.Do(ActionHistoryPrev)
		got = append(got, m.Value())
	}
	want := []string{"write docs", "run the tests", "fix the flaky test", "fix the flaky test"}
	if !slices.Equal(got, want) {
		t.Fatalf("session s1 Up order = %q, want %q", got, want)
	}
	// The other session of the workspace sees its own prompt first.
	m2 := searchModel(t)
	m2.opts.Workspace, m2.opts.SessionID = "/ws", "s2"
	got = nil
	for range 3 {
		m2.Do(ActionHistoryPrev)
		got = append(got, m2.Value())
	}
	if want := []string{"fix the flaky test", "write docs", "run the tests"}; !slices.Equal(got, want) {
		t.Fatalf("session s2 Up order = %q, want %q", got, want)
	}
	// A new session in another workspace walks only that workspace.
	m3 := searchModel(t)
	m3.opts.Workspace, m3.opts.SessionID = "/other", "s3"
	m3.Do(ActionHistoryPrev)
	first := m3.Value()
	m3.Do(ActionHistoryPrev)
	if first != "deploy the test cluster" || m3.Value() != first {
		t.Fatalf("other workspace Up = %q then %q", first, m3.Value())
	}
}

// Only the workspace's browseWindow newest prompts are walked.
func TestHistoryBrowseWindow(t *testing.T) {
	var entries []HistoryEntry
	for i := range browseWindow + 20 {
		entries = append(entries, HistoryEntry{Workspace: "/ws", SessionID: "old", Text: fmt.Sprintf("p%d", i)})
	}
	got := browseOrder(entries, "/ws", "new")
	if len(got) != browseWindow || got[0] != fmt.Sprintf("p%d", browseWindow+19) {
		t.Fatalf("window = %d entries, first %q", len(got), got[0])
	}
}

// Any other key accepts the match and then acts (Ctrl+E moves to the end).
func TestSearchOtherKeyAccepts(t *testing.T) {
	m := searchModel(t)
	m.Do(ActionSearch)
	typeText(m, "flaky")
	press(m, "ctrl+e")
	if m.Searching() || caret(m) != "fix the flaky test|" {
		t.Fatalf("after ctrl+e: searching=%v %q", m.Searching(), caret(m))
	}
}

// ---- history never loses the draft (COMP-05), property test ----

func TestHistoryBrowseNeverLosesDraft(t *testing.T) {
	for seed := uint64(1); seed <= 200; seed++ {
		r := rand.New(rand.NewPCG(seed, 7))
		m := newTest(t)
		for i := range 1 + r.IntN(5) {
			_ = m.history.Append(HistoryEntry{TS: time.Unix(int64(i), 0), Workspace: "/ws", Text: strings.Repeat("h", i+1) + "\nline"})
		}
		draft := []string{"", "draft", "two\nlines", "x"}[r.IntN(4)]
		m.SetValue(draft)
		m.SetCursor(r.IntN(len([]rune(draft)) + 1))
		for range 30 {
			switch r.IntN(6) {
			case 0, 1:
				m.Do(ActionHistoryPrev)
			case 2, 3:
				m.Do(ActionHistoryNext)
			case 4:
				press(m, "up")
			case 5:
				if _, _, browsing := m.HistoryPosition(); browsing {
					typeText(m, "e") // edit a recalled entry
				} else {
					press(m, "down")
				}
			}
		}
		for range 50 {
			if _, _, browsing := m.HistoryPosition(); !browsing {
				break
			}
			m.Do(ActionHistoryNext)
		}
		if _, _, browsing := m.HistoryPosition(); browsing {
			t.Fatalf("seed %d: still browsing", seed)
		}
		// Up/Down inside a multi-line draft move the caret, not the text.
		if m.Value() != draft {
			t.Fatalf("seed %d: draft %q became %q", seed, draft, m.Value())
		}
	}
}

// ---- "@" mentions (COMP-17/18) ----

func TestMentionsRowsAndAccept(t *testing.T) {
	m := newTest(t)
	typeText(m, "look at @sr")
	q, ok := m.MentionQuery()
	if !ok || q != "sr" || !m.MenuOpen() || m.Contexts()[0] != CtxAutocomplete {
		t.Fatalf("query %q ok %v open %v", q, ok, m.MenuOpen())
	}
	if got := strings.Join(stripAll(m.MenuView(60, 5)), "\n"); !strings.Contains(got, "searching") {
		t.Fatalf("loading view:\n%s", got)
	}
	m.SetMentions(MentionResults{Query: "sr", More: true, Total: 40, Items: []Mention{
		{Kind: MentionAgent, Value: "agent-reviewer", Label: "reviewer", Description: "Reviews diffs"},
		{Kind: MentionDir, Value: "src"},
		{Kind: MentionFile, Value: "src/main.go"},
	}})
	view := strings.Join(stripAll(m.MenuView(60, 6)), "\n")
	for _, want := range []string{"* reviewer", "Reviews diffs", "+ src/", "+ src/main.go"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q:\n%s", want, view)
		}
	}
	// Claude Code 2.1.336: a directory row is accepted like a file, with
	// a space after it, and the menu closes (Tab or Enter).
	m.Do(ActionMenuNext) // into the list: no row is selected at first
	m.Do(ActionMenuNext) // the directory
	m.Do(ActionMenuAccept)
	if m.Value() != "look at @src/ " || m.MenuOpen() {
		t.Fatalf("dir accept = %q open=%v", m.Value(), m.MenuOpen())
	}
	m.SetValue("look at @src/")
	m.SetMentions(MentionResults{Query: "src/", Items: []Mention{{Kind: MentionDir, Value: "src/cmd"}, {Kind: MentionFile, Value: "src/main.go"}}})
	m.Do(ActionMenuNext)
	if r := m.Do(ActionSubmit); r.Submit != nil {
		t.Fatal("Enter on a mention row submitted")
	}
	if m.Value() != "look at @src/cmd/ " || m.MenuOpen() {
		t.Fatalf("Enter on a dir = %q open=%v", m.Value(), m.MenuOpen())
	}
	m.SetValue("look at @src/")
	m.SetMentions(MentionResults{Query: "src/", Items: []Mention{{Kind: MentionFile, Value: "src/main.go"}}})
	m.Do(ActionMenuNext)
	if r := m.Do(ActionSubmit); r.Submit != nil {
		t.Fatal("Enter on a mention row submitted")
	}
	if m.Value() != "look at @src/main.go " || m.MenuOpen() {
		t.Fatalf("file accept = %q", m.Value())
	}
}

// Tab on a mention first completes the listed paths' common prefix
// without a space (the menu keeps listing), then accepts the row with a
// space (Claude Code 2.1.336: "@docs/cc" Tab "@docs/cc-parity/", Tab
// "@docs/cc-parity/ "; "@src/ma" Tab "@src/main.go", Tab "@src/main.go ").
func TestMentionTabCommonPrefix(t *testing.T) {
	m := newTest(t)
	typeText(m, "@docs/cc")
	m.SetMentions(MentionResults{Query: "docs/cc", Items: []Mention{
		{Kind: MentionDir, Value: "docs/cc-parity"},
		{Kind: MentionFile, Value: "docs/cc-parity/a.md"},
	}})
	m.Do(ActionMenuAccept)
	if m.Value() != "@docs/cc-parity/" || !m.MenuOpen() {
		t.Fatalf("tab 1 = %q open=%v", m.Value(), m.MenuOpen())
	}
	m.SetMentions(MentionResults{Query: "docs/cc-parity/", Items: []Mention{
		{Kind: MentionDir, Value: "docs/cc-parity"},
		{Kind: MentionFile, Value: "docs/cc-parity/a.md"},
	}})
	m.Do(ActionMenuAccept)
	if m.Value() != "@docs/cc-parity/ " || m.MenuOpen() {
		t.Fatalf("tab 2 = %q open=%v", m.Value(), m.MenuOpen())
	}

	m.SetValue("")
	typeText(m, "@src/ma")
	m.SetMentions(MentionResults{Query: "src/ma", Items: []Mention{{Kind: MentionFile, Value: "src/main.go"}}})
	m.Do(ActionMenuAccept)
	if m.Value() != "@src/main.go" || !m.MenuOpen() {
		t.Fatalf("single file tab 1 = %q", m.Value())
	}
	m.SetMentions(MentionResults{Query: "src/main.go", Items: []Mention{{Kind: MentionFile, Value: "src/main.go"}}})
	m.Do(ActionMenuAccept)
	if m.Value() != "@src/main.go " {
		t.Fatalf("single file tab 2 = %q", m.Value())
	}

	// No prefix step while more pages exist, nor with agent rows: Tab
	// accepts the selected row.
	m.SetValue("")
	typeText(m, "@s")
	m.SetMentions(MentionResults{Query: "s", More: true, Items: []Mention{{Kind: MentionFile, Value: "src/a.go"}, {Kind: MentionFile, Value: "src/b.go"}}})
	m.Do(ActionMenuAccept)
	if m.Value() != "@src/a.go " {
		t.Fatalf("paged tab = %q", m.Value())
	}
	m.SetValue("")
	typeText(m, "@s")
	m.SetMentions(MentionResults{Query: "s", Items: []Mention{{Kind: MentionFile, Value: "src/a.go"}, {Kind: MentionAgent, Value: "agent-src"}}})
	m.Do(ActionMenuAccept)
	if m.Value() != "@src/a.go " {
		t.Fatalf("mixed tab = %q", m.Value())
	}
}

func TestMentionNoteAndPaging(t *testing.T) {
	m := newTest(t)
	typeText(m, "@")
	m.SetMentions(MentionResults{Query: "", Items: []Mention{{Kind: MentionNote, Label: "@ file search needs daemon support (workspace_files)"}}})
	if !m.Do(ActionMenuAccept).Handled || m.Value() != "@" {
		t.Fatalf("note row inserted text: %q", m.Value())
	}
	m.SetMentions(MentionResults{Query: "", More: true, Items: []Mention{{Value: "a"}, {Value: "b"}}})
	if m.MentionWantsMore() {
		t.Fatal("wants more on the first row")
	}
	m.Do(ActionMenuNext)
	m.Do(ActionMenuNext)
	if !m.MentionWantsMore() {
		t.Fatal("no page request at the last loaded row")
	}
	// An address is not a mention.
	m.SetValue("mail me@example.com")
	if _, ok := m.MentionQuery(); ok {
		t.Fatal("mention inside a word")
	}
}

// ---- ":emoji:" (COMP-21) ----

func TestEmojiShortcodes(t *testing.T) {
	m := newTest(t)
	typeText(m, "nice :s")
	if m.MenuOpen() {
		t.Fatal("menu after one character")
	}
	typeText(m, "mil")
	if !m.MenuOpen() || !strings.Contains(strings.Join(stripAll(m.MenuView(40, 4)), "\n"), ":smile:") {
		t.Fatalf("emoji menu:\n%s", strings.Join(stripAll(m.MenuView(40, 4)), "\n"))
	}
	m.Do(ActionMenuAccept)
	if m.Value() != "nice 😄" {
		t.Fatalf("accept = %q", m.Value())
	}
	m.SetValue("")
	typeText(m, "ok :tada:")
	if m.Value() != "ok 🎉" {
		t.Fatalf("closing colon = %q", m.Value())
	}
	typeText(m, " 10:30:")
	if m.Value() != "ok 🎉 10:30:" {
		t.Fatalf("times stay text: %q", m.Value())
	}
}

// ---- "/" mid-prompt, ghost text, argument hint (COMP-15/16) ----

func TestSlashMidPromptGhostAndArgHint(t *testing.T) {
	m := menuModel(t)
	typeText(m, "please /hel")
	if !m.MenuOpen() || m.ghost() != "p" {
		t.Fatalf("open %v ghost %q", m.MenuOpen(), m.ghost())
	}
	lines, _, _ := m.View(60, 3)
	if !strings.Contains(ansi.Strip(lines[0]), "please /help") {
		t.Fatalf("ghost not drawn: %q", ansi.Strip(lines[0]))
	}
	m.Do(ActionMenuAccept)
	if m.Value() != "please /help " {
		t.Fatalf("mid accept = %q", m.Value())
	}
	// A path is not a command.
	m.SetValue("see ./src/x")
	if m.MenuOpen() {
		t.Fatal("menu on a path")
	}
	// Tab on a command with arguments shows its hint.
	m.SetValue("")
	typeText(m, "/comp")
	m.Do(ActionMenuAccept)
	lines, _, _ = m.View(60, 3)
	if got := ansi.Strip(lines[0]); !strings.Contains(got, "/compact [instructions]") {
		t.Fatalf("arg hint: %q", got)
	}
}

// Did-you-mean on an unknown command (COMP-14) also sees added sources.
func TestSuggestSeesMenuSources(t *testing.T) {
	m := menuModel(t)
	m.AddMenuSource(func() []MenuItem { return []MenuItem{{Name: "deploy", Source: "project"}} })
	if s := Suggest("deplyo", m.MenuItems()); s != "deploy" {
		t.Fatalf("suggest = %q", s)
	}
	typeText(m, "/dep")
	view := strings.Join(stripAll(m.MenuView(60, 4)), "\n")
	if !strings.Contains(view, "/deploy") || !strings.Contains(view, "(project)") {
		t.Fatalf("source item:\n%s", view)
	}
}

// ---- "!" shell mode (COMP-19) ----

func TestShellMode(t *testing.T) {
	m := newTest(t)
	r := m.HandleKey(key("!"))
	if m.ShellMode() || m.Value() != "!" || !strings.Contains(r.Toast, "user_shell") {
		t.Fatalf("unavailable: shell=%v value=%q toast=%q", m.ShellMode(), m.Value(), r.Toast)
	}
	m.SetValue("")
	m.SetShellCheck(func() string { return "" })
	press(m, "!")
	if !m.ShellMode() || m.Value() != "" || m.Mode() != "shell" || m.Empty() {
		t.Fatalf("shell mode: %v %q", m.ShellMode(), m.Value())
	}
	lines, cx, _ := m.View(40, 3)
	if got := ansi.Strip(lines[0]); got != "! " || cx != 2 {
		t.Fatalf("prompt %q cx %d", got, cx)
	}
	press(m, "backspace")
	if m.ShellMode() {
		t.Fatal("backspace on an empty command kept shell mode")
	}
	press(m, "!")
	typeText(m, "ls -la")
	r = m.Do(ActionSubmit)
	if r.Submit == nil || !r.Submit.Shell || r.Submit.Text != "ls -la" || r.Submit.Command != "" || m.ShellMode() {
		t.Fatalf("submit %+v shell=%v", r.Submit, m.ShellMode())
	}
	// History keeps "!ls -la" and Up brings it back in shell mode.
	m.Do(ActionHistoryPrev)
	if !m.ShellMode() || m.Value() != "ls -la" {
		t.Fatalf("recall %v %q", m.ShellMode(), m.Value())
	}
	m.Do(ActionHistoryNext)
	// Tab completes from earlier commands; ghost text shows the rest.
	press(m, "!")
	typeText(m, "ls")
	if m.shellGhost() != " -la" {
		t.Fatalf("ghost %q", m.shellGhost())
	}
	m.Do(ActionMenuAccept)
	if m.Value() != "ls -la" {
		t.Fatalf("tab = %q", m.Value())
	}
	// Esc on an empty command leaves the mode; Ctrl+C clears and leaves.
	m.Clear()
	if m.ShellMode() {
		t.Fatal("clear kept shell mode")
	}
	press(m, "!")
	if !m.Escape() || m.ShellMode() {
		t.Fatal("esc did not leave shell mode")
	}
}

// ---- paste (COMP-09/11) ----

func TestAltVExpandsPlaceholder(t *testing.T) {
	m := newTest(t)
	big := strings.Repeat("line\n", 10)
	m.HandlePaste(big)
	if !strings.HasPrefix(m.Value(), "[Pasted text #1") {
		t.Fatalf("not collapsed: %q", m.Value())
	}
	typeText(m, " tail")
	m.Do(ActionExpandPaste)
	if m.Value() != strings.TrimSuffix(big, "")+" tail" {
		t.Fatalf("expanded = %q", m.Value())
	}
	if r := m.Do(ActionExpandPaste); !strings.Contains(r.Toast, "no collapsed paste") {
		t.Fatalf("second expand %+v", r)
	}
	m.Do(ActionUndo)
	if !strings.HasPrefix(m.Value(), "[Pasted text #1") {
		t.Fatalf("undo of expand = %q", m.Value())
	}
}

func TestPasteStripsInvisible(t *testing.T) {
	m := newTest(t)
	r := m.HandlePaste("a\u200bb\u202ec\U000E0041d 👨\u200d👩")
	if m.Value() != "abcd 👨\u200d👩" || r.Toast != "removed 3 invisible characters" {
		t.Fatalf("value %q toast %q", m.Value(), r.Toast)
	}
}

// ---- contexts and modes ----

func TestContextsFollowState(t *testing.T) {
	m := menuModel(t)
	if !slices.Equal(m.Contexts(), []string{CtxComposer}) {
		t.Fatalf("idle %v", m.Contexts())
	}
	typeText(m, "/he")
	if !slices.Equal(m.Contexts(), []string{CtxAutocomplete, CtxComposer}) {
		t.Fatalf("menu %v", m.Contexts())
	}
	m.Do(ActionMenuDismiss)
	if m.MenuOpen() {
		t.Fatal("dismiss kept the menu")
	}
	m.SetVim(true, nil)
	if !slices.Equal(m.Contexts(), []string{CtxVimInsert}) || m.RuleLabel() != "-- INSERT --" {
		t.Fatalf("vim insert %v %q", m.Contexts(), m.RuleLabel())
	}
	m.Do(ActionVimNormal)
	if !slices.Equal(m.Contexts(), []string{CtxVimNormal}) || m.RuleLabel() != "-- NORMAL --" {
		t.Fatalf("vim normal %v %q", m.Contexts(), m.RuleLabel())
	}
	m.SetDisabled("read only")
	if !slices.Equal(m.Contexts(), []string{CtxComposer}) || m.RuleLabel() != "" {
		t.Fatalf("disabled %v", m.Contexts())
	}
}

// CONF-169: emojiCompletionEnabled false: no shortcode menu and no
// ":name:" replacement.
func TestEmojiCompletionOff(t *testing.T) {
	m := newTest(t)
	m.SetEmojiCompletion(false)
	typeText(m, "nice :smil")
	if m.MenuOpen() {
		t.Fatal("emoji menu with emojiCompletionEnabled false")
	}
	m.SetValue("")
	typeText(m, "ok :tada:")
	if m.Value() != "ok :tada:" {
		t.Fatalf("replaced: %q", m.Value())
	}
}

// Claude Code's "@" list opens with no row selected: Enter sends the
// prompt, Down moves to the first row, Tab takes the first row.
func TestMentionMenuStartsUnselected(t *testing.T) {
	m := newTest(t)
	typeText(m, "see @ma")
	items := []Mention{{Kind: MentionFile, Value: "main.go"}, {Kind: MentionFile, Value: "make.sh"}}
	m.SetMentions(MentionResults{Query: "ma", Items: items})
	if view := strings.Join(stripAll(m.MenuView(60, 6)), "\n"); strings.Contains(view, m.glyphs().Prompt+" +") {
		t.Fatalf("a row is marked:\n%s", view)
	}
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Text != "see @ma" {
		t.Fatalf("Enter did not send the prompt: %#v", r)
	}
	m.SetValue("see @ma")
	m.SetMentions(MentionResults{Query: "ma", Items: items})
	m.Do(ActionMenuNext)
	if view := strings.Join(stripAll(m.MenuView(60, 6)), "\n"); !strings.Contains(view, m.glyphs().Prompt+" + main.go") {
		t.Fatalf("Down did not mark the first row:\n%s", view)
	}
	if r := m.Do(ActionSubmit); r.Submit != nil || m.Value() != "see @main.go " {
		t.Fatalf("Enter on a row = %q %#v", m.Value(), r)
	}
	// Tab with no row selected: the common prefix, then the first row.
	m.SetValue("see @m")
	m.SetMentions(MentionResults{Query: "m", Items: items})
	m.Do(ActionMenuAccept)
	if m.Value() != "see @ma" {
		t.Fatalf("Tab prefix = %q", m.Value())
	}
	m.SetMentions(MentionResults{Query: "ma", Items: items})
	m.Do(ActionMenuAccept)
	if m.Value() != "see @main.go " {
		t.Fatalf("Tab first row = %q", m.Value())
	}
}
