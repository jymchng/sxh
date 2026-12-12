package composer

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// The mid-input "/" command menu as Claude Code 2.1.341's fullscreen
// renderer (COMP-15): every case of
// docs/cc-parity/captures/cc-2.1.341/midinput-slash/NOTES.md.

func midCommands() []MenuItem {
	return []MenuItem{
		{Name: "cd"}, {Name: "copy"}, {Name: "clear", Aliases: []string{"reset", "new"}}, {Name: "color"},
		{Name: "config"}, {Name: "compact"}, {Name: "context"}, {Name: "effort"},
		{Name: "exit", Aliases: []string{"quit"}}, {Name: "goal"}, {Name: "add-dir"}, {Name: "resume"},
		{Name: "simplify"}, {Name: "status"}, {Name: "statusline"},
		{Name: "usage", Aliases: []string{"cost", "stats"}, Description: "Show session cost, plan usage, and activity stats"},
		{Name: "rewind", Unavailable: "needs checkpoints"},
	}
}

func midModel(t *testing.T) *Model {
	t.Helper()
	m := newTest(t)
	m.opts.Commands = midCommands
	return m
}

// midRows is the open mid-input menu ("" when another menu or none is
// open).
func midRows(m *Model) string {
	if !m.MenuOpen() {
		return ""
	}
	t := m.activeToken()
	if t.kind != menuSlashMid {
		return ""
	}
	var out []string
	for _, r := range m.rowsFor(t) {
		out = append(out, r.label)
	}
	return strings.Join(out, " ")
}

func TestMidSlashTriggerAndMatches(t *testing.T) {
	cases := []struct{ in, want string }{
		// Also after a leading slash command, and on a later line.
		{"/goal finish the task /us", "/usage"},
		{"/goal /us", "/usage"},
		{"/us /us", "/usage"},
		{"please check /us", "/usage"},
		{"line one\n/us", "/usage"},
		{" /us", "/usage"},
		{"x\t/us", "/usage"},
		// Case-insensitive prefix of a name, in the leading menu's order.
		{"x /USa", "/usage"},
		{"x /sim", "/simplify"},
		{"fix it /co", "/copy /color /config /compact /context"},
		// A full name shows only with a longer name beside it.
		{"x /usage", ""},
		{"x /status", "/status /statusline"},
		// No alias, no bare "/", no fuzzy match, no "No commands match".
		{"x /qui", ""},
		{"x /cos", ""},
		{"x /", ""},
		{"x /sge", ""},
		{"x /zz", ""},
		// Commands this daemon cannot run are not listed.
		{"x /rew", ""},
		// The "/" starts a line or follows whitespace; the word ends the
		// text before the caret.
		{"a/us", ""},
		{"x /us ", ""},
		{"x /us more", ""},
		// Paths.
		{"x /tmp/us", ""},
		{"x /us.x", ""},
		{"x /us/", ""},
		{"see ./src/x", ""},
	}
	for _, c := range cases {
		m := midModel(t)
		if strings.ContainsAny(c.in, "\n\t") {
			m.SetValue(c.in)
		} else {
			typeText(m, c.in)
		}
		if got := midRows(m); got != c.want {
			t.Errorf("%q: rows %q, want %q", c.in, got, c.want)
		}
		if c.want == "" && strings.Contains(c.in, " /") && m.MenuOpen() && m.activeToken().kind != menuSlash {
			t.Errorf("%q: a menu is open", c.in)
		}
		if v := m.SlashMenuView(100); c.want == "" && len(v) > 0 {
			t.Errorf("%q: overlay %q", c.in, stripAll(v))
		}
	}
	// The first token is the leading menu's, with or without text after.
	m := midModel(t)
	typeText(m, "/us")
	if k := m.activeToken().kind; k != menuSlash {
		t.Fatalf("/us: kind %v", k)
	}
	m.SetValue(" more")
	press(m, "home")
	typeText(m, "/us")
	if m.Value() != "/us more" || m.MenuOpen() {
		t.Fatalf("%q: menu open %v", m.Value(), m.MenuOpen())
	}
}

// Claude Code works the menu out when the text changes, from the word at
// the caret; moving the caret keeps what the last edit showed.
func TestMidSlashCaret(t *testing.T) {
	// "x /us", caret at Home: the menu stays; Tab closes it and changes
	// nothing.
	m := midModel(t)
	typeText(m, "x /us")
	press(m, "home")
	if got := midRows(m); got != "/usage" {
		t.Fatalf("caret at Home: rows %q", got)
	}
	m.Do(ActionMenuAccept)
	if m.Value() != "x /us" || m.MenuOpen() {
		t.Fatalf("Tab at Home: %q open %v", m.Value(), m.MenuOpen())
	}
	// Down still selects there; Enter sends the prompt as typed.
	m = midModel(t)
	typeText(m, "x /us")
	press(m, "home")
	m.Do(ActionMenuNext)
	if v := strings.Join(stripAll(m.SlashMenuView(100)), "\n"); !strings.Contains(v, "❯ /usage") {
		t.Fatalf("Down at Home: %q", v)
	}
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Text != "x /us" {
		t.Fatalf("Down, Enter at Home: %+v, value %q", r.Submit, m.Value())
	}
	// "x /us more" typed to its end, the caret back after "/us": none.
	m = midModel(t)
	typeText(m, "x /us more")
	press(m, "left", "left", "left", "left", "left")
	if m.MenuOpen() {
		t.Fatal("x /us more, caret after /us: menu open")
	}
	// "/us" typed before " more": the menu opens, and Tab keeps one space.
	m = midModel(t)
	m.SetValue("x  more")
	press(m, "left", "left", "left", "left", "left")
	typeText(m, "/us")
	if got := midRows(m); got != "/usage" {
		t.Fatalf("/us typed before more: rows %q", got)
	}
	m.Do(ActionMenuAccept)
	if m.Value() != "x /usage more" || m.Cursor() != 9 {
		t.Fatalf("Tab: %q caret %d", m.Value(), m.Cursor())
	}
	// A letter typed inside the word: the whole word is the query.
	m = midModel(t)
	typeText(m, "x /usg")
	press(m, "left")
	typeText(m, "a")
	if got := midRows(m); got != "/usage" {
		t.Fatalf("x /usa|g: rows %q", got)
	}
	m = midModel(t)
	typeText(m, "x /us")
	press(m, "left", "left")
	typeText(m, "c")
	if m.Value() != "x /cus" || m.MenuOpen() {
		t.Fatalf("%q: open %v", m.Value(), m.MenuOpen())
	}
	// The caret inside the word: Tab completes. Before the "/": it does
	// not.
	m = midModel(t)
	typeText(m, "x /us")
	press(m, "left")
	m.Do(ActionMenuAccept)
	if m.Value() != "x /usage " {
		t.Fatalf("Tab inside the word: %q", m.Value())
	}
	m = midModel(t)
	typeText(m, "x /us")
	press(m, "left", "left", "left")
	if got := midRows(m); got != "/usage" {
		t.Fatalf("caret before the slash: rows %q", got)
	}
	m.Do(ActionMenuAccept)
	if m.Value() != "x /us" || m.MenuOpen() {
		t.Fatalf("Tab before the slash: %q open %v", m.Value(), m.MenuOpen())
	}
	// Text typed elsewhere closes it.
	m = midModel(t)
	typeText(m, "x /us")
	press(m, "home")
	typeText(m, "y")
	if m.Value() != "yx /us" || m.MenuOpen() {
		t.Fatalf("%q: open %v", m.Value(), m.MenuOpen())
	}
}

func TestMidSlashNoRowSelected(t *testing.T) {
	m := midModel(t)
	typeText(m, "fix it /co")
	for _, v := range [][]string{m.SlashMenuView(100), m.MenuView(100, 10)} {
		s := strings.Join(stripAll(v), "\n")
		if !strings.Contains(s, "/copy") || strings.Contains(s, "❯") {
			t.Fatalf("menu opened with a row selected: %q", s)
		}
	}
	if _, _, ok := m.selectedRow(); ok {
		t.Fatal("a row is selected")
	}
	m.Do(ActionMenuNext)
	if r, _, ok := m.selectedRow(); !ok || r.label != "/copy" {
		t.Fatalf("Down: %q %v", r.label, ok)
	}
	if s := strings.Join(stripAll(m.SlashMenuView(100)), "\n"); !strings.Contains(s, "❯ /copy") {
		t.Fatalf("Down: %q", s)
	}
	m = midModel(t)
	typeText(m, "fix it /co")
	m.Do(ActionMenuPrev)
	if r, _, ok := m.selectedRow(); !ok || r.label != "/context" {
		t.Fatalf("Up: %q %v", r.label, ok)
	}
	// After a leading command too.
	m = midModel(t)
	typeText(m, "/goal x /us")
	m.Do(ActionMenuPrev)
	if r, _, ok := m.selectedRow(); !ok || r.label != "/usage" {
		t.Fatalf("/goal x /us Up: %q %v", r.label, ok)
	}
}

func TestMidSlashKeys(t *testing.T) {
	// Enter with no row selected sends the prompt as typed.
	m := midModel(t)
	typeText(m, "fix it /us")
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Text != "fix it /us" || r.Submit.Command != "" {
		t.Fatalf("Enter: %+v, value %q", r.Submit, m.Value())
	}
	// And runs a leading command as typed.
	m = midModel(t)
	m.opts.IsCommand = func(n string) bool { return n == "goal" }
	typeText(m, "/goal finish the task /us")
	if r := m.Do(ActionSubmit); r.Submit == nil || r.Submit.Command != "goal" || r.Submit.Args != "finish the task /us" {
		t.Fatalf("Enter after /goal: %+v", r.Submit)
	}
	// Tab completes the first row and adds one space.
	for in, want := range map[string]string{
		"fix /us":                   "fix /usage ",
		"/goal x /us":               "/goal x /usage ",
		"/goal finish the task /us": "/goal finish the task /usage ",
		"fix it /co":                "fix it /copy ",
		"x /USa":                    "x /usage ",
	} {
		m = midModel(t)
		typeText(m, in)
		if r := m.Do(ActionMenuAccept); !r.Handled || m.Value() != want || m.Cursor() != len([]rune(want)) {
			t.Fatalf("%q Tab: %q caret %d", in, m.Value(), m.Cursor())
		}
		if m.MenuOpen() {
			t.Fatalf("%q Tab: the menu is still open", in)
		}
	}
	// Tab completes the selected row.
	m = midModel(t)
	typeText(m, "fix it /co")
	m.Do(ActionMenuNext)
	m.Do(ActionMenuNext)
	m.Do(ActionMenuAccept)
	if m.Value() != "fix it /color " {
		t.Fatalf("Down Down Tab: %q", m.Value())
	}
	// Down then Enter completes and does not send.
	m = midModel(t)
	typeText(m, "fix it /us")
	m.Do(ActionMenuNext)
	if r := m.Do(ActionSubmit); r.Submit != nil || !r.Handled || m.Value() != "fix it /usage " {
		t.Fatalf("Down Enter: %+v, value %q", r.Submit, m.Value())
	}
	// Esc closes; typing reopens.
	m = midModel(t)
	typeText(m, "fix /u")
	if r := m.Do(ActionMenuDismiss); !r.Handled || m.MenuOpen() || m.Value() != "fix /u" {
		t.Fatalf("Esc: open %v value %q", m.MenuOpen(), m.Value())
	}
	typeText(m, "s")
	if got := midRows(m); got != "/usage" {
		t.Fatalf("typing after Esc: rows %q", got)
	}
}

// Deleting the word down to a bare "/" keeps an open menu open, with
// every command in the leading menu's order; a bare "/" typed, or
// reached with the menu closed, shows nothing.
func TestMidSlashBareAfterDelete(t *testing.T) {
	m := midModel(t)
	typeText(m, "x /u")
	press(m, "backspace")
	lead := midModel(t)
	typeText(lead, "/")
	var want []string
	for _, r := range lead.rowsFor(lead.activeToken()) {
		want = append(want, r.label)
	}
	if got := midRows(m); got != strings.Join(want, " ") || len(want) != len(midCommands())-1 {
		t.Fatalf("x /u, Backspace: rows %q, want %q", got, want)
	}
	if _, _, ok := m.selectedRow(); ok {
		t.Fatal("a row is selected")
	}
	m.Do(ActionMenuNext)
	m.Do(ActionMenuAccept)
	if m.Value() != "x "+want[0]+" " {
		t.Fatalf("Down Tab: %q", m.Value())
	}
	m = midModel(t)
	typeText(m, "x /zz")
	press(m, "backspace", "backspace")
	if m.Value() != "x /" || m.MenuOpen() {
		t.Fatalf("x /zz, Backspace twice: %q open %v", m.Value(), m.MenuOpen())
	}
	// A menu left open by a sent prompt does not count.
	m = midModel(t)
	typeText(m, "fix it /us")
	if r := m.Do(ActionSubmit); r.Submit == nil {
		t.Fatal("not sent")
	}
	m.SetValue("")
	typeText(m, "x /")
	if m.MenuOpen() {
		t.Fatal("x / after a sent prompt: menu open")
	}
	m = midModel(t)
	typeText(m, "/goal /u")
	press(m, "backspace")
	if got := midRows(m); got == "" {
		t.Fatal("/goal /u, Backspace: no menu")
	}
}

// The argument values of a command, the "@" list and the mid-input menu
// (live, Claude Code 2.1.341).
func TestMidSlashAndArguments(t *testing.T) {
	args := func(draft string) ArgList {
		name, rest, _ := strings.Cut(draft, " ")
		switch name {
		case "/effort":
			l := ArgList{Query: rest}
			for _, v := range []string{"low", "medium", "high"} {
				if strings.HasPrefix(v, rest) {
					l.Rows = append(l.Rows, ArgRow{Label: v, Replacement: "/effort " + v})
				}
			}
			return l
		case "/add-dir", "/cd", "/resume":
			l := ArgList{Own: true, SelectFirst: true}
			if rest == "/us" && name != "/resume" {
				l.Rows = []ArgRow{{Label: "usr/", Desc: "directory", Replacement: name + " /usr/", Partial: true}}
			}
			return l
		}
		return ArgList{}
	}
	kindOf := func(in string) (menuKind, string) {
		m := midModel(t)
		m.SetCommandArgs(args)
		typeText(m, in)
		if !m.MenuOpen() {
			return menuNone, ""
		}
		tok := m.activeToken()
		var out []string
		for _, r := range m.rowsFor(tok) {
			out = append(out, r.label)
		}
		return tok.kind, strings.Join(out, " ")
	}
	cases := []struct {
		in   string
		kind menuKind
		rows string
	}{
		{"/effort lo", menuArg, "low"},
		{"/effort ", menuArg, "low medium high"},
		{"/effort /us", menuSlashMid, "/usage"},
		{"/effort lo /us", menuSlashMid, "/usage"},
		{"/effort /co", menuSlashMid, "/copy /color /config /compact /context"},
		{"/effort /", menuNone, ""},
		{"/effort /zz", menuNone, ""},
		{"/goal x /us", menuSlashMid, "/usage"},
		// A directory or a session title: never the command menu.
		{"/add-dir /us", menuArg, "usr/"},
		{"/add-dir /co", menuNone, ""},
		{"/add-dir x /us", menuNone, ""},
		{"/cd /us", menuArg, "usr/"},
		{"/cd x /us", menuNone, ""},
		{"/resume /us", menuNone, ""},
		{"/resume x /us", menuNone, ""},
	}
	for _, c := range cases {
		if k, rows := kindOf(c.in); k != c.kind || rows != c.rows {
			t.Errorf("%q: kind %v rows %q, want %v %q", c.in, k, rows, c.kind, c.rows)
		}
	}
	// Tab after a command with argument values.
	m := midModel(t)
	m.SetCommandArgs(args)
	typeText(m, "/effort lo /us")
	m.Do(ActionMenuAccept)
	if m.Value() != "/effort lo /usage " {
		t.Fatalf("/effort lo /us Tab: %q", m.Value())
	}
	// "@" then "/word": the command menu; "/word" then "@": the "@" list.
	m = midModel(t)
	typeText(m, "/goal @RE /us")
	if got := midRows(m); got != "/usage" {
		t.Fatalf("/goal @RE /us: rows %q", got)
	}
	if _, ok := m.MentionQuery(); ok {
		t.Fatal("/goal @RE /us: a mention query")
	}
	m = midModel(t)
	typeText(m, "x /us @RE")
	if q, ok := m.MentionQuery(); !ok || q != "RE" || midRows(m) != "" {
		t.Fatalf("x /us @RE: mention %q %v, mid rows %q", q, ok, midRows(m))
	}
	// An "@" typed before a "/word" is the edit's token.
	m = midModel(t)
	m.SetValue("x  /us")
	press(m, "left", "left", "left", "left")
	typeText(m, "@RE")
	if q, ok := m.MentionQuery(); !ok || q != "RE" || midRows(m) != "" {
		t.Fatalf("x @RE| /us: mention %q %v, mid rows %q", q, ok, midRows(m))
	}
}

// Nothing dim follows the caret (the fullscreen renderer has no ghost
// text mid-input).
func TestMidSlashNoGhost(t *testing.T) {
	m := midModel(t)
	typeText(m, "please check /us")
	lines, _, _ := m.View(60, 3)
	if got := strings.TrimRight(ansi.Strip(lines[0]), " "); !strings.HasSuffix(got, "please check /us") {
		t.Fatalf("input row %q", got)
	}
}
