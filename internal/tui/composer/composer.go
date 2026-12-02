// Package composer is sxh-tui's prompt editor: a multiline buffer with a
// real, grapheme-aware cursor, emacs editing keys, word-grouped undo, a
// kill ring, local prompt history (JSONL, plan D10), bracketed-paste
// collapse (plan D4) and the "/" command menu (design §5.2–§5.4).
//
// The app owns key resolution: remappable actions arrive through Do (as
// plain action strings, so this package does not depend on keymap), fixed
// editing keys and text through HandleKey, pastes through HandlePaste.
// The composer never talks to the daemon; a submit is returned as a
// Submission for the app to dispatch.
//
// Extension seams for later work (TUI-2): AddInterceptor lets a mode
// (vim, "!" shell mode, "@" file menu, Ctrl+R search) see keys first; the
// exported editing primitives (InsertText, Cursor, SetCursor, KillRing)
// let it edit the draft; Do returns Handled=false for actions not yet
// implemented here ("composer:stash", "history:search",
// "composer:externalEditor") so the app can route them elsewhere.
package composer

import (
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Action names the composer understands in Do (keymap action strings).
const (
	ActionSubmit       = "composer:submit"
	ActionNewline      = "composer:newline"
	ActionQueueSubmit  = "composer:queueSubmit"
	ActionUndo         = "composer:undo"
	ActionHistoryPrev  = "history:prev"
	ActionHistoryNext  = "history:next"
	ActionMenuAccept   = "autocomplete:accept"
	ActionMenuPrev     = "autocomplete:prev"
	ActionMenuNext     = "autocomplete:next"
	ActionStash        = "composer:stash"          // TUI-2
	ActionSearch       = "history:search"          // TUI-2
	ActionExternalEdit = "composer:externalEditor" // TUI-2
)

// Paste collapse thresholds (plan D4).
const (
	PasteMaxChars = 800
	PasteMaxLines = 3
)

// Options configure a composer.
type Options struct {
	Glyphs      *term.GlyphSet
	Theme       *theme.Theme
	HistoryPath string            // JSONL file; "" disables persistence
	Workspace   string            // history is browsed for this workspace first
	SessionID   string            // recorded with each history entry
	Commands    func() []MenuItem // slash menu source (the app's command registry)
	Now         func() time.Time  // injectable clock (tests)
}

// Result is what a key, action or paste did.
type Result struct {
	Handled  bool
	Submit   *Submission
	Toast    string
	ToastFor time.Duration
}

// Submission is a submitted draft.
type Submission struct {
	Text    string // placeholders expanded, trailing newlines trimmed
	Command string // "help" for "/help x" (lowercased, without the slash)
	Args    string // "x"
	Queue   bool   // composer:queueSubmit (deferred send)
}

// Interceptor sees keys before the built-in editing keys. Returning true
// consumes the key with the given Result.
type Interceptor func(m *Model, msg tea.KeyPressMsg) (Result, bool)

type snapshot struct {
	buf []rune
	cur int
}

// Model is the composer state. It is owned by the bubbletea Update loop.
type Model struct {
	opts    Options
	buf     []rune
	cur     int
	history *History

	// History browsing. histIdx is -1 when not browsing.
	browse       []string
	histIdx      int
	histDraft    []rune
	histDraftCur int
	recall       string // draft removed by Clear; the next Up restores it

	// Paste placeholders: number → content.
	pastes    map[int]string
	pasteN    int
	lastPaste int

	undo           []snapshot
	lastWordInsert bool
	kill           *KillRing

	menuSel       int
	menuQueryLast string
	menuDismissed bool

	placeholder  string
	disabled     string
	scroll       int
	lastAvail    int // text width of the last View (for visual Up/Down)
	interceptors []Interceptor
}

// New builds a composer.
func New(o Options) *Model {
	if o.Glyphs == nil {
		o.Glyphs = term.Unicode
	}
	if o.Theme == nil {
		o.Theme = theme.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &Model{
		opts:    o,
		history: NewHistory(o.HistoryPath),
		histIdx: -1,
		pastes:  map[int]string{},
		kill:    &KillRing{},
	}
}

// SetTheme switches the theme.
func (m *Model) SetTheme(t *theme.Theme) {
	if t != nil {
		m.opts.Theme = t
	}
}

// SetGlyphs switches the glyph set.
func (m *Model) SetGlyphs(g *term.GlyphSet) {
	if g != nil {
		m.opts.Glyphs = g
	}
}

// SetSession records the session id stored with new history entries.
func (m *Model) SetSession(id string) { m.opts.SessionID = id }

// SetPlaceholder sets the dim text shown when the draft is empty.
func (m *Model) SetPlaceholder(s string) { m.placeholder = s }

// SetDisabled disables input with a reason shown dimmed ("" enables).
func (m *Model) SetDisabled(reason string) { m.disabled = reason }

// Disabled returns the disabled reason ("" when enabled).
func (m *Model) Disabled() string { return m.disabled }

// AddInterceptor registers a key interceptor (vim mode, shell mode, …).
func (m *Model) AddInterceptor(fn Interceptor) { m.interceptors = append(m.interceptors, fn) }

// History exposes the prompt history (for Ctrl+R search, TUI-2).
func (m *Model) History() *History { return m.history }

// KillRing exposes the kill ring (for yank-pop, TUI-2).
func (m *Model) KillRing() *KillRing { return m.kill }

func (m *Model) theme() *theme.Theme    { return m.opts.Theme }
func (m *Model) glyphs() *term.GlyphSet { return m.opts.Glyphs }

// ---- draft accessors ----

// Value returns the raw draft (placeholders unexpanded).
func (m *Model) Value() string { return string(m.buf) }

// Expanded returns the draft with paste placeholders expanded.
func (m *Model) Expanded() string { return m.expand(m.buf) }

// SetValue replaces the draft and puts the cursor at the end. It ends
// history browsing.
func (m *Model) SetValue(s string) {
	m.pushUndo(false)
	m.buf = []rune(s)
	m.cur = len(m.buf)
	m.histIdx = -1
	m.changed()
}

// Empty reports an empty draft.
func (m *Model) Empty() bool { return len(m.buf) == 0 }

// Cursor returns the caret as a rune index into Value().
func (m *Model) Cursor() int { return m.cur }

// SetCursor moves the caret (snapped to a grapheme boundary).
func (m *Model) SetCursor(i int) {
	if i < 0 {
		i = 0
	}
	if i > len(m.buf) {
		i = len(m.buf)
	}
	m.cur = snapBound(graphemeBounds(m.buf), i)
}

// InsertText inserts s at the caret (control characters are dropped).
func (m *Model) InsertText(s string) {
	s = cleanTyped(s)
	if s == "" {
		return
	}
	m.pushUndo(isWordText(s))
	m.insertRunes([]rune(s))
}

// Clear empties the draft into the kill ring and remembers it so the next
// Up restores it (Ctrl+C / Esc Esc clear, design §5.5).
func (m *Model) Clear() {
	if len(m.buf) == 0 {
		return
	}
	m.pushUndo(false)
	m.kill.Push(string(m.buf))
	m.recall = string(m.buf)
	m.buf = nil
	m.cur = 0
	m.histIdx = -1
	m.changed()
}

// HistoryPosition reports the browsing position for the "History 26/26"
// rule title (pos counts from the oldest; total is the browse list size).
func (m *Model) HistoryPosition() (pos, total int, browsing bool) {
	if m.histIdx >= 0 {
		return len(m.browse) - m.histIdx, len(m.browse), true
	}
	return 0, len(m.history.Browse(m.opts.Workspace)), false
}

// ---- actions ----

// Do runs a remappable action resolved by the app's keymap.
func (m *Model) Do(action string) Result {
	if m.disabled != "" {
		switch action {
		case ActionSubmit, ActionNewline, ActionQueueSubmit, ActionUndo, ActionHistoryPrev, ActionHistoryNext:
			return Result{Handled: true}
		}
	}
	switch action {
	case ActionSubmit:
		return m.submit(false)
	case ActionQueueSubmit:
		return m.submit(true)
	case ActionNewline:
		m.pushUndo(false)
		m.insertRunes([]rune{'\n'})
		return Result{Handled: true}
	case ActionUndo:
		m.doUndo()
		return Result{Handled: true}
	case ActionHistoryPrev:
		return Result{Handled: m.up()}
	case ActionHistoryNext:
		return Result{Handled: m.down()}
	case ActionMenuAccept:
		if !m.MenuOpen() {
			return Result{}
		}
		return Result{Handled: m.acceptMenu()}
	case ActionMenuPrev, ActionMenuNext:
		if !m.MenuOpen() {
			return Result{}
		}
		if action == ActionMenuPrev {
			m.moveMenu(-1)
		} else {
			m.moveMenu(1)
		}
		return Result{Handled: true}
	case ActionStash, ActionSearch, ActionExternalEdit:
		// TUI-2: draft stash, Ctrl+R reverse search, $EDITOR.
		return Result{}
	}
	return Result{}
}

// HandleKey applies fixed (non-remappable) editing keys and text input.
func (m *Model) HandleKey(msg tea.KeyPressMsg) Result {
	if m.disabled != "" {
		return Result{Handled: true}
	}
	for _, fn := range m.interceptors {
		if r, ok := fn(m, msg); ok {
			return r
		}
	}
	bounds := graphemeBounds(m.buf)
	switch msg.Keystroke() {
	case "ctrl+a", "home":
		m.breakGroup()
		m.cur = lineStart(m.buf, m.cur)
	case "ctrl+e", "end":
		m.breakGroup()
		m.cur = lineEnd(m.buf, m.cur)
	case "ctrl+b", "left":
		m.breakGroup()
		m.cur = m.stepLeft(bounds, m.cur)
	case "ctrl+f", "right":
		m.breakGroup()
		m.cur = m.stepRight(bounds, m.cur)
	case "alt+b", "ctrl+left":
		m.breakGroup()
		m.cur = m.wordLeft(bounds, m.cur)
	case "alt+f", "ctrl+right":
		m.breakGroup()
		m.cur = m.wordRight(bounds, m.cur)
	case "backspace", "ctrl+h", "shift+backspace":
		if m.cur == 0 {
			return Result{Handled: true}
		}
		m.pushUndo(false)
		m.deleteRange(m.stepLeft(bounds, m.cur), m.cur)
	case "delete", "ctrl+d":
		if m.cur >= len(m.buf) {
			return Result{Handled: true}
		}
		m.pushUndo(false)
		m.deleteRange(m.cur, m.stepRight(bounds, m.cur))
	case "ctrl+k":
		end := lineEnd(m.buf, m.cur)
		if end == m.cur && end < len(m.buf) {
			end++ // at end of line: kill the newline (emacs)
		}
		if end > m.cur {
			m.pushUndo(false)
			m.kill.Push(string(m.buf[m.cur:end]))
			m.deleteRange(m.cur, end)
		}
	case "ctrl+u":
		start := lineStart(m.buf, m.cur)
		if start < m.cur {
			m.pushUndo(false)
			m.kill.Push(string(m.buf[start:m.cur]))
			m.deleteRange(start, m.cur)
			return Result{Handled: true, Toast: "ctrl+y to paste deleted text", ToastFor: 5 * time.Second}
		}
	case "ctrl+w":
		if start := m.wordRubout(bounds, m.cur, true); start < m.cur {
			m.pushUndo(false)
			m.kill.Push(string(m.buf[start:m.cur]))
			m.deleteRange(start, m.cur)
		}
	case "alt+backspace", "ctrl+backspace":
		if start := m.wordRubout(bounds, m.cur, false); start < m.cur {
			m.pushUndo(false)
			m.kill.Push(string(m.buf[start:m.cur]))
			m.deleteRange(start, m.cur)
		}
	case "alt+d", "alt+delete":
		if end := m.wordRight(bounds, m.cur); end > m.cur {
			m.pushUndo(false)
			m.kill.Push(string(m.buf[m.cur:end]))
			m.deleteRange(m.cur, end)
		}
	case "ctrl+y":
		if s := m.kill.Top(); s != "" {
			m.pushUndo(false)
			m.insertRunes([]rune(s))
		}
		// TUI-2: alt+y yank-pop cycles m.kill.
	case "up":
		return Result{Handled: m.up()}
	case "down":
		return Result{Handled: m.down()}
	default:
		if msg.Text == "" || msg.Mod.Contains(tea.ModCtrl) || msg.Mod.Contains(tea.ModAlt) || msg.Mod.Contains(tea.ModSuper) {
			return Result{}
		}
		// TUI-2 seams: "@" opens the file menu, "!" on an empty draft
		// enters shell mode (both gated on daemon capabilities).
		m.InsertText(msg.Text)
	}
	return Result{Handled: true}
}

// HandlePaste inserts bracketed-paste content: sanitised, and collapsed
// into a `[Pasted text #N +L lines]` placeholder when it is longer than
// 800 characters or 3 lines. Pasting the same content again while that
// placeholder is in the draft expands it in place.
func (m *Model) HandlePaste(content string) Result {
	if m.disabled != "" {
		return Result{Handled: true}
	}
	s := SanitizePaste(content)
	if s == "" {
		return Result{Handled: true}
	}
	if m.lastPaste > 0 && m.pastes[m.lastPaste] == s {
		for _, sp := range placeholderSpans(m.buf, m.pastes) {
			if sp.n != m.lastPaste {
				continue
			}
			m.pushUndo(false)
			rs := []rune(s)
			nb := append(append(append([]rune{}, m.buf[:sp.start]...), rs...), m.buf[sp.end:]...)
			m.buf = nb
			m.cur = sp.start + len(rs)
			delete(m.pastes, sp.n)
			m.lastPaste = 0
			m.changed()
			return Result{Handled: true}
		}
	}
	lines := strings.Count(strings.TrimSuffix(s, "\n"), "\n") + 1
	m.pushUndo(false)
	if utf8.RuneCountInString(s) > PasteMaxChars || lines > PasteMaxLines {
		m.pasteN++
		m.pastes[m.pasteN] = s
		m.lastPaste = m.pasteN
		m.insertRunes([]rune(fmt.Sprintf("[Pasted text #%d +%d lines]", m.pasteN, lines)))
		return Result{Handled: true, Toast: "paste again to expand", ToastFor: 4 * time.Second}
	}
	m.insertRunes([]rune(s))
	return Result{Handled: true}
}

// SanitizePaste normalises pasted text: CRLF and CR become LF, escape
// sequences, C0/C1 controls (except TAB and LF), bidi controls and stray
// zero-width characters are removed, and tabs expand to 4-column stops
// (the draft never holds a tab, so widths stay exact).
func SanitizePaste(s string) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = ansi.Strip(s)
	rs := []rune(s)
	var b strings.Builder
	col := 0
	for i, r := range rs {
		switch {
		case r == '\n':
			b.WriteByte('\n')
			col = 0
		case r == '\t':
			n := 4 - col%4
			b.WriteString(strings.Repeat(" ", n))
			col += n
		case r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) || r == utf8.RuneError:
			// dropped
		case term.IsBidiControl(r):
			// dropped (Trojan Source)
		case term.IsZeroWidth(r):
			if r == 0x200d && i > 0 && i+1 < len(rs) && isEmojiRune(rs[i-1]) && isEmojiRune(rs[i+1]) {
				b.WriteRune(r)
			}
		default:
			b.WriteRune(r)
			col++
		}
	}
	return b.String()
}

func isEmojiRune(r rune) bool {
	return r >= 0x1f000 || (r >= 0x2600 && r <= 0x27bf) || r == 0xfe0f
}

// cleanTyped drops control characters from typed text.
func cleanTyped(s string) string {
	if !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) }) {
		return s
	}
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f || (r >= 0x80 && r <= 0x9f) {
			return -1
		}
		return r
	}, s)
}

func isWordText(s string) bool {
	for _, r := range s {
		if !isWordRune(r) {
			return false
		}
	}
	return s != ""
}

// ---- submit ----

func (m *Model) submit(queue bool) Result {
	// "\" then Enter inserts a newline (design §5.2).
	if m.cur > 0 && m.buf[m.cur-1] == '\\' && lineEnd(m.buf, m.cur) == m.cur {
		m.pushUndo(false)
		m.buf[m.cur-1] = '\n'
		m.changed()
		return Result{Handled: true}
	}
	if m.MenuOpen() {
		if it, ok := m.selectedItem(); ok {
			if it.Unavailable != "" {
				return Result{Handled: true, Toast: "/" + it.Name + ": " + it.Unavailable, ToastFor: 4 * time.Second}
			}
			rest := strings.TrimLeft(string(m.buf[m.firstTokenEnd():]), " ")
			v := "/" + it.Name
			if rest != "" {
				v += " " + rest
			}
			m.buf = []rune(v)
			m.cur = len(m.buf)
		}
	}
	text := strings.TrimRight(m.expand(m.buf), "\n")
	if strings.TrimSpace(text) == "" {
		return Result{Handled: true}
	}
	text, removed := stripInvisible(text)
	sub := &Submission{Text: text, Queue: queue}
	if strings.HasPrefix(text, "/") && len(text) > 1 && text[1] != ' ' {
		body := text[1:]
		name, args, _ := strings.Cut(body, " ")
		if i := strings.IndexByte(name, '\n'); i >= 0 {
			name, args = name[:i], body[i+1:]
		}
		sub.Command = strings.ToLower(name)
		sub.Args = strings.TrimSpace(args)
	}
	_ = m.history.Append(HistoryEntry{TS: m.opts.Now().UTC(), Workspace: m.opts.Workspace, SessionID: m.opts.SessionID, Text: text})
	m.buf, m.cur = nil, 0
	m.pastes = map[int]string{}
	m.pasteN, m.lastPaste = 0, 0
	m.undo = nil
	m.lastWordInsert = false
	m.histIdx = -1
	m.recall = ""
	m.scroll = 0
	m.changed()
	r := Result{Handled: true, Submit: sub}
	if removed > 0 {
		r.Toast = fmt.Sprintf("removed %d invisible characters", removed)
		r.ToastFor = 3 * time.Second
	}
	return r
}

// stripInvisible removes bidi controls and zero-width characters (keeping
// ZWJ inside emoji sequences) and reports how many were removed.
func stripInvisible(s string) (string, int) {
	rs := []rune(s)
	out := rs[:0:0]
	removed := 0
	for i, r := range rs {
		if term.IsBidiControl(r) || (term.IsZeroWidth(r) && !(r == 0x200d && i > 0 && i+1 < len(rs) && isEmojiRune(rs[i-1]) && isEmojiRune(rs[i+1]))) {
			removed++
			continue
		}
		out = append(out, r)
	}
	if removed == 0 {
		return s, 0
	}
	return string(out), removed
}

// expand replaces paste placeholders with their content.
func (m *Model) expand(rs []rune) string {
	spans := placeholderSpans(rs, m.pastes)
	if len(spans) == 0 {
		return string(rs)
	}
	var b strings.Builder
	prev := 0
	for _, sp := range spans {
		b.WriteString(string(rs[prev:sp.start]))
		b.WriteString(m.pastes[sp.n])
		prev = sp.end
	}
	b.WriteString(string(rs[prev:]))
	return b.String()
}

// ---- editing primitives ----

func (m *Model) insertRunes(rs []rune) {
	nb := make([]rune, 0, len(m.buf)+len(rs))
	nb = append(nb, m.buf[:m.cur]...)
	nb = append(nb, rs...)
	nb = append(nb, m.buf[m.cur:]...)
	m.buf = nb
	m.cur += len(rs)
	m.endBrowse()
	m.changed()
}

func (m *Model) deleteRange(from, to int) {
	if from < 0 {
		from = 0
	}
	if to > len(m.buf) {
		to = len(m.buf)
	}
	if from >= to {
		return
	}
	m.buf = append(m.buf[:from:from], m.buf[to:]...)
	m.cur = from
	m.endBrowse()
	m.changed()
}

// endBrowse stops history browsing: editing a recalled entry makes it the
// draft.
func (m *Model) endBrowse() {
	m.histIdx = -1
	m.histDraft = nil
}

// changed runs after every edit: it reopens a dismissed menu and resets
// the menu selection when the query changes.
func (m *Model) changed() {
	m.menuDismissed = false
	q, _ := m.menuQuery()
	if q != m.menuQueryLast {
		m.menuSel = 0
		m.menuQueryLast = q
	}
}

// stepLeft moves one grapheme (a placeholder is one unit).
func (m *Model) stepLeft(bounds []int, i int) int {
	for _, sp := range placeholderSpans(m.buf, m.pastes) {
		if i > sp.start && i <= sp.end {
			return sp.start
		}
	}
	return prevBound(bounds, i)
}

// stepRight moves one grapheme (a placeholder is one unit).
func (m *Model) stepRight(bounds []int, i int) int {
	for _, sp := range placeholderSpans(m.buf, m.pastes) {
		if i >= sp.start && i < sp.end {
			return sp.end
		}
	}
	return nextBound(bounds, i)
}

// wordLeft moves to the start of the previous word.
func (m *Model) wordLeft(bounds []int, i int) int {
	for i > 0 {
		p := prevBound(bounds, i)
		if isWordRune(m.buf[p]) {
			break
		}
		i = p
	}
	for i > 0 {
		p := prevBound(bounds, i)
		if !isWordRune(m.buf[p]) {
			break
		}
		i = p
	}
	return i
}

// wordRight moves to the end of the next word.
func (m *Model) wordRight(bounds []int, i int) int {
	n := len(m.buf)
	for i < n && !isWordRune(m.buf[i]) {
		i = nextBound(bounds, i)
	}
	for i < n && isWordRune(m.buf[i]) {
		i = nextBound(bounds, i)
	}
	return i
}

// wordRubout returns the start of the region a backward word kill
// removes: whitespace-delimited for Ctrl+W (unix), word-delimited for
// Alt+Backspace. A placeholder ending at the caret is removed whole.
func (m *Model) wordRubout(bounds []int, i int, unix bool) int {
	for _, sp := range placeholderSpans(m.buf, m.pastes) {
		if i == sp.end || (i > sp.end && strings.TrimSpace(string(m.buf[sp.end:i])) == "") {
			return sp.start
		}
	}
	if !unix {
		return m.wordLeft(bounds, i)
	}
	for i > 0 && (m.buf[i-1] == ' ' || m.buf[i-1] == '\n') {
		i--
	}
	for i > 0 && m.buf[i-1] != ' ' && m.buf[i-1] != '\n' {
		i--
	}
	return snapBound(bounds, i)
}

// up is Up / history:prev: move the menu selection when the menu is
// open, else the caret up one visual row, else to the older history
// entry.
func (m *Model) up() bool {
	if m.MenuOpen() {
		m.moveMenu(-1)
		return true
	}
	if m.moveVisual(-1) {
		return true
	}
	return m.historyPrev()
}

// down mirrors up.
func (m *Model) down() bool {
	if m.MenuOpen() {
		m.moveMenu(1)
		return true
	}
	if m.moveVisual(1) {
		return true
	}
	return m.historyNext()
}

// moveVisual moves the caret one visual row (as last laid out by View;
// logical lines before the first View) keeping its display column.
func (m *Model) moveVisual(dir int) bool {
	avail := m.lastAvail
	if avail <= 0 {
		avail = 1 << 30
	}
	rows := layoutRows(m.buf, avail)
	crow, ccol := caretRow(m.buf, rows, m.cur, avail)
	t := crow + dir
	if t < 0 || t >= len(rows) {
		return false
	}
	m.breakGroup()
	r := rows[t]
	i := indexAtCol(m.buf, r.start, r.end, ccol)
	lastOfLine := t+1 == len(rows) || rows[t+1].start != r.end || (r.end < len(m.buf) && m.buf[r.end] == '\n')
	if i == r.end && !lastOfLine && i > r.start {
		i = prevBound(graphemeBounds(m.buf), i)
	}
	m.cur = i
	return true
}

// ---- undo ----

const undoLimit = 100

// pushUndo records the state before an edit. Consecutive word-character
// inserts coalesce into one undo step (undo works word by word).
func (m *Model) pushUndo(wordInsert bool) {
	if wordInsert && m.lastWordInsert {
		return
	}
	m.lastWordInsert = wordInsert
	m.undo = append(m.undo, snapshot{buf: append([]rune(nil), m.buf...), cur: m.cur})
	if len(m.undo) > undoLimit {
		m.undo = m.undo[len(m.undo)-undoLimit:]
	}
}

func (m *Model) breakGroup() { m.lastWordInsert = false }

func (m *Model) doUndo() {
	m.lastWordInsert = false
	if len(m.undo) == 0 {
		return
	}
	s := m.undo[len(m.undo)-1]
	m.undo = m.undo[:len(m.undo)-1]
	m.buf = s.buf
	m.cur = s.cur
	m.endBrowse()
	m.changed()
}

// ---- history ----

func (m *Model) historyPrev() bool {
	if m.histIdx < 0 {
		list := m.history.Browse(m.opts.Workspace)
		if m.recall != "" && (len(list) == 0 || list[0] != m.recall) {
			list = append([]string{m.recall}, list...)
		}
		if len(list) == 0 {
			return false
		}
		m.browse = list
		m.histDraft = append([]rune(nil), m.buf...)
		m.histDraftCur = m.cur
		m.histIdx = 0
	} else if m.histIdx+1 < len(m.browse) {
		m.histIdx++
	} else {
		return true // oldest entry: stay
	}
	m.setBrowsed(m.browse[m.histIdx])
	return true
}

func (m *Model) historyNext() bool {
	if m.histIdx < 0 {
		return false
	}
	if m.histIdx == 0 {
		m.buf = m.histDraft
		m.cur = m.histDraftCur
		m.histIdx = -1
		m.histDraft = nil
		m.changed()
		return true
	}
	m.histIdx--
	m.setBrowsed(m.browse[m.histIdx])
	return true
}

func (m *Model) setBrowsed(s string) {
	m.buf = []rune(s)
	m.cur = len(m.buf)
	m.lastWordInsert = false
	m.changed()
}

// ---- kill ring ----

// KillRing holds killed text (Ctrl+K/U/W, Alt+D, cleared drafts). Yank
// inserts the newest entry; TUI-2 adds Alt+Y rotation.
type KillRing struct{ entries []string }

const killRingSize = 16

// Push adds killed text.
func (k *KillRing) Push(s string) {
	if s == "" {
		return
	}
	k.entries = append(k.entries, s)
	if len(k.entries) > killRingSize {
		k.entries = k.entries[len(k.entries)-killRingSize:]
	}
}

// Top returns the newest entry ("" when empty).
func (k *KillRing) Top() string {
	if len(k.entries) == 0 {
		return ""
	}
	return k.entries[len(k.entries)-1]
}

// Rotate moves the newest entry to the back (yank-pop) and returns the new
// newest entry.
func (k *KillRing) Rotate() string {
	if len(k.entries) < 2 {
		return k.Top()
	}
	last := k.entries[len(k.entries)-1]
	copy(k.entries[1:], k.entries[:len(k.entries)-1])
	k.entries[0] = last
	return k.Top()
}

// Len returns the number of entries.
func (k *KillRing) Len() int { return len(k.entries) }
