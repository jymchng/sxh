// Package composer is sxh's prompt editor: a multiline buffer with a
// real, grapheme-aware cursor, emacs editing keys, word-grouped undo and
// redo, a kill ring with yank-pop, local prompt history (JSONL, plan D10)
// merged with the session's prompts, Ctrl+R reverse search with scopes,
// a Ctrl+S stash, bracketed-paste collapse (plan D4), the "/" command
// menu (also mid-prompt), "@" mentions, ":emoji:" shortcodes, "!" shell
// mode and vim mode (design §5.2–§5.4, §5.8).
//
// The app owns key resolution: remappable actions arrive through Do (as
// plain action strings, so this package does not depend on keymap), fixed
// editing keys and text through HandleKey, pastes through HandlePaste.
// Contexts tells the app which keymap contexts are active (composer,
// autocomplete, historySearch, vimInsert, vimNormal, vimVisual). The
// composer never talks to the daemon: a submit is returned as a
// Submission, "@" completions are fetched by the app (MentionQuery,
// SetMentions) and the external editor is run by the app (Do returns
// Handled=false for composer:externalEditor).
//
// Extension seams: AddInterceptor lets a feature see keys first;
// AddMenuSource adds slash-menu items; AddMarker styles ranges of the
// draft (a keyword highlight); the exported editing primitives
// (InsertText, Cursor, SetCursor, KillRing) let a feature edit the draft.
package composer

import (
	"fmt"
	"github.com/sxh-io/sxh/internal/ccprompt"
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
	ActionRedo         = "composer:redo"
	ActionExpandPaste  = "composer:expandPaste"
	ActionHistoryPrev  = "history:prev"
	ActionHistoryNext  = "history:next"
	ActionMenuAccept   = "autocomplete:accept"
	ActionMenuPrev     = "autocomplete:prev"
	ActionMenuNext     = "autocomplete:next"
	ActionMenuDismiss  = "autocomplete:dismiss"
	ActionStash        = "composer:stash"
	ActionSearch       = "history:search"
	ActionExternalEdit = "composer:externalEditor" // run by the app
)

// Keymap contexts the composer reports in Contexts.
const (
	CtxComposer      = "composer"
	CtxAutocomplete  = "autocomplete"
	CtxHistorySearch = "historySearch"
	CtxVimInsert     = "vimInsert"
	CtxVimNormal     = "vimNormal"
	CtxVimVisual     = "vimVisual"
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
	HistoryPath string // JSONL file; "" disables persistence (history, drafts, stash)
	NoHistory   bool   // prompts are not recorded, neither in memory nor on disk
	// DraftsPath is the drafts and stash file; "" means
	// <dir of HistoryPath>/tui/drafts.json.
	DraftsPath string
	Workspace  string            // history is browsed for this workspace first
	SessionID  string            // recorded with each history entry
	Commands   func() []MenuItem // slash menu source (the app's command registry)
	// SlashByName filters the "/" menu as Claude Code 2.1.341's agents
	// view does: names holding the query, those it starts first, each
	// part in the menu's own order, the first row selected.
	SlashByName bool
	// IsCommand reports whether name (no slash) is a command or alias the
	// app runs, hidden ones included. Enter on such a name typed in full
	// runs it as typed even when the menu, which does not list hidden
	// commands, highlights another match ("/back" vs "/feedback").
	IsCommand func(name string) bool
	// SessionPrompts returns the attached session's prompts (its
	// user_message items, typed by any client), merged into history.
	SessionPrompts func() []HistoryEntry
	// ShellUnavailable returns why "!" shell mode cannot run now ("" when
	// it can). nil means shell mode is unavailable.
	ShellUnavailable func() string
	Now              func() time.Time // injectable clock (tests)
	// MentionSelectFirst opens the "@" list with its first row selected
	// (the hub's box, where Enter picks the workspace or agent). The
	// session's prompt opens it with no row selected, as Claude Code.
	MentionSelectFirst bool
	// CommandArgs lists the completions of the argument at the end of a
	// "/name args" draft (argmenu.go). nil: no argument completions.
	CommandArgs func(draft string) ArgList
	// DrawCaret has View draw the caret (SetDrawCaret).
	DrawCaret bool
	// PlainPromptGap puts a plain space after the prompt glyph instead of
	// the main prompt's no-break space: Claude Code 2.1.351's agents view
	// inputs ("❯ describe a task for a new session", "❯ hi").
	PlainPromptGap bool
}

// Result is what a key, action or paste did.
type Result struct {
	Handled bool
	// PillDeleted: Backspace at the start of the draft removed the
	// leading pill (the editor selection; Claude Code's
	// dismissIdeSelection).
	PillDeleted bool
	Submit      *Submission
	Toast       string
	ToastFor    time.Duration
	// ToastFooter: the toast replaces the footer row and stays until the
	// next key or paste (Claude Code's `paste again to expand`).
	ToastFooter bool
}

// Submission is a submitted draft.
type Submission struct {
	Text string // placeholders expanded, trailing newlines trimmed
	// Parts is a prompt's text split into typed text and pastes (nil for
	// a command or a "!" command): Claude Code sends each paste between
	// <pasted_content> tags (ccprompt.TagPastes).
	Parts   []ccprompt.PasteSegment
	Command string // "help" for "/help x" (lowercased, without the slash)
	Args    string // "x"
	Queue   bool   // composer:queueSubmit (deferred send)
	// Images are the pasted images whose `[Image #N]` chips are in Text.
	Images []Image
	Shell  bool // a "!" shell command (Text is the command)
	// Builtin: the command was picked from a built-in's row of the "/"
	// menu (Enter on the row, or Tab then Enter): it runs the built-in
	// even when a skill or custom command has its name.
	Builtin bool
}

// Interceptor sees keys before the built-in editing keys. Returning true
// consumes the key with the given Result.
type Interceptor func(m *Model, msg tea.KeyPressMsg) (Result, bool)

type snapshot struct {
	buf   []rune
	cur   int
	shell bool
	// browse marks the draft that a history pick replaced: undoing it
	// ends the browse and brings the draft back (Claude Code 2.1.348,
	// D348-25).
	browse bool
}

// Model is the composer state. It is owned by the bubbletea Update loop.
type Model struct {
	opts    Options
	noEmoji bool // emojiCompletionEnabled false
	buf     []rune
	cur     int
	shell   bool // "!" shell mode
	history *History

	// History browsing (readline style: edits to a recalled entry are
	// kept while browsing, and the draft comes back at the bottom).
	browse    []string
	histIdx   int // -1 when not browsing
	histDraft *stashed
	histEdits map[int]string
	// histShown is the text Up/Down last put in the composer (an entry
	// or its kept edit): while the draft still equals it, completions
	// are suppressed (histSuppressed).
	histShown string
	recalls   []HistoryEntry // drafts cleared with Ctrl+C / Esc Esc
	// clearedPending: the newest cleared draft has not been restored yet
	// (the next Up on the empty composer restores it first).
	clearedPending bool

	stash *stashed

	// Paste placeholders: number → content.
	pastes map[int]string
	pasteN int
	// images are the pasted images by chip number; imageN is the last
	// number given (images.go).
	images    map[int]Image
	imageN    int
	lastPaste int
	// inline are the pastes left in the draft as text that are long
	// enough to be tagged as pasted (ccprompt.PasteMinChars).
	inline []string

	undo           []snapshot
	redo           []snapshot
	lastWordInsert bool
	kill           *KillRing
	lastKill       bool // the previous key killed text (consecutive kills join)
	yank           struct {
		active     bool
		start, end int
	}
	lastDeleted []rune

	sources       []func() []MenuItem
	mentions      mentionState
	menuSel       int
	menuMoved     bool // an arrow key moved in the menu since the query changed
	menuQueryLast string
	menuDismissed bool
	// pickedBuiltin is the built-in command whose menu row Tab completed
	// ("" when none): Enter then runs the built-in.
	pickedBuiltin string
	mid           midSlash // the mid-input "/" token of the last edit (menu.go)
	midOpen       bool     // the mid-input menu had rows after the last edit

	vim *vimState

	layoutMemo layoutMemo // the last layout (virtual.go)
	frame      frameMemo  // per-frame memo (menu.go)

	placeholder  string
	pill         string // leading pill (SetLeadingPill)
	promptLit    bool   // SetPromptLit
	disabled     string
	scroll       int
	lastAvail    int // text width of the last View (for visual Up/Down)
	margin       int // columns right of the text the caret may stand in (gutter)
	drawCaret    bool
	interceptors []Interceptor
	markers      []Marker
}

// New builds a composer and restores the session's draft and stash.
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
	m := &Model{
		opts:    o,
		history: &History{path: o.HistoryPath, off: o.NoHistory},
		histIdx: -1,
		pastes:  map[int]string{},
		kill:    &KillRing{},
	}
	m.loadDrafts()
	return m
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

// SetSession records the session id stored with new history entries. On
// a switch the old session's draft and stash are saved and the new
// session's restored.
func (m *Model) SetSession(id string) {
	if id == m.opts.SessionID {
		return
	}
	_ = m.SaveDraft()
	m.opts.SessionID = id
	m.stash = nil
	m.loadDrafts()
}

// SetSessionPrompts sets Options.SessionPrompts (the attached session's
// prompts, merged into history).
func (m *Model) SetSessionPrompts(fn func() []HistoryEntry) { m.opts.SessionPrompts = fn }

// SetShellCheck sets Options.ShellUnavailable (why "!" shell mode cannot
// run now; "" when it can).
func (m *Model) SetShellCheck(fn func() string) { m.opts.ShellUnavailable = fn }

// SetCommandArgs sets the source of slash-command argument completions.
func (m *Model) SetCommandArgs(fn func(draft string) ArgList) { m.opts.CommandArgs = fn }

// SetPlaceholder sets the dim text shown when the draft is empty.
func (m *Model) SetPlaceholder(s string) { m.placeholder = s }

// SetLeadingPill sets the pill drawn before the draft (Claude Code's
// leadingPill: the connected editor's selection, `[⧉ 2 lines selected] `,
// in the ide colour); "" removes it. Backspace at the draft's start
// deletes it (Result.PillDeleted).
func (m *Model) SetLeadingPill(s string) { m.pill = s }

// LeadingPill is the pill drawn before the draft.
func (m *Model) LeadingPill() string { return m.pill }

// SetPromptLit draws the "❯" in the terminal's default colour (the
// conversation's composer while no turn runs); otherwise it is dim, as
// in the agents view and while a turn runs.
func (m *Model) SetPromptLit(on bool) { m.promptLit = on }

// SetEmojiCompletion is emojiCompletionEnabled (default on): off, ":name"
// neither opens the shortcode menu nor turns into an emoji.
func (m *Model) SetEmojiCompletion(on bool) { m.noEmoji = !on }

// Placeholder returns the placeholder text.
func (m *Model) Placeholder() string { return m.placeholder }

// SetDisabled disables input with a reason shown dimmed ("" enables).
func (m *Model) SetDisabled(reason string) { m.disabled = reason }

// Disabled returns the disabled reason ("" when enabled).
func (m *Model) Disabled() string { return m.disabled }

// AddInterceptor registers a key interceptor.
func (m *Model) AddInterceptor(fn Interceptor) { m.interceptors = append(m.interceptors, fn) }

// Mark styles the draft's runes [Start, End) with Tok in the view.
type Mark struct {
	Start, End int
	Tok        theme.Token
	// Spec, when set, styles the range instead of Tok (a colour of the
	// user's, an underline).
	Spec *theme.Spec
	// Virtual, when set, is a text drawn before rune Start in the mark's
	// style instead of a range: in no offset, never under the caret,
	// counted in the soft wrap; a tab is four spaces, a newline ends the
	// row, other control characters are dropped. None in the empty box.
	Virtual string
}

// Marker returns the marks for a draft (for example a keyword the app
// treats specially). It must be cheap and pure: it runs on every View.
type Marker func(buf []rune) []Mark

// AddMarker registers a Marker. The composer's own marks (paste
// placeholders, the search match, the vim selection) are drawn over it.
func (m *Model) AddMarker(fn Marker) { m.markers = append(m.markers, fn) }

// History exposes the prompt history file.
func (m *Model) History() *History { return m.history }

// KillRing exposes the kill ring.
func (m *Model) KillRing() *KillRing { return m.kill }

func (m *Model) theme() *theme.Theme    { return m.opts.Theme }
func (m *Model) glyphs() *term.GlyphSet { return m.opts.Glyphs }

// ---- modes and contexts ----

// Contexts returns the keymap contexts of the composer's state, innermost
// first.
func (m *Model) Contexts() []string {
	if m.disabled != "" {
		return []string{CtxComposer}
	}
	var out []string
	if m.MenuOpen() {
		out = append(out, CtxAutocomplete)
	}
	switch m.VimMode() {
	case "insert":
		out = append(out, CtxVimInsert)
	case "normal":
		out = append(out, CtxVimNormal)
	case "visual":
		out = append(out, CtxVimVisual)
	default:
		out = append(out, CtxComposer)
	}
	return out
}

// Mode names the input mode for the footer: "shell",
// "vim-insert", "vim-normal", "vim-visual" or "".
func (m *Model) Mode() string {
	switch {
	case m.disabled != "":
		return ""
	case m.shell:
		return "shell"
	case m.vim != nil:
		return "vim-" + m.VimMode()
	}
	return ""
}

// RuleLabel is the label the composer puts on the left of its top rule:
// the vim mode (`-- INSERT --`, `-- NORMAL --`, `-- VISUAL --`).
func (m *Model) RuleLabel() string {
	if m.disabled != "" {
		return ""
	}
	return m.vimLabel()
}

// RuleTitle is the rule title the composer asks for: `History N/M`
// while browsing history ("" otherwise, when the app shows the session
// name).
func (m *Model) RuleTitle() string {
	if m.histIdx < 0 {
		return ""
	}
	return fmt.Sprintf("History %d/%d", len(m.browse)-m.histIdx, len(m.browse))
}

// Escape runs the composer's part of the Esc stack (design §5.5): close
// a menu, or leave shell mode on an empty command. It reports whether it consumed the key.
func (m *Model) Escape() bool {
	switch {
	case m.MenuOpen():
		m.CloseMenu()
		return true
	case m.shell && len(m.buf) == 0:
		m.shell = false
		return true
	}
	return false
}

// ---- draft accessors ----

// Value returns the raw draft (placeholders unexpanded).
func (m *Model) Value() string { return string(m.buf) }

// Expanded returns the draft with paste placeholders expanded.
func (m *Model) Expanded() string { return m.expand(m.buf) }

// SetValue replaces the draft and puts the cursor at the end. It ends
// history browsing.
func (m *Model) SetValue(s string) {
	m.pushUndo(false)
	m.endBrowse()
	m.clearedPending = false
	m.buf = []rune(s)
	m.cur = len(m.buf)
	m.changed()
}

// Empty reports an empty draft (and not in shell mode).
func (m *Model) Empty() bool { return len(m.buf) == 0 && !m.shell }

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

// Clear empties the draft into the kill ring and remembers it so Up
// restores it (Ctrl+C / Esc Esc, design §5.5; the ten most recent cleared
// drafts, COMP-08). Shell mode ends.
func (m *Model) Clear() {
	if len(m.buf) == 0 && !m.shell {
		return
	}
	m.pushUndo(false)
	text := string(m.buf)
	if m.shell {
		text = "!" + text
	}
	m.endBrowse()
	if len(m.buf) > 0 {
		m.kill.Push(string(m.buf))
	}
	m.remember(text)
	m.clearedPending = strings.TrimSpace(text) != ""
	m.buf = nil
	m.cur = 0
	m.shell = false
	m.changed()
}

// HistoryIndex is how many steps back in the prompt history the draft
// is (-1: not browsing).
func (m *Model) HistoryIndex() int { return m.histIdx }

// HistoryPosition reports the browsing position for the "History 26/26"
// rule title (pos counts from the oldest; total is the browse list size).
func (m *Model) HistoryPosition() (pos, total int, browsing bool) {
	if m.histIdx >= 0 {
		return len(m.browse) - m.histIdx, len(m.browse), true
	}
	return 0, len(m.browseList()), false
}

// ---- actions ----

// Do runs a remappable action resolved by the app's keymap.
func (m *Model) Do(action string) Result {
	if m.disabled != "" {
		switch action {
		case ActionSubmit, ActionNewline, ActionQueueSubmit, ActionUndo, ActionRedo, ActionHistoryPrev,
			ActionHistoryNext, ActionStash, ActionSearch, ActionExpandPaste:
			return Result{Handled: true}
		}
		return Result{}
	}
	switch action {
	case ActionMenuAccept, ActionMenuPrev, ActionMenuNext:
	default:
		m.yank.active, m.lastKill = false, false
	}
	switch action {
	case ActionSubmit:
		if _, t, ok := m.selectedRow(); ok && t.kind == menuArg {
			if m.submitArg() {
				return Result{Handled: true}
			}
			return m.submit(false)
		} else if ok && t.kind != menuSlash {
			// Enter picks the selected "@", ":" or mid-input "/" row. A
			// mid-input row whose word the caret has left is not taken:
			// the prompt is sent as typed.
			if m.acceptMenu(false) || t.kind != menuSlashMid {
				return Result{Handled: true}
			}
		}
		return m.submit(false)
	case ActionQueueSubmit:
		return m.submit(true)
	case ActionNewline:
		m.pushUndo(false)
		m.dropChipSpace(m.cur)
		m.insertRunes([]rune{'\n'})
		return Result{Handled: true}
	case ActionUndo:
		m.doUndo()
		return Result{Handled: true}
	case ActionRedo:
		m.doRedo()
		return Result{Handled: true}
	case ActionExpandPaste:
		return m.expandPaste()
	case ActionHistoryPrev:
		return Result{Handled: m.up()}
	case ActionHistoryNext:
		// Ctrl+N past the last row, outside history, goes where Down
		// goes (the footer), as in Claude Code 2.1.339.
		if !m.Browsing() && m.arrowsFree() && m.OnLastRow() {
			down := tea.KeyPressMsg{Code: tea.KeyDown}
			for _, fn := range m.interceptors {
				if r, ok := fn(m, down); ok {
					return r
				}
			}
		}
		return Result{Handled: m.down()}
	case ActionMenuAccept:
		if !m.MenuOpen() {
			if m.shell && m.shellComplete() {
				return Result{Handled: true}
			}
			return Result{}
		}
		return Result{Handled: m.acceptMenu(true)}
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
	case ActionMenuDismiss:
		if !m.MenuOpen() {
			return Result{}
		}
		m.CloseMenu()
		return Result{Handled: true}
	case ActionStash:
		return m.toggleStash()
	case ActionVimNormal:
		if m.vim == nil || m.vim.mode == vimNormal {
			return Result{}
		}
		m.vimToNormal()
		return Result{Handled: true}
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
	if m.vim != nil {
		if r, ok := m.vimHandle(msg); ok {
			return r
		}
		if m.vim.mode != vimInsert && msg.Text != "" && !msg.Mod.Contains(tea.ModCtrl) && !msg.Mod.Contains(tea.ModAlt) {
			return Result{Handled: true} // NORMAL never types
		}
	}
	prevYank, prevKill := m.yank.active, m.lastKill
	m.yank.active, m.lastKill = false, false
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
	case "alt+b", "ctrl+left", "alt+left":
		m.breakGroup()
		m.cur = m.wordLeft(bounds, m.cur)
	case "alt+f", "ctrl+right", "alt+right":
		m.breakGroup()
		m.cur = m.wordRight(bounds, m.cur)
	case "backspace", "ctrl+h", "shift+backspace":
		if m.cur == 0 && m.pill != "" && !m.shell {
			m.pill = ""
			return Result{Handled: true, PillDeleted: true}
		}
		if m.cur == 0 {
			if m.shell && len(m.buf) == 0 {
				m.shell = false // Backspace on an empty command leaves shell mode
				m.changed()
			}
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
			m.killText(string(m.buf[m.cur:end]), false, prevKill)
			m.deleteRange(m.cur, end)
		}
	case "ctrl+u":
		start := lineStart(m.buf, m.cur)
		if start < m.cur {
			m.pushUndo(false)
			m.killText(string(m.buf[start:m.cur]), true, prevKill)
			n := m.cur - start
			m.deleteRange(start, m.cur)
			if n >= 3 { // Claude Code 2.1.339: only a kill of 3+ characters
				return Result{Handled: true, Toast: "ctrl+y to paste deleted text", ToastFor: 5 * time.Second}
			}
		}
	case "ctrl+w":
		if start := m.wordRubout(bounds, m.cur, true); start < m.cur {
			m.pushUndo(false)
			m.killText(string(m.buf[start:m.cur]), true, prevKill)
			m.deleteRange(start, m.cur)
		}
	case "alt+backspace", "ctrl+backspace":
		if start := m.wordRubout(bounds, m.cur, false); start < m.cur {
			m.pushUndo(false)
			m.killText(string(m.buf[start:m.cur]), true, prevKill)
			m.deleteRange(start, m.cur)
		}
	case "alt+d", "alt+delete":
		if end := m.wordRight(bounds, m.cur); end > m.cur {
			m.pushUndo(false)
			m.killText(string(m.buf[m.cur:end]), false, prevKill)
			m.deleteRange(m.cur, end)
		}
	case "ctrl+y":
		if s := m.kill.Top(); s != "" {
			m.pushUndo(false)
			start := m.cur
			m.insertRunes([]rune(s))
			m.yank.active, m.yank.start, m.yank.end = true, start, m.cur
		}
	case "alt+y":
		// Yank-pop: straight after a yank, replace it with the next older
		// kill (COMP-03).
		if !prevYank || m.kill.Len() < 2 || m.yank.end > len(m.buf) {
			return Result{Handled: true}
		}
		s := []rune(m.kill.Rotate())
		nb := append(append(append([]rune{}, m.buf[:m.yank.start]...), s...), m.buf[m.yank.end:]...)
		m.buf = nb
		m.cur = m.yank.start + len(s)
		m.yank.active, m.yank.end = true, m.cur
		m.changed()
	case "up":
		return Result{Handled: m.up()}
	case "down":
		return Result{Handled: m.down()}
	default:
		if msg.Text == "" || msg.Mod.Contains(tea.ModCtrl) || msg.Mod.Contains(tea.ModAlt) || msg.Mod.Contains(tea.ModSuper) {
			return Result{}
		}
		if msg.Text == "!" && m.cur == 0 && len(m.buf) == 0 {
			r, ok := m.shellBang()
			if ok {
				return r
			}
			m.InsertText(msg.Text)
			r.Handled = true
			return r
		}
		if msg.Text == ":" && !m.noEmoji && m.emojiClose() {
			return Result{Handled: true}
		}
		m.InsertText(msg.Text)
	}
	return Result{Handled: true}
}

// killText puts killed text in the ring: a kill straight after another
// joins it (in front for backward kills), so one yank brings back both.
func (m *Model) killText(s string, backward, join bool) {
	if join && m.kill.Len() > 0 {
		m.kill.AppendTop(s, backward)
	} else {
		m.kill.Push(s)
	}
	m.lastKill = true
}

// emojiClose converts ":name" before the caret into its emoji when ":" is
// typed right after a known shortcode.
func (m *Model) emojiClose() bool {
	i := m.cur
	for i > 0 && m.buf[i-1] != ':' && isShortcodeQuery(string(m.buf[i-1])) {
		i--
	}
	if i == 0 || i == m.cur || m.buf[i-1] != ':' {
		return false
	}
	if i >= 2 && !isSpaceRune(m.buf[i-2]) {
		return false
	}
	e, ok := Emoji(string(m.buf[i:m.cur]))
	if !ok {
		return false
	}
	m.pushUndo(false)
	start := i - 1
	nb := append(append(append([]rune{}, m.buf[:start]...), []rune(e)...), m.buf[m.cur:]...)
	m.buf = nb
	m.cur = start + len([]rune(e))
	m.changed()
	return true
}

func isSpaceRune(r rune) bool { return r == ' ' || r == '\n' || r == '\t' }

// expandPaste expands the paste placeholder at (or just before) the
// caret, or else the last one in the draft (Alt+V, plan D4).
func (m *Model) expandPaste() Result {
	spans := placeholderSpans(m.buf, m.pastes)
	if len(spans) == 0 {
		return Result{Handled: true, Toast: "no collapsed paste to expand", ToastFor: 3 * time.Second}
	}
	sp := spans[len(spans)-1]
	for _, s := range spans {
		if m.cur >= s.start && m.cur <= s.end {
			sp = s
			break
		}
	}
	m.pushUndo(false)
	rs := []rune(m.pastes[sp.n])
	nb := append(append(append([]rune{}, m.buf[:sp.start]...), rs...), m.buf[sp.end:]...)
	m.buf = nb
	m.cur = sp.start + len(rs)
	if m.lastPaste == sp.n {
		m.lastPaste = 0
	}
	m.changed()
	return Result{Handled: true}
}

// HandlePaste inserts bracketed-paste content: sanitised, and collapsed
// into a `[Pasted text #N +L lines]` placeholder when it is longer than
// 800 characters or 3 lines. Pasting the same content again while that
// placeholder is in the draft expands it in place. Invisible characters
// (zero-width, bidi controls, tag characters) are removed with a toast.
func (m *Model) HandlePaste(content string) Result {
	if m.disabled != "" {
		return Result{Handled: true}
	}
	s, removed := sanitizePasteCount(content)
	note := ""
	if removed > 0 {
		note = fmt.Sprintf("removed %d invisible characters", removed)
	}
	if s == "" {
		return Result{Handled: true, Toast: note, ToastFor: 3 * time.Second}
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
		m.insertRunes([]rune(pastePlaceholder(m.pasteN, s)))
		toast := "paste again to expand"
		if note != "" {
			toast += " · " + note
		}
		return Result{Handled: true, Toast: toast, ToastFooter: true}
	}
	m.insertRunes([]rune(s))
	if t := strings.TrimSpace(s); utf8.RuneCountInString(t) >= ccprompt.PasteMinChars {
		m.inline = append(m.inline, t)
	}
	if note != "" {
		return Result{Handled: true, Toast: note, ToastFor: 3 * time.Second}
	}
	return Result{Handled: true}
}

// pastePlaceholder is Claude Code's chip for a collapsed paste: the
// number of line breaks in the text follows the id, and nothing when it
// has none (live 2.1.358: twelve lines read `[Pasted text #1 +11
// lines]`, one long line `[Pasted text #2]`).
func pastePlaceholder(n int, text string) string {
	if nl := strings.Count(text, "\n"); nl > 0 {
		return fmt.Sprintf("[Pasted text #%d +%d lines]", n, nl)
	}
	return fmt.Sprintf("[Pasted text #%d]", n)
}

// SanitizePaste normalises pasted text: CRLF and CR become LF, escape
// sequences, C0/C1 controls (except TAB and LF), bidi controls, stray
// zero-width characters and Unicode tag characters are removed, and tabs
// expand to 4-column stops (the draft never holds a tab, so widths stay
// exact).
func SanitizePaste(s string) string {
	out, _ := sanitizePasteCount(s)
	return out
}

// sanitizePasteCount is SanitizePaste plus the number of invisible
// characters (bidi, zero-width, tags) it removed.
func sanitizePasteCount(s string) (string, int) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = ansi.Strip(s)
	rs := []rune(s)
	var b strings.Builder
	col, removed := 0, 0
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
		case term.IsBidiControl(r), isTagRune(r) && !inTagSequence(rs, i):
			removed++ // Trojan Source and ASCII-smuggling characters
		case term.IsZeroWidth(r):
			if r == 0x200d && i > 0 && i+1 < len(rs) && isEmojiRune(rs[i-1]) && isEmojiRune(rs[i+1]) {
				b.WriteRune(r)
			} else {
				removed++
			}
		default:
			b.WriteRune(r)
			col++
		}
	}
	return b.String(), removed
}

// isTagRune reports Unicode tag characters (U+E0000–U+E007F), which can
// hide instructions in otherwise invisible text.
func isTagRune(r rune) bool { return r >= 0xe0000 && r <= 0xe007f }

// inTagSequence reports a tag character that belongs to an emoji flag
// sequence (black flag U+1F3F4 followed by tags), which is kept.
func inTagSequence(rs []rune, i int) bool {
	for j := i - 1; j >= 0; j-- {
		if rs[j] == 0x1f3f4 {
			return true
		}
		if !isTagRune(rs[j]) {
			return false
		}
	}
	return false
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

// typedHiddenCommand reports that the command token is exactly the name
// of a command the menu does not list (IsCommand).
func (m *Model) typedHiddenCommand() bool {
	q, ok := m.menuQuery()
	if !ok || q == "" || m.opts.IsCommand == nil || !m.opts.IsCommand(q) {
		return false
	}
	for _, it := range m.MenuItems() {
		for _, n := range append([]string{it.Name}, it.Aliases...) {
			if strings.EqualFold(n, q) {
				return false // listed: the menu's own exact match applies
			}
		}
	}
	return true
}

// commandLike reports whether the first word of text, which starts with
// "/", has only the characters of a command name (Claude Code's test:
// letters, digits, ":", "_" and "-"); any other first word is a file
// path.
func commandLike(text string) bool {
	name := text[1:]
	if i := strings.IndexAny(name, " \n"); i >= 0 {
		name = name[:i]
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == ':' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func (m *Model) submit(queue bool) Result {
	// "\" then Enter inserts a newline (design §5.2).
	if m.cur > 0 && m.buf[m.cur-1] == '\\' && lineEnd(m.buf, m.cur) == m.cur {
		m.pushUndo(false)
		m.buf[m.cur-1] = '\n'
		m.dropChipSpace(m.cur - 1)
		m.changed()
		return Result{Handled: true}
	}
	builtin := false
	if m.MenuOpen() && !m.typedHiddenCommand() {
		if it, ok := m.selectedItem(); ok {
			builtin = it.Builtin
			if it.Unavailable != "" {
				// The command cannot run, so its text has no further use:
				// clear it like Ctrl+C (Up restores it). Left in place, the
				// next command typed was glued onto it ("/context/cost").
				m.Clear()
				return Result{Handled: true, Toast: "/" + it.Name + ": " + it.Unavailable, ToastFor: 4 * time.Second}
			}
			rest := strings.TrimLeft(string(m.buf[m.firstTokenEnd():]), " ")
			v := "/" + it.Name
			if r, _, ok := m.selectedRow(); ok && r.insert != "" {
				v = strings.TrimSpace(r.insert) // the alias the query matched
			}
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
	sub := &Submission{Text: text, Queue: queue, Shell: m.shell}
	if !m.shell {
		sub.Images = m.imagesIn(m.buf)
	}
	if !m.shell && !(strings.HasPrefix(text, "/") && len(text) > 1 && text[1] != ' ' && commandLike(text)) {
		// A text whose first word is a file path (`/src/x.go fix this`)
		// may be sent as a prompt: it keeps its parts.
		sub.Parts = m.pasteParts()
	}
	if !m.shell && strings.HasPrefix(text, "/") && len(text) > 1 && text[1] != ' ' {
		body := text[1:]
		name, args, _ := strings.Cut(body, " ")
		if i := strings.IndexByte(name, '\n'); i >= 0 {
			name, args = name[:i], body[i+1:]
		}
		sub.Command = strings.ToLower(name)
		sub.Args = strings.TrimSpace(args)
		sub.Builtin = builtin || (m.pickedBuiltin != "" && m.pickedBuiltin == sub.Command)
	}
	m.pickedBuiltin = ""
	hist := text
	// The history file keeps the prompt as typed: collapsed pastes stay
	// placeholders, with their texts beside them.
	display, pastes := "", map[int]string(nil)
	if spans := placeholderSpans(m.buf, m.pastes); len(spans) > 0 && removed == 0 {
		display = strings.TrimRight(string(m.buf), "\n")
		pastes = make(map[int]string, len(spans))
		for _, sp := range spans {
			pastes[sp.n] = m.pastes[sp.n]
		}
	}
	if m.shell {
		hist = "!" + text
		if display != "" {
			display = "!" + display
		}
	}
	// A recalled prompt sent in place of a draft: Ctrl+_ after the send
	// brings the draft back (Claude Code 2.1.348, D348-25).
	var replaced *stashed
	if m.histIdx >= 0 && !m.histDraft.empty() {
		replaced = m.histDraft
	}
	m.endBrowse()
	m.clearedPending = false
	_ = m.history.Append(HistoryEntry{TS: m.opts.Now().UTC(), Workspace: m.opts.Workspace, SessionID: m.opts.SessionID, Text: hist, Display: display, Pastes: pastes})
	m.buf, m.cur = nil, 0
	m.shell = false
	m.pastes = map[int]string{}
	m.pasteN, m.lastPaste = 0, 0
	m.inline = nil
	m.undo, m.redo = nil, nil
	if replaced != nil {
		m.undo = []snapshot{{buf: []rune(replaced.Text), cur: replaced.Cursor, shell: replaced.Shell}}
		for n, c := range replaced.Pastes {
			m.pastes[n] = c
		}
		m.pasteN = max(m.pasteN, replaced.PasteN)
	}
	m.lastWordInsert = false
	m.scroll = 0
	m.changed()
	r := Result{Handled: true, Submit: sub}
	if removed > 0 {
		r.Toast = fmt.Sprintf("removed %d invisible characters", removed)
		r.ToastFor = 3 * time.Second
	}
	return r
}

// stripInvisible removes bidi controls, tag characters and zero-width
// characters (keeping ZWJ inside emoji sequences) and reports how many
// were removed (COMP-11).
func stripInvisible(s string) (string, int) {
	rs := []rune(s)
	out := rs[:0:0]
	removed := 0
	for i, r := range rs {
		if term.IsBidiControl(r) || (isTagRune(r) && !inTagSequence(rs, i)) || (term.IsZeroWidth(r) && !(r == 0x200d && i > 0 && i+1 < len(rs) && isEmojiRune(rs[i-1]) && isEmojiRune(rs[i+1]))) {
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

// pasteParts splits the draft into typed text and pastes, as Claude
// Code's composer does (bundle Be, ut): a collapsed paste is a paste,
// and so is a paste left as text that is still in the draft.
func (m *Model) pasteParts() []ccprompt.PasteSegment {
	var parts []ccprompt.PasteSegment
	typed := func(s string) {
		s, _ = stripInvisible(s)
		if s == "" {
			return
		}
		left := append([]string(nil), m.inline...)
		for len(left) > 0 {
			at, k := -1, -1
			for j, p := range left {
				if i := strings.Index(s, p); i >= 0 && (at < 0 || i < at) {
					at, k = i, j
				}
			}
			if at < 0 {
				break
			}
			p := left[k]
			left = append(left[:k], left[k+1:]...)
			if at > 0 {
				parts = append(parts, ccprompt.PasteSegment{Text: s[:at]})
			}
			parts = append(parts, ccprompt.PasteSegment{Text: p, Paste: true})
			s = s[at+len(p):]
		}
		if s != "" {
			parts = append(parts, ccprompt.PasteSegment{Text: s})
		}
	}
	rs := m.buf
	prev := 0
	for _, sp := range placeholderSpans(rs, m.pastes) {
		typed(string(rs[prev:sp.start]))
		p, _ := stripInvisible(m.pastes[sp.n])
		parts = append(parts, ccprompt.PasteSegment{Text: p, Paste: true})
		prev = sp.end
	}
	typed(strings.TrimRight(string(rs[prev:]), "\n"))
	return parts
}

// ---- editing primitives ----

func (m *Model) insertRunes(rs []rune) {
	nb := make([]rune, 0, len(m.buf)+len(rs))
	nb = append(nb, m.buf[:m.cur]...)
	nb = append(nb, rs...)
	nb = append(nb, m.buf[m.cur:]...)
	m.buf = nb
	m.cur += len(rs)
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
	m.changed()
}

// endBrowse stops history browsing. A draft that is no longer shown is
// remembered with the cleared drafts, so Up still finds it.
func (m *Model) endBrowse() {
	if m.histIdx >= 0 && !m.histDraft.empty() {
		text := m.histDraft.Text
		if m.histDraft.Shell {
			text = "!" + text
		}
		if text != m.currentText() {
			m.remember(text)
		}
	}
	m.histIdx = -1
	m.histDraft = nil
	m.histEdits = nil
}

// currentText is the draft as history stores it ("!" marks a shell
// command).
func (m *Model) currentText() string {
	if m.shell {
		return "!" + string(m.buf)
	}
	return string(m.buf)
}

// changed runs after every edit: it reopens a dismissed menu and resets
// the menu selection when the query changes.
func (m *Model) changed() {
	m.truncateLong()
	wasOpen := m.midOpen && !m.menuDismissed
	m.menuDismissed = false
	m.noteMid(wasOpen)
	t := m.activeToken()
	m.midOpen = t.kind == menuSlashMid
	q := fmt.Sprint(t.kind, ":", t.query)
	if q != m.menuQueryLast {
		if t.kind == menuMention && m.menuMoved && strings.HasPrefix(m.menuQueryLast, fmt.Sprint(menuMention, ":")) {
			// The arrowed "@" row is kept if the next results list it
			// (SetMentions decides).
			m.menuQueryLast = q
			return
		}
		m.menuSel = 0
		m.menuMoved = false
		m.menuQueryLast = q
	}
}

// stepLeft moves one grapheme (a placeholder is one unit).
func (m *Model) stepLeft(bounds []int, i int) int {
	for _, sp := range m.chipSpans() {
		if i > sp.start && i <= sp.end {
			return sp.start
		}
	}
	return prevBound(bounds, i)
}

// stepRight moves one grapheme (a placeholder is one unit).
func (m *Model) stepRight(bounds []int, i int) int {
	for _, sp := range m.chipSpans() {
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
	for _, sp := range m.chipSpans() {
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
	rows, vts := m.layout(avail)
	crow, ccol := caretRow(m.buf, rows, m.cur, avail, vts)
	t := crow + dir
	if t < 0 || t >= len(rows) {
		return false
	}
	m.breakGroup()
	r := rows[t]
	i := r.indexAtCol(m.buf, vts, ccol)
	lastOfLine := t+1 == len(rows) || rows[t+1].start != r.end || (r.end < len(m.buf) && m.buf[r.end] == '\n')
	if i == r.end && !lastOfLine && i > r.start {
		i = prevBound(graphemeBounds(m.buf), i)
	}
	m.cur = i
	return true
}

// ---- undo / redo ----

const undoLimit = 100

// pushUndo records the state before an edit. Consecutive word-character
// inserts coalesce into one undo step (undo works word by word). A new
// edit drops the redo stack.
func (m *Model) pushUndo(wordInsert bool) {
	if wordInsert && m.lastWordInsert {
		return
	}
	m.lastWordInsert = wordInsert
	m.undo = append(m.undo, snapshot{buf: append([]rune(nil), m.buf...), cur: m.cur, shell: m.shell})
	if len(m.undo) > undoLimit {
		m.undo = m.undo[len(m.undo)-undoLimit:]
	}
	m.redo = nil
}

func (m *Model) breakGroup() { m.lastWordInsert = false }

func (m *Model) doUndo() {
	m.lastWordInsert = false
	// Steps that changed nothing (an edit that was a no-op) are skipped,
	// so Ctrl+_ always changes the draft when it can.
	for len(m.undo) > 0 {
		s := m.undo[len(m.undo)-1]
		if s.browse || s.shell != m.shell || string(s.buf) != string(m.buf) {
			break
		}
		m.undo = m.undo[:len(m.undo)-1]
	}
	if len(m.undo) == 0 {
		return
	}
	s := m.undo[len(m.undo)-1]
	m.undo = m.undo[:len(m.undo)-1]
	if s.browse && m.histIdx >= 0 {
		// Undoing a history pick: the draft it replaced comes back and
		// the browse ends (the draft is shown again, so it is not kept
		// with the cleared drafts).
		m.histIdx, m.histDraft, m.histEdits = -1, nil, nil
	}
	m.redo = append(m.redo, snapshot{buf: append([]rune(nil), m.buf...), cur: m.cur, shell: m.shell})
	m.buf, m.cur, m.shell = s.buf, s.cur, s.shell
	m.changed()
}

func (m *Model) doRedo() {
	m.lastWordInsert = false
	if len(m.redo) == 0 {
		return
	}
	s := m.redo[len(m.redo)-1]
	m.redo = m.redo[:len(m.redo)-1]
	m.undo = append(m.undo, snapshot{buf: append([]rune(nil), m.buf...), cur: m.cur, shell: m.shell})
	m.buf, m.cur, m.shell = s.buf, s.cur, s.shell
	m.changed()
}

// ---- history ----

func (m *Model) historyPrev() bool {
	m.clearedPending = false
	if m.histIdx < 0 {
		list := m.browseList()
		if len(list) == 0 {
			return false
		}
		m.browse = list
		// The pick is its own undo step: Ctrl+_ brings back the draft
		// it replaced, typed text included (Claude Code 2.1.348).
		m.pushUndo(false)
		m.undo[len(m.undo)-1].browse = true
		m.histDraft = m.capture()
		m.histEdits = map[int]string{}
		m.histIdx = 0
	} else if m.histIdx+1 < len(m.browse) {
		m.saveHistEdit()
		m.histIdx++
	} else {
		return true // oldest entry: stay
	}
	m.showBrowsed(true)
	return true
}

func (m *Model) historyNext() bool {
	if m.histIdx < 0 {
		return false
	}
	m.saveHistEdit()
	if m.histIdx == 0 {
		d := m.histDraft
		m.histIdx, m.histDraft, m.histEdits = -1, nil, nil
		// The draft comes back with the caret at its start, like every
		// entry reached with Down (Claude Code; composer-keys.md row H5).
		m.buf, m.cur = []rune(d.Text), 0
		m.shell = d.Shell
		m.lastWordInsert = false
		m.changed()
		return true
	}
	m.histIdx--
	m.showBrowsed(false)
	return true
}

// saveHistEdit keeps an edit of the shown entry for when Up/Down returns
// to it.
func (m *Model) saveHistEdit() {
	if m.histIdx < 0 || m.histEdits == nil {
		return
	}
	if cur := m.currentText(); cur != m.browse[m.histIdx] {
		m.histEdits[m.histIdx] = cur
	} else {
		delete(m.histEdits, m.histIdx)
	}
}

// showBrowsed shows the entry at histIdx (an edited version if any). A
// "!command" entry comes back in shell mode. The caret goes to the end
// when walking up and to the start when walking down, so the next press
// of the same key continues the walk through a multi-line entry.
func (m *Model) showBrowsed(atEnd bool) {
	s := m.browse[m.histIdx]
	if e, ok := m.histEdits[m.histIdx]; ok {
		s = e
	}
	m.shell = false
	if strings.HasPrefix(s, "!") && m.shellReason() == "" {
		s, m.shell = s[1:], true
	}
	m.buf = []rune(s)
	m.cur = 0
	if atEnd {
		m.cur = len(m.buf)
	}
	m.histShown = m.currentText()
	m.lastWordInsert = false
	m.changed()
}

// histSuppressed reports a history entry shown as Up/Down left it: no
// completion menu, argument hint or shell ghost text, so Up and Down keep
// walking past "/effort", "/model x" or "!ls" (the owner's report). It is
// Claude Code's useTypeahead `suppressSuggestions` from the prompt
// input's `historyIndex>0 && !historyEdited` (historyEdited: the value
// differs from the one history navigation set). Any edit brings the
// completions back; reverting the edit suppresses them again.
func (m *Model) histSuppressed() bool {
	return m.histIdx >= 0 && m.currentText() == m.histShown
}

// ---- kill ring ----

// KillRing holds killed text (Ctrl+K/U/W, Alt+D, cleared drafts). Ctrl+Y
// yanks the newest entry; Alt+Y right after cycles to older ones.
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

// AppendTop joins s to the newest entry (before it when prepend), for
// consecutive kills.
func (k *KillRing) AppendTop(s string, prepend bool) {
	if len(k.entries) == 0 {
		k.Push(s)
		return
	}
	i := len(k.entries) - 1
	if prepend {
		k.entries[i] = s + k.entries[i]
	} else {
		k.entries[i] += s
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
