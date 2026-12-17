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

func TestPromptHistoryScopesAndUse(t *testing.T) {
	m := searchModel(t)
	m.opts.Workspace, m.opts.SessionID = "/ws", "s1"
	_ = m.history.Append(HistoryEntry{TS: m.opts.Now(), Workspace: "/ws", SessionID: "s1", Text: "run the tests"}) // again: shown once, newest
	m.remember("a cleared draft")                                                                                  // not a prompt
	texts := func(s Scope) []string {
		es, failed := m.PromptHistory(s)
		if failed {
			t.Fatal("failed")
		}
		var out []string
		for _, e := range es {
			out = append(out, e.Text)
		}
		return out
	}
	// Claude Code 2.1.339 readTimestamped: newest first, each prompt once.
	if got := texts(ScopeAll); !slices.Equal(got, []string{"run the tests", "write docs", "fix the flaky test", "deploy the test cluster"}) {
		t.Fatalf("everywhere = %q", got)
	}
	if got := texts(ScopeSession); !slices.Equal(got, []string{"run the tests", "write docs"}) {
		t.Fatalf("session = %q", got)
	}
	if got := texts(ScopeWorkspace); !slices.Equal(got, []string{"run the tests", "write docs", "fix the flaky test"}) {
		t.Fatalf("project = %q", got)
	}
	// The prompt chosen replaces the draft (not submitted), as typed:
	// collapsed pastes come back as placeholders; undo restores the draft.
	typeText(m, "my draft")
	m.UseHistory(HistoryEntry{Text: "see PASTE", Display: "see [Pasted text #3 +4 lines]", Pastes: map[int]string{3: "a\nb\nc\nd"}})
	if m.Value() != "see [Pasted text #3 +4 lines]" || m.Expanded() != "see a\nb\nc\nd" || caret(m) != "see [Pasted text #3 +4 lines]|" {
		t.Fatalf("use = %q / %q", m.Value(), m.Expanded())
	}
	m.Do(ActionUndo)
	if m.Value() != "my draft" {
		t.Fatalf("undo after use = %q", m.Value())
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
	// Claude Code shows no list until something matches.
	if !ok || q != "sr" || m.MenuOpen() {
		t.Fatalf("query %q ok %v open %v", q, ok, m.MenuOpen())
	}
	m.SetMentions(MentionResults{Query: "sr", Items: []Mention{
		{Kind: MentionAgent, Value: "reviewer (agent)", Description: "Reviews diffs"},
		{Kind: MentionDir, Value: "src"},
		{Kind: MentionFile, Value: "src/main.go"},
	}})
	if !m.MenuOpen() || m.Contexts()[0] != CtxAutocomplete {
		t.Fatal("the list did not open")
	}
	view := strings.Join(stripAll(m.SlashMenuView(60)), "\n")
	for _, want := range []string{"* reviewer (agent)", "Reviews diffs", "+ src/", "+ src/main.go"} {
		if !strings.Contains(view, want) {
			t.Fatalf("missing %q:\n%s", want, view)
		}
	}
	// A directory row is accepted like a file, with a space after it,
	// and the menu closes (Tab or Enter).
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
	// An agent is inserted as Claude Code writes it: quoted.
	m.SetValue("ask @rev")
	m.SetMentions(MentionResults{Query: "rev", Items: []Mention{{Kind: MentionAgent, Value: "reviewer (agent)"}}})
	m.Do(ActionMenuAccept)
	if m.Value() != `ask @"reviewer (agent)" ` || m.MenuOpen() {
		t.Fatalf("agent accept = %q", m.Value())
	}
}

// Tab first completes the rows' common prefix without a space (the list
// keeps listing), then accepts the row with a space (Claude Code: "@docs/cc"
// Tab "@docs/cc-parity/", Tab "@docs/cc-parity/ "). A prefix with a space
// is not completed (2.1.339): Tab accepts the row, quoted.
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

	// Every kind counts for the prefix.
	m.SetValue("")
	typeText(m, "@s")
	m.SetMentions(MentionResults{Query: "s", Items: []Mention{{Kind: MentionFile, Value: "src/a.go"}, {Kind: MentionAgent, Value: "src (agent)"}}})
	m.Do(ActionMenuAccept)
	if m.Value() != "@src" {
		t.Fatalf("mixed tab = %q", m.Value())
	}

	// A prefix with a space: the row, quoted, then a space.
	for _, typed := range []string{"@my", `@"my`} {
		m.SetValue("")
		typeText(m, typed)
		m.SetMentions(MentionResults{Query: "my", Items: []Mention{{Kind: MentionFile, Value: "my notes.txt"}}})
		m.Do(ActionMenuAccept)
		if m.Value() != `@"my notes.txt" ` || m.MenuOpen() {
			t.Fatalf("%s tab = %q open=%v", typed, m.Value(), m.MenuOpen())
		}
	}
	// A quoted token keeps its quotes on the prefix step.
	m.SetValue("")
	typeText(m, `@"sr`)
	if q, _ := m.MentionQuery(); q != "sr" {
		t.Fatalf("quoted query = %q", q)
	}
	m.SetMentions(MentionResults{Query: "sr", Items: []Mention{{Kind: MentionFile, Value: "src/a.go"}, {Kind: MentionFile, Value: "src/b.go"}}})
	m.Do(ActionMenuAccept)
	if m.Value() != `@"src/"` {
		t.Fatalf("quoted prefix = %q", m.Value())
	}
}

// Claude Code's "@" opens only at the start or after whitespace, on path
// characters or a quoted text.
func TestMentionTokenOpens(t *testing.T) {
	for in, want := range map[string]bool{
		"@": true, "see @s": true, "@src/a.go": true, `@"my no`: true,
		"foo@s": false, "(@s": false, "@a,": false, "@a b": false,
	} {
		m := newTest(t)
		typeText(m, in)
		if _, ok := m.MentionQuery(); ok != want {
			t.Errorf("%q: mention %v, want %v", in, ok, want)
		}
	}
}

// Path completion (a query starting with "./", "../", "/" or "~/"): the
// first row is selected, rows have no icon, a directory completes on with
// "/" and no space.
func TestMentionPathCompletion(t *testing.T) {
	m := newTest(t)
	typeText(m, "@./s")
	// The daemon keeps the typed "./" (Claude Code 2.1.351, D347-40).
	items := []Mention{{Kind: MentionPathDir, Value: "./src"}, {Kind: MentionPath, Value: "./small.txt"}}
	m.SetMentions(MentionResults{Query: "./s", SelectFirst: true, Items: items})
	got := stripAll(m.SlashMenuView(80))
	want := []string{"", "  ❯ ./src/", "    ./small.txt"}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("path rows:\n%q\nwant\n%q", got, want)
	}
	m.Do(ActionMenuAccept)
	if m.Value() != "@./src/" {
		t.Fatalf("dir = %q", m.Value())
	}
	if q, ok := m.MentionQuery(); !ok || q != "./src/" {
		t.Fatalf("the list does not go on: %q %v", q, ok)
	}
	m.SetValue("@./s")
	m.SetMentions(MentionResults{Query: "./s", SelectFirst: true, Items: items})
	m.Do(ActionMenuNext)
	if r := m.Do(ActionSubmit); r.Submit != nil || m.Value() != "@./small.txt " {
		t.Fatalf("file = %q", m.Value())
	}
}

// D347-40 (Claude Code 2.1.347; live 2.1.351): a path list opened before
// another word replaces only the "@" token; Enter and Tab keep the word,
// the row's space added before it ("@./alpha.txt  tail").
func TestMentionPathBeforeAnotherWord(t *testing.T) {
	for _, key := range []string{ActionSubmit, ActionMenuAccept} {
		m := newTest(t)
		typeText(m, " tail")
		press(m, "home")
		typeText(m, "@./alpha")
		m.SetMentions(MentionResults{Query: "./alpha", SelectFirst: true, Items: []Mention{
			{Kind: MentionPath, Value: "./alpha.txt"}, {Kind: MentionPath, Value: "./alphabet.md"},
		}})
		if r := m.Do(key); r.Submit != nil {
			t.Fatalf("%s submitted", key)
		}
		if m.Value() != "@./alpha.txt  tail" || caret(m) != "@./alpha.txt | tail" {
			t.Fatalf("%s: %q", key, caret(m))
		}
	}
	m := newTest(t)
	typeText(m, " tail")
	press(m, "home")
	typeText(m, "@alp")
	m.SetMentions(MentionResults{Query: "alp", Items: []Mention{{Kind: MentionFile, Value: "alpha.txt"}, {Kind: MentionFile, Value: "alphabet.md"}}})
	m.Do(ActionMenuAccept) // the common prefix
	if m.Value() != "@alpha tail" {
		t.Fatalf("prefix: %q", m.Value())
	}
	m.SetMentions(MentionResults{Query: "alpha", Items: []Mention{{Kind: MentionFile, Value: "alpha.txt"}, {Kind: MentionFile, Value: "alphabet.md"}}})
	m.Do(ActionMenuAccept)
	if m.Value() != "@alpha.txt  tail" {
		t.Fatalf("mention: %q", m.Value())
	}
}

// The overlay, line for line, as Claude Code 2.1.339 draws "@gd" at 80
// columns (captured 2026-12-10): a blank row, two columns of padding, the
// pointer column, the icon; described rows padded to the widest described
// text plus three.
func TestMentionOverlayLayout(t *testing.T) {
	m := newTest(t)
	typeText(m, "@gd")
	m.SetMentions(MentionResults{Query: "gd", Items: []Mention{
		{Kind: MentionFile, Value: "docs/guide.md"},
		{Kind: MentionMCP, Value: "docs:file:///notes/todo.md", Description: "The team todo list"},
		{Kind: MentionMCP, Value: "docs:mem://empty", Description: "An empty resource"},
		{Kind: MentionMCP, Value: "docs:mem://bin", Description: "blob"},
	}})
	want := []string{
		"",
		"    + docs/guide.md",
		"    ◇ docs:file:///notes/todo.md   The team todo list",
		"    ◇ docs:mem://empty             An empty resource",
		"    ◇ docs:mem://bin               blob",
	}
	if got := stripAll(m.SlashMenuView(80)); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	m.Do(ActionMenuNext)
	if got := stripAll(m.SlashMenuView(80)); got[1] != "  ❯ + docs/guide.md" {
		t.Fatalf("selected row %q", got[1])
	}
	// Agents: the description column after "statusline-setup (agent)" is
	// at column 33 and 45 wide (80 columns).
	m.SetValue("@s")
	desc := "Use this agent to configure the user's Claude Code status line setting."
	m.SetMentions(MentionResults{Query: "s", Items: []Mention{
		{Kind: MentionDir, Value: "src"},
		{Kind: MentionAgent, Value: "statusline-setup (agent)", Description: desc[:59] + "…"},
	}})
	got := stripAll(m.SlashMenuView(80))
	if got[1] != "    + src/" || !strings.HasPrefix(got[2], "    * statusline-setup (agent)   Use this") ||
		strings.Index(got[2], "Use") != 33 || len([]rune(got[2]))-33 != 45 {
		t.Fatalf("agent row:\n%s", strings.Join(got, "\n"))
	}
	// At most five rows.
	var many []Mention
	for i := range 15 {
		many = append(many, Mention{Kind: MentionFile, Value: fmt.Sprintf("f%02d.txt", i)})
	}
	m.SetValue("@f")
	m.SetMentions(MentionResults{Query: "f", Items: many})
	if got := m.SlashMenuView(80); len(got) != 6 {
		t.Fatalf("%d rows", len(got))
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

// ---- "/" mid-input, argument hint (COMP-15/16; midslash_test.go) ----

func TestSlashMidPromptGhostAndArgHint(t *testing.T) {
	m := menuModel(t)
	typeText(m, "please /hel")
	if !m.MenuOpen() {
		t.Fatal("the mid-input menu is closed")
	}
	// No ghost text mid-input (Claude Code 2.1.341's fullscreen renderer).
	lines, _, _ := m.View(60, 3)
	if got := ansi.Strip(lines[0]); strings.Contains(got, "/help") || !strings.Contains(got, "please /hel") {
		t.Fatalf("ghost text drawn: %q", got)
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

// An alias followed by a space shows its command's argument hint, as
// Claude Code 2.1.341 ("/name " → "[name]").
func TestArgHintOnAlias(t *testing.T) {
	m := newTest(t)
	m.opts.Commands = func() []MenuItem { return []MenuItem{{Name: "rename", Aliases: []string{"name"}, ArgHint: "[name]"}} }
	m.SetValue("/name ")
	lines, _, _ := m.View(60, 3)
	if got := ansi.Strip(lines[0]); !strings.Contains(got, "/name [name]") {
		t.Fatalf("alias hint: %q", got)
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
	if view := strings.Join(stripAll(m.SlashMenuView(60)), "\n"); strings.Contains(view, m.glyphs().Prompt+" +") {
		t.Fatalf("a row is marked:\n%s", view)
	}
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Text != "see @ma" {
		t.Fatalf("Enter did not send the prompt: %#v", r)
	}
	m.SetValue("see @ma")
	m.SetMentions(MentionResults{Query: "ma", Items: items})
	m.Do(ActionMenuNext)
	if view := strings.Join(stripAll(m.SlashMenuView(60)), "\n"); !strings.Contains(view, m.glyphs().Prompt+" + main.go") {
		t.Fatalf("Down did not mark the first row:\n%s", view)
	}
	if r := m.Do(ActionSubmit); r.Submit != nil || m.Value() != "see @main.go " {
		t.Fatalf("Enter on a row = %q %#v", m.Value(), r)
	}
	// Up from no selection marks the last row.
	m.SetValue("see @ma")
	m.SetMentions(MentionResults{Query: "ma", Items: items})
	m.Do(ActionMenuPrev)
	if view := strings.Join(stripAll(m.SlashMenuView(60)), "\n"); !strings.Contains(view, m.glyphs().Prompt+" + make.sh") {
		t.Fatalf("Up did not mark the last row:\n%s", view)
	}
	// Tab with no row selected: the common prefix, then the first row.
	m = newTest(t)
	typeText(m, "see @m")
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

// An "@" token inside a slash command's arguments ("/goal @fi") opens the
// mention list, as in Claude Code, even when the command has an argument
// list; the arguments before it keep working.
func TestMentionInsideSlashArgs(t *testing.T) {
	m := newTest(t)
	m.SetCommandArgs(func(draft string) ArgList {
		return ArgList{Rows: []ArgRow{{Label: "clear", Replacement: "/goal clear"}}}
	})
	typeText(m, "/goal fix @sr")
	q, ok := m.MentionQuery()
	if !ok || q != "sr" {
		t.Fatalf("/goal fix @sr: mention %q %v, want \"sr\" true", q, ok)
	}
	m.SetMentions(MentionResults{Query: "sr", Items: []Mention{{Kind: MentionFile, Value: "src/main.go"}}})
	if !m.MenuOpen() {
		t.Fatal("the mention list did not open after /goal")
	}
	m2 := newTest(t)
	m2.SetCommandArgs(func(draft string) ArgList {
		return ArgList{Rows: []ArgRow{{Label: "clear", Replacement: "/goal clear"}}}
	})
	typeText(m2, "/goal cl")
	if _, ok := m2.MentionQuery(); ok {
		t.Fatal("/goal cl: no mention token, the argument list stays")
	}
}

// D346-13 (Claude Code 2.1.346, capture cc-2.1.346/mentions): the "@"
// list inserts a name quoted when the plain form would not name the
// same file: one that holds whitespace or does not end with an ASCII
// word character.
func TestMentionQuotedWhenPlainWouldNotNameIt(t *testing.T) {
	for text, want := range map[string]string{
		"plain.go":    `@plain.go`,
		"notes(1).md": `@notes(1).md`,
		"sym#1.txt":   `@sym#1.txt`,
		"q?.txt":      `@q?.txt`,
		"dir/":        `@dir/`,
		"a b.txt":     `@"a b.txt"`,
		"café":        `@"café"`,
		"日本語":         `@"日本語"`,
		"plain.go.":   `@"plain.go."`,
		"notes(1)":    `@"notes(1)"`,
		"ü":           `@"ü"`,
	} {
		if got := quoteMention(text, false); got != want {
			t.Errorf("quoteMention(%q) = %s, want %s", text, got, want)
		}
	}
	if got := quoteMention("plain.go", true); got != `@"plain.go"` {
		t.Errorf("a quoted token stays quoted: %s", got)
	}
}

// D346-16 (Claude Code 2.1.346, live: captures
// cc-2.1.346/builtin-vs-skill): a skill and a built-in command of one
// name are both listed, the skill first. The typed name, and Enter on
// the skill's row, submit the name as typed; Enter on the built-in's
// row, or Tab on it and then Enter, mark the submission Builtin.
func TestBuiltinAndSkillOfOneNameAreBothListed(t *testing.T) {
	mk := func() *Model {
		m := newTest(t)
		m.opts.Commands = func() []MenuItem { return []MenuItem{{Name: "help", Description: "Show help and available commands"}} }
		m.AddMenuSource(func() []MenuItem { return []MenuItem{{Name: "help", Description: "Probe skill", Source: "user"}} })
		return m
	}
	m := mk()
	typeText(m, "/hel")
	view := strings.Join(stripAll(m.MenuView(80, 6)), "\n")
	i, j := strings.Index(view, "Probe skill"), strings.Index(view, "Show help and available commands")
	if i < 0 || j < i || strings.Count(view, "/help") != 2 {
		t.Fatalf("both rows, the skill first:\n%s", view)
	}
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Command != "help" || r.Submit.Builtin {
		t.Fatalf("Enter on the skill's row: %+v", r.Submit)
	}
	m = mk()
	typeText(m, "/hel")
	press(m, "down")
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Command != "help" || !r.Submit.Builtin {
		t.Fatalf("Enter on the built-in's row: %+v", r.Submit)
	}
	m = mk()
	typeText(m, "/hel")
	press(m, "down")
	m.Do(ActionMenuAccept)
	if m.Value() != "/help " {
		t.Fatalf("Tab on the built-in's row: %q", m.Value())
	}
	if r := m.Do(ActionSubmit); r.Submit == nil || !r.Submit.Builtin {
		t.Fatalf("Tab then Enter: %+v", r.Submit)
	}
	// Typed by hand with the menu closed: the name alone, so the skill.
	m = mk()
	m.SetValue("/help ")
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Command != "help" || r.Submit.Builtin {
		t.Fatalf("typed: %+v", r.Submit)
	}
}
