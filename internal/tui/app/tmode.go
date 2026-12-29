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
	// building: the search index is being warmed (the history paged in,
	// every block rendered): the typed query is applied once it is
	// built, as Claude Code's warmSearchIndex. enterPending: enter came
	// while building; it takes effect then, and other keys wait.
	building     bool
	enterPending bool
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
		case searchWarmMsg:
			return func(m *Model, _ tea.Msg) tea.Cmd { return m.warmWork() }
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

// Interrupt is Ctrl+C in transcript mode (Claude Code 2.1.358, live):
// one press leaves it, turn running or not, and the turn goes on. In
// the search field it ends the search.
func (t *transcriptMode) Interrupt(env dialogs.Env) (bool, tea.Cmd) {
	if t.searching {
		t.searching, t.building, t.enterPending = false, false, false
		t.m.tr.Search(t.prevQuery)
		return true, nil
	}
	t.leave()
	return true, nil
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
		// A kept search does not hold Esc back: Claude Code 2.1.358
		// (live) leaves the detailed transcript at once.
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
		// The first line of the session: older pages first.
		return true, m.whenHistory(func(m *Model) tea.Cmd { m.tr.Top(); return nil })
	case keymap.TranscriptBottom, keymap.ScrollBottom:
		m.tr.Bottom()
	case keymap.TranscriptPrevPrompt, actPrevPrompt:
		m.tr.PrevPrompt()
	case keymap.TranscriptNextPrompt, actNextPrompt:
		m.tr.NextPrompt()
	case keymap.TranscriptSearch:
		t.searching, t.prevQuery, t.query = true, m.tr.Query(), nil
		return true, t.warmSearch()
	case keymap.TranscriptNextMatch:
		if !m.tr.NextMatch() && m.tr.Query() != "" && !m.tr.SearchPending() {
			m.toasts.Show("No matches for "+m.tr.Query(), m.now, 2*time.Second)
		}
	case keymap.TranscriptPrevMatch:
		if !m.tr.PrevMatch() && m.tr.Query() != "" && !m.tr.SearchPending() {
			m.toasts.Show("No matches for "+m.tr.Query(), m.now, 2*time.Second)
		}
	case keymap.TranscriptPrint:
		return true, m.whenHistory(func(m *Model) tea.Cmd { return m.printToScrollback() })
	case keymap.TranscriptOpenInEditor:
		return true, m.whenHistory(func(m *Model) tea.Cmd { return m.openInEditor() })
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
	key := msg.String()
	if t.enterPending && key != "esc" && key != "ctrl+c" && key != "ctrl+g" {
		return true, nil // Claude Code: keys wait for the index after enter
	}
	switch key {
	case "enter":
		if t.building {
			t.enterPending = true
			return true, nil
		}
		t.keep()
		return true, nil
	case "esc", "ctrl+c", "ctrl+g":
		t.searching, t.building, t.enterPending = false, false, false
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
	if !t.building {
		m.tr.Search(string(t.query)) // incremental
	}
	return true, nil
}

// keep closes the search bar keeping the query (enter).
func (t *transcriptMode) keep() {
	m := t.m
	t.searching, t.enterPending = false, false
	m.ti.searchMiss = ""
	if n := m.tr.Search(string(t.query)); n == 0 && len(t.query) > 0 {
		if m.tr.SearchPending() {
			m.ti.searchMiss = string(t.query) // told when complete
		} else {
			m.missToast(string(t.query))
		}
	}
}

// searchWarmMsg goes on warming the search index.
type searchWarmMsg struct{}

// warmSearch starts warming the search index when the bar opens (Claude
// Code 2.1.337 warmSearchIndex): the older history is paged in, then
// every block is rendered a slice per message. The bar reads
// `indexing…` until then.
func (t *transcriptMode) warmSearch() tea.Cmd {
	m := t.m
	t.building, t.enterPending = true, false
	m.ti.indexWork, m.ti.indexedUntil = 0, time.Time{}
	return m.whenHistory(func(m *Model) tea.Cmd {
		return func() tea.Msg { return searchWarmMsg{} }
	})
}

// warmWork runs one slice of the warm-up; once the index is built the
// typed query is applied (and a pending enter taken).
func (m *Model) warmWork() tea.Cmd {
	t, ok := m.dlg.Get(tmodeID).(*transcriptMode)
	if !ok || !t.searching || !t.building {
		return nil
	}
	t0 := searchClock()
	more := m.tr.WarmSearch()
	m.ti.indexWork += searchClock().Sub(t0)
	if more {
		return func() tea.Msg { return searchWarmMsg{} }
	}
	t.building = false
	if w := m.ti.indexWork; w >= indexedShowMin {
		m.ti.indexedMs, m.ti.indexedUntil = w.Milliseconds(), m.now.Add(indexedShowTime)
	}
	m.ti.indexWork = 0
	if t.enterPending {
		t.keep()
		return nil
	}
	m.tr.Search(string(t.query))
	return nil
}

// Paste appends pasted text to the search prompt (one line).
func (t *transcriptMode) Paste(s string) bool {
	if !t.searching {
		return false
	}
	t.query = append(t.query, []rune(strings.Join(strings.Fields(term.Sanitize(s, term.Inline)), " "))...)
	if !t.building {
		t.m.tr.Search(string(t.query))
	}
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
	// Claude Code 2.1.358 (captures cc-2.1.358/colours, `tools-detail`
	// in every theme and depth): the rule is dim (SGR 2) and has no
	// colour.
	rule := theme.Spec{Faint: true}.Render(layout.Rule(w, m.g.Rule))
	// Rows under the transcript (the sandbox's violations).
	var tail []string
	for _, fn := range tmodeTails {
		tail = append(tail, fn(m, w)...)
	}
	if len(tail) > h/2 {
		tail = nil
	}
	// One empty row stays between the transcript and the rule (Claude
	// Code 2.1.358, live: under the last row of a long conversation).
	transH := max(h-2-len(bottom)-len(tail), 1)
	o := m.trOptions()
	o.Detailed, o.ShowAll, o.Focus, o.NoJumpPill = true, t.showAll, false, true
	rows := m.tr.View(m.s, w, transH, o)
	if h-1-len(bottom)-len(tail) > transH {
		rows = append(rows, "")
	}
	out := append(append(append(rows, tail...), rule), bottom...)
	return layout.Fit(out, w, h)
}

// tmodeTails render rows between the transcript and the rule of
// transcript mode (register from init()).
var tmodeTails []func(m *Model, w int) []string

// footer is Claude Code's detailed-transcript footer (2.1.337 yK with
// virtualScroll, the fullscreen renderer; same strings in 2.1.346):
//
//	[working · |dialog waiting · ]Showing detailed transcript · ctrl+o to toggle · <tail>      <right>
//
// The tail is `↑/↓ to scroll · v to open in <editor> · ? for shortcuts`,
// only `? for shortcuts` when the row does not fit, and `n/N to
// navigate` while a search has matches. On the right: a status (a
// toast, or `no matches`), else the search badge `<i> of <n>`, else
// `verbose` when there is no prefix. `working` is in the accent colour
// (Claude Code's `claude`), `dialog waiting` in the permission colour.
func (t *transcriptMode) footer(w int) string {
	m := t.m
	sep := " " + m.g.Sep + " "
	prefix, prefixTok := "", theme.Accent
	switch {
	case t.dialogWaiting():
		prefix, prefixTok = "dialog waiting", theme.Suggestion
	case m.busy():
		prefix = "working"
	}
	status := m.toasts.Current(m.now)
	if status != "" && status == effortState(m).displayed {
		// The effort notice belongs to the row above the prompt: Claude
		// Code 2.1.358 (live) keeps `verbose` here while it is due.
		status = ""
	}
	cur, total := 0, 0
	q := m.tr.Query()
	if q != "" {
		cur, total = m.tr.Matches()
		if total == 0 && status == "" && !m.tr.SearchPending() {
			status = "no matches"
		}
	}
	const pad = 2
	toggleKey := "ctrl+o"
	if ks := m.keys.KeysFor(keymap.Global, keymap.AppToggleTranscript); len(ks) > 0 {
		toggleKey = keymap.FormatKeys(ks[0])
	}
	toggle := toggleKey + " to toggle"
	long := m.g.Up + "/" + m.g.Down + " to scroll" + sep + "v to " + m.editorHint() + sep + "? for shortcuts"
	head := []string{"Showing detailed transcript", toggle}
	if prefix != "" {
		head = append([]string{prefix}, head...)
	}
	rightW := term.Width(tmodeVerbose)
	switch {
	case status != "":
		rightW = term.Width(status) + 1
	case prefix != "":
		rightW = 0
	}
	tail := long
	if pad+term.Width(strings.Join(append(append([]string{}, head...), long), sep))+rightW >= w {
		tail = "? for shortcuts"
	}
	if q != "" && total > 0 {
		tail = "n/N to navigate"
	}
	left := ""
	if prefix != "" {
		left = m.th.Render(prefixTok, prefix) + m.th.Render(theme.Subtle, sep)
		head = head[1:]
	}
	room := w - pad - term.Width(prefix)
	if prefix != "" {
		room -= term.Width(sep)
	}
	right := ""
	switch {
	case status != "":
		right = m.th.Render(theme.Text, term.Truncate(term.Sanitize(status, term.Inline), max(w/2, 10))) + " "
	case q != "" && total > 0:
		right = m.th.Render(theme.Subtle, fmt.Sprintf("%d of %d ", cur, total))
	case prefix == "":
		right = m.th.Render(theme.Subtle, tmodeVerbose)
	}
	// Claude Code truncates the left text at its end (wrap: truncate-end).
	full := strings.Join(append(head, tail), sep)
	if prefix == "" && status == "" && !(q != "" && total > 0) && term.Width(full) > room-term.Width(right)-1 {
		// No room for all of it: the text is cut right before the
		// badge, which then ends at the edge (Claude Code 2.1.358, live
		// at 60 columns: `… ctrl+o to toggle · ?…verbose`).
		badge := strings.TrimRight(tmodeVerbose, " ")
		text := term.Truncate(full, max(room-term.Width(badge), 1))
		return strings.Repeat(" ", pad) + m.th.Render(theme.Subtle, text) + m.th.Render(theme.Subtle, badge)
	}
	text := term.Truncate(full, max(room-term.Width(right)-1, 1))
	left = strings.Repeat(" ", pad) + left + m.th.Render(theme.Subtle, text)
	// The badge ends one column from the edge (live 2.1.358).
	return layout.JoinRight(left, right, w, 0, 0)
}

// tmodeVerbose is the right-hand badge of the detailed transcript.
const tmodeVerbose = "verbose "

// dialogWaiting reports whether a prompt waits behind the detailed
// transcript (Claude Code's `dialog waiting`): a pending approval or
// interaction of the session.
func (t *transcriptMode) dialogWaiting() bool {
	ses := t.m.s
	if ses == nil {
		return false
	}
	return len(ses.PendingApprovals()) > 0 || len(state.PendingInteractions(ses)) > 0
}

// searchRow is Claude Code's search bar (2.1.337, the fullscreen
// transcript's): the query, or the dim placeholder `Search transcript…`,
// after two columns, the cursor at its end; on the right, dim and two
// columns from the edge, the parts that apply joined by ` · `: the
// status (`indexing…` while the index is built, `indexed in Nms` for 2 s
// after 20 ms or more of work, `no matches`, `<i> of <n>`), `enter to
// keep` (70 columns or more, with matches) and `esc to cancel` (50
// columns or more). Claude Code's `oldest tool results not searched`
// names saved tool results left out of its read-back budget (64 MiB);
// sxh keeps every result and pages the whole history in before the
// query applies, so nothing is left out and the note never shows.
func (t *transcriptMode) searchRow(w int) string {
	m := t.m
	cur, total := m.tr.Matches()
	if t.building {
		cur, total = 0, 0
	}
	var parts []string
	switch {
	case t.building || m.tr.SearchPending():
		parts = append(parts, indexingText)
	case m.ti.indexedUntil.After(m.now):
		parts = append(parts, fmt.Sprintf("indexed in %dms", m.ti.indexedMs))
	case total == 0 && len(t.query) > 0:
		parts = append(parts, "no matches")
	case total > 0:
		parts = append(parts, fmt.Sprintf("%d of %d", cur, total))
	}
	if w >= 70 && total > 0 {
		parts = append(parts, "enter to keep")
	}
	if w >= 50 {
		parts = append(parts, "esc to cancel")
	}
	right := strings.Join(parts, " "+m.g.Sep+" ")
	q := term.Sanitize(string(t.query), term.Inline)
	// Claude Code 2.1.358 (live): `⌕ ` before the field.
	mark := m.g.Search + " "
	room := max(w-2-term.Width(mark)-term.Width(right)-4, 1)
	var input string
	if q == "" {
		ph := []rune(searchPlaceholder)
		rest := string(ph[1:])
		if term.Width(searchPlaceholder) > room {
			rest = term.Truncate(rest, max(room-1, 0))
		}
		input = theme.Spec{Reverse: true}.Render(string(ph[0])) + m.th.Render(theme.Subtle, rest)
	} else {
		if term.Width(q) > room-1 {
			q = ansi.TruncateLeft(q, term.Width(q)-max(room-1, 1), "")
		}
		input = m.th.Render(theme.TextStrong, q) + theme.Spec{Reverse: true}.Render(" ")
	}
	left := "  " + mark + input
	if right == "" {
		return left
	}
	return layout.JoinRight(left, m.th.Render(theme.Subtle, right), w, 2, 2)
}

// searchPlaceholder is the empty search bar's text.
const searchPlaceholder = "Search transcript…"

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
			k("ctrl+e", keymap.TranscriptToggleShowAll) + " to " + map[bool]string{false: "show all", true: "collapse"}[t.showAll]},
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

// missToast tells that a search found nothing.
func (m *Model) missToast(q string) {
	m.toasts.Show("No matches for "+term.Sanitize(q, term.Inline), m.now, 3*time.Second)
}

// searchWorkMsg goes on with a transcript search whose matches are not
// complete (PERF-TUI-17).
type searchWorkMsg struct{}

// armSearchWork sends a searchWorkMsg while a search is active and none
// is on its way: a search whose blocks are not all rendered is indexed a
// slice per message, so a key typed meanwhile waits for one slice, not
// for the whole transcript. The View that follows an Update may be the
// one that finds the index incomplete (a resize, new blocks), so after
// any other message one searchWorkMsg looks; it changes nothing and
// sends nothing more when the search is complete. No query, no message.
func (m *Model) armSearchWork(msg tea.Msg) tea.Cmd {
	if m.ti.searchWorking || m.tr.Query() == "" {
		return nil
	}
	if _, again := msg.(searchWorkMsg); again && !m.tr.SearchPending() {
		return nil
	}
	m.ti.searchWorking = true
	return func() tea.Msg { return searchWorkMsg{} }
}

// searchClock measures the indexing work (a duration shown to the user,
// not a time of the screen's clock).
var searchClock = time.Now

// Claude Code's search bar while the index is built and after (2.1.337
// warmSearchIndex and the bar's status): `indexing…`, then `indexed in
// Nms` for 2 s when the work took 20 ms or more.
const (
	indexingText    = "indexing…"
	indexedShowMin  = 20 * time.Millisecond
	indexedShowTime = 2 * time.Second
)

func init() {
	RegisterDeadlineHook(func(m *Model) time.Time {
		if m.ti.indexedUntil.After(m.now) {
			return m.ti.indexedUntil
		}
		return time.Time{}
	})
}

// searchWork runs one slice of a pending search and, once it completes,
// the `indexed in` notice and the toast its enter deferred.
func (m *Model) searchWork() {
	m.ti.searchWorking = false
	t0 := searchClock()
	more := m.tr.SearchWork()
	m.ti.indexWork += searchClock().Sub(t0)
	if more {
		return
	}
	if w := m.ti.indexWork; w >= indexedShowMin {
		m.ti.indexedMs, m.ti.indexedUntil = w.Milliseconds(), m.now.Add(indexedShowTime)
	}
	m.ti.indexWork = 0
	if q := m.ti.searchMiss; q != "" {
		m.ti.searchMiss = ""
		if _, total := m.tr.Matches(); total == 0 && q == m.tr.Query() {
			m.missToast(q)
		}
	}
}
