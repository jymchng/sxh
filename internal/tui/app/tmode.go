package app

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Transcript mode (ctrl+o; TERM-08, design §1.4.4, captures tui/12 and
// claude-code/25): the whole conversation expanded, with `HH:MM:SS ·
// model` stamps, search, prompt jumps, print to scrollback and $EDITOR.
// It is a full-screen dialog (dialogs.Screen) over the same transcript
// model, whose normal-mode scroll position is restored on exit.

const tmodeID = "transcript-mode"

// swallowWindow: a navigation letter typed this soon after leaving
// transcript mode was meant for it and must not land in the composer.
const swallowWindow = 250 * time.Millisecond

type transcriptMode struct {
	m       *Model
	saved   transcript.ScrollPos
	showAll bool
	help    bool
	// searching: the `/` prompt is open; query is its text.
	searching bool
	query     []rune
	prevQuery string
}

func init() {
	// alt+{ / alt+} jump between prompts in the normal view too.
	keymap.RegisterAction(keymap.ActionInfo{Name: actPrevPrompt, Description: "Scroll to the previous prompt"})
	keymap.RegisterAction(keymap.ActionInfo{Name: actNextPrompt, Description: "Scroll to the next prompt"})
	keymap.RegisterBinding(keymap.Binding{Context: keymap.Global, Keys: "alt+{", Action: actPrevPrompt})
	keymap.RegisterBinding(keymap.Binding{Context: keymap.Global, Keys: "alt+}", Action: actNextPrompt})
	RegisterActionHandler(actPrevPrompt, func(m *Model, _ string) tea.Cmd { m.tr.PrevPrompt(); return nil })
	RegisterActionHandler(actNextPrompt, func(m *Model, _ string) tea.Cmd { m.tr.NextPrompt(); return nil })
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case tmEditorReadyMsg, tmEditorDoneMsg, printDoneMsg:
			return handleTmodeMsg
		}
		return nil
	})
}

const (
	actPrevPrompt keymap.Action = "scroll:prevPrompt"
	actNextPrompt keymap.Action = "scroll:nextPrompt"
)

// Keyboard selection in transcript mode (TERM-07, A11Y-05): Shift+arrows
// and Shift+Home/End extend a selection from the last row in view; `y`
// or ctrl+shift+c copies it, esc drops it.
const (
	actSelUp    keymap.Action = "transcript:selectUp"
	actSelDown  keymap.Action = "transcript:selectDown"
	actSelLeft  keymap.Action = "transcript:selectLeft"
	actSelRight keymap.Action = "transcript:selectRight"
	actSelHome  keymap.Action = "transcript:selectHome"
	actSelEnd   keymap.Action = "transcript:selectEnd"
)

var selMoves = map[keymap.Action]transcript.SelMove{
	actSelUp: transcript.SelUp, actSelDown: transcript.SelDown, actSelLeft: transcript.SelLeft,
	actSelRight: transcript.SelRight, actSelHome: transcript.SelHome, actSelEnd: transcript.SelEnd,
}

func init() {
	for _, b := range []struct {
		a         keymap.Action
		key, desc string
	}{
		{actSelUp, "shift+up", "Extend the selection up a row"},
		{actSelDown, "shift+down", "Extend the selection down a row"},
		{actSelLeft, "shift+left", "Extend the selection left a cell"},
		{actSelRight, "shift+right", "Extend the selection right a cell"},
		{actSelHome, "shift+home", "Extend the selection to the start of the row"},
		{actSelEnd, "shift+end", "Extend the selection to the end of the row"},
	} {
		keymap.RegisterAction(keymap.ActionInfo{Name: b.a, Description: b.desc})
		keymap.RegisterBinding(keymap.Binding{Context: keymap.Transcript, Keys: b.key, Action: b.a})
	}
}

// inTranscriptMode reports whether transcript mode is open.
func (m *Model) inTranscriptMode() bool { return m.dlg.Get(tmodeID) != nil }

// toggleTranscriptMode opens or leaves transcript mode.
func (m *Model) toggleTranscriptMode() tea.Cmd {
	if d, ok := m.dlg.Get(tmodeID).(*transcriptMode); ok {
		d.leave()
		return nil
	}
	t := &transcriptMode{m: m, saved: m.tr.Scroll()}
	m.verbose = true
	m.tr.ClearSelection()
	m.tr.Bottom()
	m.dlg.Push(t)
	m.comp.CloseMenu()
	if !m.ti.interceptor {
		m.ti.interceptor = true
		m.comp.AddInterceptor(func(_ *composer.Model, msg tea.KeyPressMsg) (composer.Result, bool) {
			return composer.Result{}, m.swallow(msg)
		})
	}
	return nil
}

// leave closes transcript mode and restores the normal view's position.
func (t *transcriptMode) leave() {
	m := t.m
	m.dlg.Remove(tmodeID)
	m.verbose = false
	m.tr.Search("")
	m.tr.ClearSelection()
	m.tr.SetScroll(t.saved)
	m.ti.leftAt = m.now
}

// swallow drops a navigation letter typed right after leaving transcript
// mode (the CC pitfall in TERM-08).
func (m *Model) swallow(msg tea.KeyPressMsg) bool {
	if m.ti.leftAt.IsZero() || m.now.Sub(m.ti.leftAt) >= swallowWindow || msg.Mod&^tea.ModShift != 0 {
		return false
	}
	switch msg.Text {
	case "q", "j", "k", "g", "G", "b", " ", "n", "N", "{", "}", "[", "v", "/", "?", "y":
		m.ti.leftAt = time.Time{}
		return true
	}
	return false
}

func (t *transcriptMode) ID() string                   { return tmodeID }
func (t *transcriptMode) Placement() dialogs.Placement { return dialogs.Screen }
func (t *transcriptMode) Modal() bool                  { return true }
func (t *transcriptMode) Contexts() []keymap.Context   { return []keymap.Context{keymap.Transcript} }
func (t *transcriptMode) Height(env dialogs.Env, w int) int {
	return 0 // full screen
}

func (t *transcriptMode) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

func (t *transcriptMode) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	m := t.m
	if t.searching {
		if a == keymap.TranscriptExit && key == "esc" {
			t.searching = false
			m.tr.Search(t.prevQuery)
			return true, nil
		}
		return false, nil // typed into the search prompt
	}
	if t.help && a != keymap.TranscriptHelp && a != keymap.TranscriptExit {
		t.help = false
	}
	if mv, ok := selMoves[a]; ok {
		if !m.tr.ExtendSelection(mv) {
			m.toasts.Show("Nothing to select", m.now, 2*time.Second)
		}
		return true, nil
	}
	switch a {
	case keymap.TranscriptExit:
		if t.help {
			t.help = false
			return true, nil
		}
		if key == "esc" && m.tr.HasSelection() {
			m.tr.ClearSelection()
			return true, nil
		}
		if key == "esc" && m.tr.Query() != "" {
			m.tr.Search("")
			return true, nil
		}
		t.leave()
	case keymap.TranscriptScrollUp:
		m.tr.ScrollBy(-1)
	case keymap.TranscriptScrollDown:
		m.tr.ScrollBy(1)
	case keymap.TranscriptHalfPageUp, keymap.ScrollHalfPageUp:
		m.tr.PageUp()
	case keymap.TranscriptHalfPageDown, keymap.ScrollHalfPageDown:
		m.tr.PageDown()
	case keymap.TranscriptPageUp:
		m.tr.PageFullUp()
	case keymap.TranscriptPageDown:
		m.tr.PageFullDown()
	case keymap.TranscriptTop, keymap.ScrollTop:
		m.tr.Top()
	case keymap.TranscriptBottom, keymap.ScrollBottom:
		m.tr.Bottom()
	case keymap.TranscriptPrevPrompt, actPrevPrompt:
		m.tr.PrevPrompt()
	case keymap.TranscriptNextPrompt, actNextPrompt:
		m.tr.NextPrompt()
	case keymap.TranscriptSearch:
		t.searching, t.prevQuery, t.query = true, m.tr.Query(), nil
	case keymap.TranscriptNextMatch:
		if !m.tr.NextMatch() && m.tr.Query() != "" {
			m.toasts.Show("No matches for "+m.tr.Query(), m.now, 2*time.Second)
		}
	case keymap.TranscriptPrevMatch:
		if !m.tr.PrevMatch() && m.tr.Query() != "" {
			m.toasts.Show("No matches for "+m.tr.Query(), m.now, 2*time.Second)
		}
	case keymap.TranscriptPrint:
		return true, m.printToScrollback()
	case keymap.TranscriptOpenInEditor:
		return true, m.openInEditor()
	case keymap.TranscriptToggleShowAll:
		t.showAll = !t.showAll
	case keymap.TranscriptHelp:
		t.help = !t.help
	case keymap.TranscriptCopyItem, keymap.SelectionCopy:
		return true, m.copySelection()
	case keymap.AppToggleTranscript:
		t.leave()
	default:
		return false, nil
	}
	return true, nil
}

func (t *transcriptMode) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if !t.searching {
		return true, nil // other keys do nothing here (never reach the composer)
	}
	m := t.m
	switch msg.String() {
	case "enter":
		t.searching = false
		if n := m.tr.Search(string(t.query)); n == 0 && len(t.query) > 0 {
			m.toasts.Show("No matches for "+term.Sanitize(string(t.query), term.Inline), m.now, 3*time.Second)
		}
		return true, nil
	case "esc", "ctrl+c", "ctrl+g":
		t.searching = false
		m.tr.Search(t.prevQuery)
		return true, nil
	case "backspace", "ctrl+h":
		if len(t.query) == 0 {
			t.searching = false
			m.tr.Search(t.prevQuery)
			return true, nil
		}
		t.query = t.query[:len(t.query)-1]
	case "ctrl+u":
		t.query = nil
	default:
		if msg.Text == "" {
			return true, nil
		}
		t.query = append(t.query, []rune(term.Sanitize(msg.Text, term.Inline))...)
	}
	m.tr.Search(string(t.query)) // incremental
	return true, nil
}

// Paste appends pasted text to the search prompt (one line).
func (t *transcriptMode) Paste(s string) bool {
	if !t.searching {
		return false
	}
	t.query = append(t.query, []rune(strings.Join(strings.Fields(term.Sanitize(s, term.Inline)), " "))...)
	t.m.tr.Search(string(t.query))
	return true
}

// View draws the transcript expanded over all rows but two: a rule and
// the footer (or the search prompt, or three rows of keys with `?`).
func (t *transcriptMode) View(env dialogs.Env, w, h int) []string {
	m := t.m
	var bottom []string
	switch {
	case t.help:
		bottom = t.helpRows(w)
	case t.searching:
		bottom = []string{t.searchRow(w)}
	default:
		bottom = []string{t.footer(w)}
	}
	rule := m.th.Render(theme.Rule, layout.Rule(w, m.g.Rule))
	// Rows under the transcript (the sandbox's violations).
	var tail []string
	for _, fn := range tmodeTails {
		tail = append(tail, fn(m, w)...)
	}
	if len(tail) > h/2 {
		tail = nil
	}
	transH := max(h-1-len(bottom)-len(tail), 1)
	o := m.trOptions()
	o.Detailed, o.ShowAll, o.Focus = true, t.showAll, false
	rows := m.tr.View(m.s, w, transH, o)
	out := append(append(append(rows, tail...), rule), bottom...)
	return layout.Fit(out, w, h)
}

// tmodeTails render rows between the transcript and the rule of
// transcript mode (register from init()).
var tmodeTails []func(m *Model, w int) []string

// footer: "  Showing detailed transcript · ctrl+o to toggle · ctrl+e to
// show all · ? for shortcuts" (tui/12, TERM-08), the match counter right.
func (t *transcriptMode) footer(w int) string {
	m := t.m
	sep := " " + m.g.Sep + " "
	all := "ctrl+e to show all"
	if t.showAll {
		all = "ctrl+e to collapse"
	}
	parts := []string{"Showing detailed transcript", "ctrl+o to toggle", all,
		"v to " + m.editorHint(), "? for shortcuts"}
	right := ""
	if q := m.tr.Query(); q != "" {
		cur, total := m.tr.Matches()
		right = fmt.Sprintf("/%s %d/%d", term.Truncate(term.Sanitize(q, term.Inline), 20), cur, total)
	}
	if toast := m.toasts.Current(m.now); toast != "" {
		parts = []string{toast}
	}
	for len(parts) > 1 && term.Width("  "+strings.Join(parts, sep))+term.Width(right)+2 > w {
		parts = parts[:len(parts)-1]
	}
	left := "  " + strings.Join(parts, sep)
	return m.th.Render(theme.Subtle, layout.JoinRight(left, right, w, 1, 2))
}

// searchRow is the `/query` prompt with the live match counter.
func (t *transcriptMode) searchRow(w int) string {
	m := t.m
	cur, total := m.tr.Matches()
	right := ""
	if len(t.query) > 0 {
		right = fmt.Sprintf("%d/%d", cur, total)
		if total == 0 {
			right = "no matches"
		}
	}
	q := term.Sanitize(string(t.query), term.Inline)
	left := "  /" + q
	if lw := w - term.Width(right) - 3; term.Width(left) > lw {
		left = "  /" + ansi.TruncateLeft(q, term.Width(q)-max(lw-3, 1), "")
	}
	return layout.JoinRight(m.th.Render(theme.TextStrong, left)+m.th.Render(theme.Subtle, "█"), m.th.Render(theme.Subtle, right), w, 1, 2)
}

// helpRows are the three columns of claude-code/25, from the effective
// bindings (so a rebinding shows).
func (t *transcriptMode) helpRows(w int) []string {
	m := t.m
	k := func(alt string, as ...keymap.Action) string {
		var keys []string
		for _, a := range as {
			if ks := m.keys.KeysFor(keymap.Transcript, a); len(ks) > 0 {
				keys = append(keys, keymap.FormatKeys(ks[0]))
			}
		}
		if len(keys) == 0 {
			return alt
		}
		return strings.Join(keys, "/")
	}
	exit := "q/ctrl+o"
	if ks := m.keys.KeysFor(keymap.Transcript, keymap.TranscriptExit); len(ks) > 0 {
		var fk []string
		for _, s := range ks[:min(2, len(ks))] {
			fk = append(fk, keymap.FormatKeys(s))
		}
		exit = strings.Join(fk, "/")
	}
	cols := [][]string{
		{exit + " to exit", "? to close", "↑/↓/j/k to scroll"},
		{k("ctrl+u/d", keymap.TranscriptHalfPageUp, keymap.TranscriptHalfPageDown) + " to move half a page",
			k("space/b", keymap.TranscriptPageDown, keymap.TranscriptPageUp) + " to move a page",
			k("g/G", keymap.TranscriptTop, keymap.TranscriptBottom) + " to go to top/bottom"},
		{k("{/}", keymap.TranscriptPrevPrompt, keymap.TranscriptNextPrompt) + " to jump between prompts",
			k("/", keymap.TranscriptSearch) + " to search",
			k("n/N", keymap.TranscriptNextMatch, keymap.TranscriptPrevMatch) + " to cycle matches"},
		{k("shift+↑/↓/←/→", actSelUp, actSelDown, actSelLeft, actSelRight) + " to select",
			k("shift+home/end", actSelHome, actSelEnd) + " to select to the row's edge",
			k("y", keymap.TranscriptCopyItem) + " to copy the selection"},
		{k("[", keymap.TranscriptPrint) + " to print to scrollback",
			k("v", keymap.TranscriptOpenInEditor) + " to " + m.editorHint(),
			k("ctrl+e", keymap.TranscriptToggleShowAll) + " to show all"},
	}
	// Fit as many columns as the width allows; the rest wrap below.
	widths := make([]int, len(cols))
	for i, c := range cols {
		for _, s := range c {
			widths[i] = max(widths[i], term.Width(s))
		}
	}
	var out []string
	for start := 0; start < len(cols); {
		n, used := 0, 2
		for start+n < len(cols) && (n == 0 || used+widths[start+n]+4 <= w) {
			used += widths[start+n] + 4
			n++
		}
		for r := 0; r < 3; r++ {
			var b strings.Builder
			b.WriteString("  ")
			for i := start; i < start+n; i++ {
				b.WriteString(term.PadRight(cols[i][r], widths[i]))
				if i < start+n-1 {
					b.WriteString("    ")
				}
			}
			out = append(out, m.th.Render(theme.Subtle, term.Truncate(strings.TrimRight(b.String(), " "), w)))
		}
		start += n
	}
	return out
}

// ---- [ print to scrollback, v open in $EDITOR ----

// printDoneMsg ends the `[` round trip.
type printDoneMsg struct{ err error }

// scrollbackPrint is the tea.ExecCommand behind `[`: bubbletea leaves the
// alternate screen and restores the terminal, Run writes the transcript to
// the normal screen (so it lands in the terminal's scrollback), then waits
// for Enter before the program takes the screen back.
type scrollbackPrint struct {
	text   string
	stdin  io.Reader
	stdout io.Writer
}

func (p *scrollbackPrint) SetStdin(r io.Reader)  { p.stdin = r }
func (p *scrollbackPrint) SetStdout(w io.Writer) { p.stdout = w }
func (p *scrollbackPrint) SetStderr(io.Writer)   {}

func (p *scrollbackPrint) Run() error {
	out := p.stdout
	if out == nil {
		out = os.Stdout
	}
	text := strings.ReplaceAll(p.text, "\n", "\r\n")
	if _, err := io.WriteString(out, "\r\n"+text+"\r\n  Press Enter to return to sxh "); err != nil {
		return err
	}
	if p.stdin != nil {
		_, _ = bufio.NewReader(p.stdin).ReadString('\n')
	}
	return nil
}

// printToScrollback is `[` (TERM-08).
func (m *Model) printToScrollback() tea.Cmd {
	o := m.trOptions()
	o.Detailed, o.Focus, o.Motion = true, false, 0
	text := m.tr.PlainText(m.s, m.w, o)
	return tea.Exec(&scrollbackPrint{text: text}, func(err error) tea.Msg { return printDoneMsg{err} })
}

// tmEditorReadyMsg carries the temporary file `v` opens.
type tmEditorReadyMsg struct {
	path string
	err  error
}

type tmEditorDoneMsg struct {
	path string
	err  error
}

// openInEditor is `v`: the plain transcript in a temporary file opened in
// $VISUAL/$EDITOR (vi). The file write happens in a command.
func (m *Model) openInEditor() tea.Cmd {
	o := m.trOptions()
	o.Detailed, o.Focus = true, false
	text := m.tr.PlainText(m.s, m.w, o)
	return func() tea.Msg {
		f, err := os.CreateTemp("", "sxh-transcript-*.txt")
		if err != nil {
			return tmEditorReadyMsg{err: err}
		}
		_, err = f.WriteString(text)
		if cerr := f.Close(); err == nil {
			err = cerr
		}
		return tmEditorReadyMsg{path: f.Name(), err: err}
	}
}

func handleTmodeMsg(m *Model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case tmEditorReadyMsg:
		if msg.err != nil {
			m.toasts.Show("Could not write the transcript: "+term.Sanitize(msg.err.Error(), term.Inline), m.now, 5*time.Second)
			if msg.path != "" {
				_ = os.Remove(msg.path)
			}
			return nil
		}
		ed := m.editorArgv()
		if len(ed) == 0 {
			_ = os.Remove(msg.path)
			m.toasts.Show("No editor is configured. Set $EDITOR or $VISUAL.", m.now, 5*time.Second)
			return nil
		}
		argv := append(ed, msg.path)
		c := exec.Command(argv[0], argv[1:]...)
		path := msg.path
		return tea.ExecProcess(c, func(err error) tea.Msg { return tmEditorDoneMsg{path: path, err: err} })
	case tmEditorDoneMsg:
		_ = os.Remove(msg.path)
		if msg.err != nil {
			m.toasts.Show(m.editorName()+" failed: "+term.Sanitize(msg.err.Error(), term.Inline), m.now, 5*time.Second)
		}
		return tea.ClearScreen
	case printDoneMsg:
		if msg.err != nil {
			m.toasts.Show("Print failed: "+term.Sanitize(msg.err.Error(), term.Inline), m.now, 5*time.Second)
		}
		return tea.ClearScreen
	}
	return nil
}
