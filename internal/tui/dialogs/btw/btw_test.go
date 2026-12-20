package btw

import (
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

var t0 = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

func env() dialogs.Env {
	return dialogs.Env{Theme: theme.Default(), Glyphs: term.Unicode, Keys: keymap.Default(), Now: t0}
}

func longAnswer(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		b.WriteString("line " + strconv.Itoa(i) + "\n\n")
	}
	return b.String()
}

func answered(q, a string, rows int, earlier ...Exchange) *Panel {
	p := New("sq_1", q, true)
	p.Finish(a, "m", "")
	p.Rows = rows
	p.Earlier = earlier
	return p
}

func plain(lines []string) string { return term.StripANSI(strings.Join(lines, "\n")) }

func view(p *Panel, w, h int) string { return plain(p.View(env(), w, h)) }

func act(t *testing.T, p *Panel, a keymap.Action) tea.Cmd {
	t.Helper()
	ok, cmd := p.HandleAction(env(), a, "")
	if !ok {
		t.Fatalf("%s not handled", a)
	}
	return cmd
}

func TestBoxHeightFollowsClaudeCode(t *testing.T) {
	// rows − 14 − history lines, at least 5 (2.1.341, live: 26 rows at
	// 40 rows, 23 with three earlier questions, 5 at 18 rows).
	for _, c := range []struct {
		rows, earlier, want int
	}{{24, 0, 10}, {40, 0, 26}, {40, 3, 23}, {18, 0, 5}, {24, 2, 8}, {24, 7, 5}, {12, 0, 5}} {
		var e []Exchange
		for i := range c.earlier {
			e = append(e, Exchange{Question: "q" + strconv.Itoa(i), Answer: "a"})
		}
		p := answered("q", longAnswer(40), c.rows, e...)
		p.View(env(), 80, 100)
		if p.boxH != c.want {
			t.Errorf("rows %d earlier %d: box %d, want %d", c.rows, c.earlier, p.boxH, c.want)
		}
	}
}

func TestScrollKeys(t *testing.T) {
	p := answered("q", longAnswer(20), 24) // 39 rows, box 10
	s := view(p, 80, 100)
	if !strings.Contains(s, "line 1\n") || strings.Contains(s, "line 6") {
		t.Fatalf("first page:\n%s", s)
	}
	act(t, p, ActScrollDown)
	if p.Scroll() != 3 {
		t.Fatalf("down: %d", p.Scroll())
	}
	act(t, p, ActScrollUp)
	act(t, p, ActScrollUp)
	if p.Scroll() != 0 {
		t.Fatalf("up clamps at 0: %d", p.Scroll())
	}
	// A page is half the box (2.1.341: 11 rows of a 23-row box).
	act(t, p, ActPageDown)
	if p.Scroll() != 5 {
		t.Fatalf("page down: %d", p.Scroll())
	}
	act(t, p, ActBottom)
	if p.Scroll() != 39-10 {
		t.Fatalf("end: %d", p.Scroll())
	}
	act(t, p, ActPageDown)
	if p.Scroll() != 39-10 {
		t.Fatalf("page down clamps: %d", p.Scroll())
	}
	s = view(p, 80, 100)
	if !strings.Contains(s, "line 20") || strings.Contains(s, "line 15") {
		t.Fatalf("bottom page:\n%s", s)
	}
	act(t, p, ActPageUp)
	if p.Scroll() != 39-10-5 {
		t.Fatalf("page up: %d", p.Scroll())
	}
	act(t, p, ActTop)
	if p.Scroll() != 0 {
		t.Fatalf("home: %d", p.Scroll())
	}
}

func TestFooterVariants(t *testing.T) {
	foot := func(p *Panel) string {
		lines := p.View(env(), 100, 100)
		return term.StripANSI(lines[len(lines)-1])
	}
	short := answered("q", "short", 24)
	if got := foot(short); got != "  c to copy · f to fork · esc to close" {
		t.Errorf("short: %q", got)
	}
	long := answered("q", longAnswer(20), 24)
	if got := foot(long); got != "  ↑/↓ to scroll · c to copy · f to fork · esc to close" {
		t.Errorf("long: %q", got)
	}
	hist := answered("q", longAnswer(20), 24, Exchange{"old", "old answer"})
	if got := foot(hist); got != "  ↑/↓ to scroll · tab to browse · c to copy · f to fork · x to clear history · esc to close" {
		t.Errorf("history: %q", got)
	}
	noFork := answered("q", "short", 24)
	noFork.CanFork = false
	if got := foot(noFork); got != "  c to copy · esc to close" {
		t.Errorf("no fork: %q", got)
	}
	pending := New("sq", "q", true)
	pending.Rows = 24
	if got := foot(pending); got != "  esc to close" {
		t.Errorf("pending: %q", got)
	}
	if s := view(pending, 80, 100); !strings.Contains(s, "Answering…") {
		t.Errorf("pending body:\n%s", s)
	}
	act(t, short, ActCopy)
	if got := foot(short); got != "  Copied to clipboard · f to fork · esc to close" {
		t.Errorf("copied: %q", got)
	}
	e := env()
	e.Now = t0.Add(CopiedFor + time.Millisecond)
	lines := short.View(e, 100, 100)
	if got := term.StripANSI(lines[len(lines)-1]); got != "  c to copy · f to fork · esc to close" {
		t.Errorf("after 2 s: %q", got)
	}
	cmd := act(t, short, ActFork)
	if _, ok := cmd().(Fork); !ok || !short.Forking() {
		t.Fatal("fork intent")
	}
	if got := foot(short); got != "  Forking…" {
		t.Errorf("forking: %q", got)
	}
}

func TestBrowseAndClear(t *testing.T) {
	var e []Exchange
	for i := 1; i <= 7; i++ {
		e = append(e, Exchange{Question: "q" + strconv.Itoa(i), Answer: "answer " + strconv.Itoa(i)})
	}
	p := answered("current", longAnswer(20), 30, e...)
	s := view(p, 80, 100)
	for _, want := range []string{"(+2 earlier /btw)", "/btw q3", "/btw q7", "/btw current"} {
		if !strings.Contains(s, want) {
			t.Fatalf("missing %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "/btw q2") {
		t.Fatalf("q2 should be summarised:\n%s", s)
	}
	act(t, p, ActScrollDown)
	act(t, p, ActOlder)
	if p.Browsing() != 6 || p.Scroll() != 0 {
		t.Fatalf("older: browse %d scroll %d", p.Browsing(), p.Scroll())
	}
	s = view(p, 80, 100)
	if !strings.Contains(s, "answer 7") || strings.Contains(s, "line 1") || strings.Contains(s, "f to fork") {
		t.Fatalf("browsing q7:\n%s", s)
	}
	// [ stops at the fifth back.
	for range 10 {
		act(t, p, ActOlder)
	}
	if p.Browsing() != 2 {
		t.Fatalf("oldest listed: %d", p.Browsing())
	}
	// Tab wraps from the oldest to the current one.
	act(t, p, ActCycleOlder)
	if p.Browsing() != -1 {
		t.Fatalf("cycle wrap: %d", p.Browsing())
	}
	act(t, p, ActCycleNewer)
	if p.Browsing() != 2 {
		t.Fatalf("cycle back: %d", p.Browsing())
	}
	cmd := act(t, p, ActCopy)
	if c, ok := cmd().(Copy); !ok || c.Text != "answer 3" {
		t.Fatalf("copy while browsing: %+v", cmd())
	}
	act(t, p, ActNewer)
	if p.Browsing() != 3 {
		t.Fatalf("newer: %d", p.Browsing())
	}
	cmd = act(t, p, ActClearHistory)
	if c, ok := cmd().(ClearHistory); !ok || len(c.Exchanges) != 7 {
		t.Fatalf("clear intent %+v", cmd())
	}
	if len(p.Earlier) != 0 || p.Browsing() != -1 {
		t.Fatalf("after clear: %d earlier, browse %d", len(p.Earlier), p.Browsing())
	}
	if ok, _ := p.HandleAction(env(), ActClearHistory, "x"); ok {
		t.Fatal("x without history should type")
	}
	if s := view(p, 80, 100); strings.Contains(s, "earlier") || strings.Contains(s, "x to clear") {
		t.Fatalf("cleared view:\n%s", s)
	}
}

func TestCloseKeysAndShortScreen(t *testing.T) {
	p := answered("q", longAnswer(20), 24)
	for _, a := range []keymap.Action{ActClose, keymap.AppEscape, keymap.AppExit} {
		if cmd := act(t, p, a); cmd == nil {
			t.Fatalf("%s did not close", a)
		}
	}
	if ok, _ := p.Interrupt(env()); !ok {
		t.Fatal("ctrl+c did not close")
	}
	for _, k := range []string{"esc", "enter", "space"} {
		res := keymap.Default().Resolve([]keymap.Context{Context}, keyMsg(k), t0)
		if res.Action != ActClose && res.Action != keymap.AppEscape {
			t.Errorf("%s resolves to %q", k, res.Action)
		}
	}
	// Given fewer rows than it wants, the panel keeps the question, the
	// box and the footer.
	lines := p.View(env(), 80, 8)
	if len(lines) > 8 || !strings.Contains(term.StripANSI(lines[len(lines)-1]), "esc to close") {
		t.Fatalf("short view:\n%s", plain(lines))
	}
}

func keyMsg(k string) tea.KeyPressMsg {
	switch k {
	case "esc":
		return tea.KeyPressMsg{Code: tea.KeyEscape}
	case "enter":
		return tea.KeyPressMsg{Code: tea.KeyEnter}
	case "space":
		return tea.KeyPressMsg{Code: tea.KeySpace, Text: " "}
	}
	return tea.KeyPressMsg{Code: rune(k[0]), Text: k}
}

// Claude Code's retry row: "<label> · retrying in Ns · attempt N/M",
// then "retrying…" when the countdown is over.
func TestRetryRow(t *testing.T) {
	p := New("sq", "q", true)
	p.Started = t0
	p.Retry = &Retry{Attempt: 2, MaxRetries: 10, Status: 529, At: t0.Add(2500 * time.Millisecond)}
	if out := view(p, 80, 20); !strings.Contains(out, "API overloaded · retrying in 3s · attempt 2/10") {
		t.Fatalf("retry row:\n%s", out)
	}
	p.Retry = &Retry{Attempt: 1, MaxRetries: 10, Status: 429, At: t0}
	if out := view(p, 80, 20); !strings.Contains(out, "Rate limited · retrying… · attempt 1/10") {
		t.Fatalf("retry row:\n%s", out)
	}
	p.Retry = nil
	if out := view(p, 80, 20); !strings.Contains(out, "Answering…") {
		t.Fatalf("answering:\n%s", out)
	}
}

// CMD-81: the 2.1.341 pane at 50 columns (live captures under
// docs/cc-parity/captures/cc-2.1.341/btw-pane): a ▔ rule; the answer
// wraps at w − 6 after its 4-column indent; the question is cut at
// w − 11; the footer word-wraps within w − 4; while scrolled, ↑ and ↓ sit
// in the last column; a waiting request adds Claude Code's note.
func TestPaneLayout341(t *testing.T) {
	q := "qqqq wwww eeee rrrr tttt yyyy uuuu iiii oooo pppp aaaa ssss dddd"
	p := answered(q, strings.Repeat("abc ", 11)+"ab zz", 40, Exchange{"x1", "a1"}, Exchange{"x2", "a2"})
	got := strings.Split(view(p, 50, 100), "\n")
	want := []string{
		strings.Repeat("▔", 50),
		"  /btw x1",
		"  /btw x2",
		"  /btw qqqq wwww eeee rrrr tttt yyyy uuuu iii…",
		"",
		"    abc abc abc abc abc abc abc abc abc abc abc",
		"    ab zz",
		"",
		"  tab to browse · c to copy · f to fork · x to",
		"  clear history · esc to close",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	// At 54 columns "clear" fits on the first footer row (live).
	if g := strings.Split(view(p, 54, 100), "\n"); g[len(g)-2] != "  tab to browse · c to copy · f to fork · x to clear" {
		t.Fatalf("54 columns: %q", g[len(g)-2])
	}

	p.Waiting = true
	got = strings.Split(view(p, 120, 100), "\n")
	if n := len(got); got[n-3] != "  "+WaitingNote || got[n-2] != "" || got[n-4] != "" {
		t.Fatalf("waiting note:\n%s", strings.Join(got, "\n"))
	}

	long := answered("q", longAnswer(30), 40)
	long.View(env(), 60, 100)
	act(t, long, ActScrollDown)
	rows := strings.Split(view(long, 60, 100), "\n")
	first, last := rows[3], rows[len(rows)-3]
	if !strings.HasSuffix(first, "↑") || term.Width(first) != 60 || !strings.HasSuffix(last, "↓") || term.Width(last) != 60 {
		t.Fatalf("arrows: %q / %q", first, last)
	}
}

// TestAgentsHint: while Claude Code's background service holds the
// session, the pane's footer ends with the agents hint (2.1.341 live:
// `c to copy · f to fork · esc to close · ← for agents`), the count
// form keeps its colours, and ← reports
// Agents only when LeftAgents is set.
func TestAgentsHint(t *testing.T) {
	foot := func(p *Panel, w int) []string {
		lines := p.View(env(), w, 100)
		var rows []string
		for _, l := range lines[len(lines)-2:] {
			rows = append(rows, term.StripANSI(l))
		}
		return rows
	}
	p := answered("q", "short", 24)
	p.Agents = []Seg{{"← for agents", theme.Subtle}}
	if got := foot(p, 100)[1]; got != "  c to copy · f to fork · esc to close · ← for agents" {
		t.Errorf("for agents: %q", got)
	}
	if got := term.StripANSI(p.Hint(env())); got != "c to copy · f to fork · esc to close · ← for agents" {
		t.Errorf("hint: %q", got)
	}
	p.Agents = []Seg{{"← ", theme.Subtle}, {"2", theme.Warning}, {" agents", theme.Subtle}}
	if got := foot(p, 100)[1]; got != "  c to copy · f to fork · esc to close · ← 2 agents" {
		t.Errorf("count: %q", got)
	}
	if h := p.Hint(env()); !strings.Contains(h, env().Theme.Render(theme.Warning, "2")) {
		t.Errorf("count colour: %q", h)
	}
	// Narrow: the hint wraps as prose.
	if got := foot(p, 44); got[0] != "  c to copy · f to fork · esc to close · ←" || got[1] != "  2 agents" {
		t.Errorf("wrapped: %q", got)
	}
	if ok, cmd := p.HandleKey(env(), tea.KeyPressMsg{Code: tea.KeyLeft}); !ok || cmd != nil {
		t.Errorf("← without LeftAgents: %v %v", ok, cmd)
	}
	p.LeftAgents = true
	if ok, cmd := p.HandleKey(env(), tea.KeyPressMsg{Code: tea.KeyLeft}); !ok || cmd == nil {
		t.Fatal("← not taken")
	} else if _, isAgents := cmd().(Agents); !isAgents {
		t.Errorf("← intent: %#v", cmd())
	}
}

// CMD-130 (Claude Code 2.1.353, live:
// docs/cc-parity/captures/cc-2.1.353/btw): `Answering…` stays while the
// answer streams, its glyph in the text colour and its label in the
// terminal's; an empty reply is `✘ No response received` in the error
// colour; a synthetic answer can be copied but not forked.
func TestWaitingEmptyAndSynthetic353(t *testing.T) {
	p := New("sq", "q", true)
	p.Rows, p.Started = 24, t0
	p.Delta("partial text")
	s := view(p, 80, 100)
	if !strings.Contains(s, "Answering…") || strings.Contains(s, "partial text") || strings.Contains(s, "c to copy") {
		t.Fatalf("streaming:\n%s", s)
	}
	th := theme.Default()
	raw := strings.Join(p.View(env(), 80, 100), "\n")
	if !strings.Contains(raw, th.Render(theme.TextStrong, term.Unicode.Spinner[0])+" Answering…") {
		t.Fatalf("spinner row colours:\n%q", raw)
	}
	p = New("sq", "q", true)
	p.Rows = 24
	p.Finish("", "m", "")
	raw = strings.Join(p.View(env(), 80, 100), "\n")
	if !strings.Contains(raw, "    "+th.Render(theme.Error, "✘")+" "+th.Render(theme.Error, "No response received")) {
		t.Fatalf("empty reply:\n%q", raw)
	}
	if s := plain(p.View(env(), 80, 100)); strings.Contains(s, "c to copy") || strings.Contains(s, "f to fork") {
		t.Fatalf("empty reply offers copy or fork:\n%s", s)
	}

	q := New("sq", "q", true)
	q.Rows, q.Synthetic = 24, true
	q.Finish("(API error: 400 stub says no)", "m", "")
	lines := q.View(env(), 100, 100)
	if got := term.StripANSI(lines[len(lines)-1]); got != "  c to copy · esc to close" {
		t.Fatalf("synthetic footer %q", got)
	}
	if _, cmd := q.HandleAction(env(), ActFork, ""); cmd != nil || q.Forking() {
		t.Fatal("a synthetic answer forked")
	}

	// The app's renderer draws the answer, indented 4.
	m := answered("q", "**bold**", 24)
	m.Markdown = func(text string, w int) []string { return []string{"W" + strconv.Itoa(w), "", text} }
	if s := view(m, 80, 100); !strings.Contains(s, "\n    W74\n\n    **bold**\n") {
		t.Fatalf("markdown hook:\n%s", s)
	}
}
