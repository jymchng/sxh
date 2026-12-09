// Package historypick is the Ctrl+R prompt history picker (COMP-06), as
// Claude Code 2.1.339 draws it (captures in
// docs/cc-parity/research/history-picker.md):
//
//	────────────────────────────────────────────────────────────
//	  Search prompts · everywhere
//	    ↑ 2 more                            ╭──────────────────╮
//	    1d ago   what does alpha/main.go do?│ Reply with the … │
//	    …                                   │                  │
//	  ❯ 25s ago  Reply with the word cherry ╰──────────────────╯
//	  ⌕ Filter history…
//
//	  ↑/↓ to navigate · ctrl+s to change scope · Enter to use · Esc to cancel
//
// The newest prompt is at the bottom and focused; ↑ (Ctrl+P, Ctrl+R)
// goes to older ones, ↓ (Ctrl+N) to newer ones, PgUp/PgDn by a page.
// Typing filters (substring matches first, then the prompts that hold
// the query's characters in order); Ctrl+S cycles the scope everywhere →
// session → project. Enter or Tab puts the prompt in the composer, Esc
// or Ctrl+C closes the picker and leaves the draft alone. The preview
// box sits right of the list from 100 columns, under it below.
//
// The pane never touches the composer: it returns a PickMsg.
package historypick

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ID is the pane's dialog ID.
const ID = "history-search"

// Scopes in Claude Code's order; the picker opens on "everywhere" and
// Ctrl+S moves to the next one.
var Scopes = []string{"session", "project", "everywhere"}

// Item is one prompt of the history.
type Item struct {
	// Display is the prompt as typed (collapsed pastes are placeholders):
	// its first line is the row, and the filter matches it.
	Display string
	// Expanded is the prompt with its pastes expanded: the preview shows
	// it, and the filter matches it too.
	Expanded string
	TS       time.Time
	// Ref is handed back in PickMsg.
	Ref any

	lower, expandedLower, firstLine string
}

// PickMsg reports the prompt chosen with Enter, Tab or a click.
type PickMsg struct{ Ref any }

// Loader returns the prompts of a scope, newest first; failed reports a
// history that could not be read.
type Loader func(scope string) (items []Item, failed bool)

type scopeList struct {
	items  []Item
	failed bool
}

// Picker is the pane.
type Picker struct {
	load  Loader
	vim   bool // the composer is in vim mode: one more hint
	scope int
	cache map[int]*scopeList

	query []rune
	cur   int

	focus, window int
	// hovered is the match under the mouse (-1: none): the preview
	// shows it instead of the focused one until the focus moves (Claude
	// Code's hovered ?? items[focus]).
	hovered int
	dn            int // list rows shown at the last View (0: not drawn yet)
	listTop       int // first list row in the last View
	nRows         int
	listW         int
	matches       []Item
}

// New opens the picker on "everywhere" with query (the composer's draft,
// as Claude Code pre-fills it).
func New(load Loader, query string, vim bool) *Picker {
	p := &Picker{load: load, vim: vim, scope: len(Scopes) - 1, cache: map[int]*scopeList{}}
	p.query = []rune(term.Sanitize(query, term.Inline))
	p.cur = len(p.query)
	p.refilter()
	return p
}

// Scope is the current scope's name.
func (p *Picker) Scope() string { return Scopes[p.scope] }

// Query is the filter text.
func (p *Picker) Query() string { return string(p.query) }

func (p *Picker) list() *scopeList {
	if l := p.cache[p.scope]; l != nil {
		return l
	}
	items, failed := p.load(Scopes[p.scope])
	for i := range items {
		it := &items[i]
		it.lower = strings.ToLower(it.Display)
		it.expandedLower = strings.ToLower(it.Expanded)
		it.firstLine, _, _ = strings.Cut(it.Display, "\n")
	}
	l := &scopeList{items: items, failed: failed}
	p.cache[p.scope] = l
	return l
}

// refilter recomputes the matches and puts the focus back on the newest.
func (p *Picker) refilter() {
	p.matches = filter(p.list().items, strings.ToLower(strings.TrimSpace(string(p.query))))
	p.focus, p.window, p.hovered = 0, 0, -1
}

// filter is Claude Code's history matcher: prompts that contain q (as
// typed or expanded) first, then the prompts that hold q's characters
// in order (as typed), each group newest first.
func filter(items []Item, q string) []Item {
	if q == "" {
		return items
	}
	var sub, fuzzy []Item
	for _, it := range items {
		switch {
		case strings.Contains(it.lower, q) || (it.expandedLower != it.lower && strings.Contains(it.expandedLower, q)):
			sub = append(sub, it)
		case subsequence(it.lower, q):
			fuzzy = append(fuzzy, it)
		}
	}
	return append(sub, fuzzy...)
}

func subsequence(s, q string) bool {
	i := 0
	for _, r := range q {
		j := strings.IndexRune(s[i:], r)
		if j < 0 {
			return false
		}
		i += j + len(string(r))
	}
	return true
}

// ---- dialogs.Dialog ----

func (p *Picker) ID() string                   { return ID }
func (p *Picker) Placement() dialogs.Placement { return dialogs.Pane }
func (p *Picker) Modal() bool                  { return true }
func (p *Picker) Contexts() []keymap.Context   { return []keymap.Context{keymap.HistorySearch} }

// KeepRows is how many transcript rows the picker leaves above it
// (Claude Code keeps 3, without the blank row other panes keep).
func (p *Picker) KeepRows() int { return 3 }

func (p *Picker) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

// HandleAction takes the HistorySearch actions (Ctrl+R next, Ctrl+S
// scope, Enter/Tab, Esc); every other key goes to HandleKey.
func (p *Picker) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case keymap.HistorySearchNext:
		p.move(1)
		return true, nil
	case keymap.HistorySearchPrev:
		p.move(-1)
		return true, nil
	case keymap.HistorySearchScope:
		p.scope = (p.scope + 1) % len(Scopes)
		p.refilter()
		return true, nil
	case keymap.HistorySearchAccept:
		return true, p.pick(p.focus)
	case keymap.HistorySearchCancel:
		return true, dialogs.Close(ID, "")
	}
	return false, nil
}

func (p *Picker) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	return p.key(msg.String(), msg)
}

// Interrupt closes the picker on Ctrl+C.
func (p *Picker) Interrupt(env dialogs.Env) (bool, tea.Cmd) {
	return true, dialogs.Close(ID, "")
}

// Paste types pasted text into the filter (one line).
func (p *Picker) Paste(text string) bool {
	p.insert(text)
	return true
}

func (p *Picker) page() int {
	if p.dn > 0 {
		return p.dn
	}
	return maxRows
}

func (p *Picker) key(k string, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	switch k {
	case "up", "ctrl+p":
		p.move(1)
	case "down", "ctrl+n":
		p.move(-1)
	case "pgup":
		p.move(p.page())
	case "pgdown":
		p.move(-p.page())
	case "enter", "tab":
		return true, p.pick(p.focus)
	case "esc":
		return true, dialogs.Close(ID, "")
	default:
		return true, p.edit(k, msg)
	}
	return true, nil
}

func (p *Picker) pick(i int) tea.Cmd {
	if i < 0 || i >= len(p.matches) {
		return nil
	}
	ref := p.matches[i].Ref
	return tea.Batch(dialogs.Close(ID, ""), func() tea.Msg { return PickMsg{Ref: ref} })
}

// move shifts the focus by d (positive: older), keeping it in view.
func (p *Picker) move(d int) {
	n := len(p.matches)
	if n == 0 {
		return
	}
	p.focus = min(max(p.focus+d, 0), n-1)
	p.hovered = -1
	dn := p.page()
	if p.focus < p.window {
		p.window = p.focus
	} else if p.focus >= p.window+dn {
		p.window = p.focus - dn + 1
	}
}

// Wheel scrolls the list by one row (up: older), leaving the focus.
func (p *Picker) Wheel(up bool) {
	d := -1
	if up {
		d = 1
	}
	p.window = min(max(p.window+d, 0), max(len(p.matches)-p.page(), 0))
}

// Click picks the prompt on row y of the pane (Claude Code's
// onItemClick).
func (p *Picker) Click(x, y int) tea.Cmd {
	if i, ok := p.rowAt(x, y); ok {
		return p.pick(i)
	}
	return nil
}

// Hover previews the prompt on row y of the pane (Claude Code's
// onItemHover): the focus stays, the preview follows the mouse.
// Leaving the list keeps the last row hovered, as Claude Code.
func (p *Picker) Hover(x, y int) {
	if i, ok := p.rowAt(x, y); ok {
		p.hovered = i
	}
}

// MouseMotion: the picker wants every motion (all-motion mouse mode).
func (p *Picker) MouseMotion() bool { return true }

// rowAt is the match drawn at (x, y) of the pane.
func (p *Picker) rowAt(x, y int) (int, bool) {
	r := y - p.listTop
	if r < 0 || r >= p.nRows || x >= p.listW {
		return 0, false
	}
	// The list is drawn bottom-up: its last row is the window's first.
	i := p.window + (p.nRows - 1 - r)
	if i >= p.window+p.page() || i >= len(p.matches) {
		return 0, false
	}
	return i, true
}

// shown is the match the preview shows.
func (p *Picker) shown() Item {
	if p.hovered >= 0 && p.hovered < len(p.matches) {
		return p.matches[p.hovered]
	}
	return p.matches[p.focus]
}

// edit applies a key to the filter field (Claude Code's text input):
// text at the caret, ←/→, Home/End (Ctrl+A/E), word moves, Backspace,
// Delete, Ctrl+W, Ctrl+U, Ctrl+K.
func (p *Picker) edit(k string, msg tea.KeyPressMsg) tea.Cmd {
	rs, c := p.query, max(0, min(p.cur, len(p.query)))
	set := func(r []rune, at int) {
		p.query, p.cur = r, at
		p.refilter()
	}
	switch k {
	case "left", "ctrl+b":
		p.cur = max(c-1, 0)
	case "right", "ctrl+f":
		p.cur = min(c+1, len(rs))
	case "home", "ctrl+a":
		p.cur = 0
	case "end", "ctrl+e":
		p.cur = len(rs)
	case "alt+left", "alt+b", "ctrl+left":
		p.cur = wordLeft(rs, c)
	case "alt+right", "alt+f", "ctrl+right":
		p.cur = wordRight(rs, c)
	case "backspace", "ctrl+h":
		if c > 0 {
			set(append(rs[:c-1:c-1], rs[c:]...), c-1)
		}
	case "delete", "ctrl+d":
		if c < len(rs) {
			set(append(rs[:c:c], rs[c+1:]...), c)
		}
	case "ctrl+w", "alt+backspace":
		w := wordLeft(rs, c)
		set(append(rs[:w:w], rs[c:]...), w)
	case "ctrl+u":
		set(append([]rune(nil), rs[c:]...), 0)
	case "ctrl+k":
		set(append([]rune(nil), rs[:c]...), c)
	case "space":
		p.insert(" ")
	default:
		if msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt|tea.ModSuper) == 0 {
			p.insert(msg.Text)
		}
	}
	return nil
}

func (p *Picker) insert(text string) {
	add := []rune(term.Sanitize(strings.ReplaceAll(text, "\n", " "), term.Inline))
	if len(add) == 0 {
		return
	}
	c := max(0, min(p.cur, len(p.query)))
	p.query = append(append(append([]rune{}, p.query[:c]...), add...), p.query[c:]...)
	p.cur = c + len(add)
	p.refilter()
}

func wordLeft(rs []rune, c int) int {
	for c > 0 && rs[c-1] == ' ' {
		c--
	}
	for c > 0 && rs[c-1] != ' ' {
		c--
	}
	return c
}

func wordRight(rs []rune, c int) int {
	for c < len(rs) && rs[c] == ' ' {
		c++
	}
	for c < len(rs) && rs[c] != ' ' {
		c++
	}
	return c
}

// ---- layout ----

const (
	maxRows      = 8 // list rows (Claude Code's visibleCount)
	minRows      = 2
	dateW        = 8 // the age column ("25s ago ")
	previewLines = 6
	previewWide  = 100 // from this width the preview is right of the list
)

// hints is the key line, wrapped to the pane.
func (p *Picker) hints(env dialogs.Env, w int) []string {
	var parts []string
	has := len(p.matches) > 0
	if has {
		parts = append(parts, "↑/↓ to navigate")
	}
	scopeKey := "ctrl+s"
	if env.Keys != nil {
		if ks := env.Keys.KeysFor(keymap.HistorySearch, keymap.HistorySearchScope); len(ks) > 0 {
			scopeKey = keymap.FormatKeys(ks[0])
		} else {
			scopeKey = ""
		}
	}
	if scopeKey != "" {
		parts = append(parts, scopeKey+" to change scope")
	}
	if p.vim {
		parts = append(parts, "Esc i / for commands")
	}
	if has {
		parts = append(parts, "Enter to use")
	}
	parts = append(parts, "Esc to cancel")
	text := strings.Join(parts, " · ")
	out := term.WrapIndent(text, w-2, "  ", "  ")
	for i, l := range out {
		out[i] = "  " + env.Theme.Render(theme.Subtle, strings.TrimPrefix(l, "  "))
	}
	return out
}

// chrome is the rows around the list: rule, title, filter, blank, hints.
func (p *Picker) chrome(env dialogs.Env, w int) int { return 4 + len(p.hints(env, w)) }

func (p *Picker) Height(env dialogs.Env, w int) int {
	h := p.chrome(env, w) + maxRows
	if w < previewWide && len(p.matches) > 0 {
		h += previewLines + 2
	}
	return h
}

func (p *Picker) View(env dialogs.Env, w, h int) []string {
	th := env.Theme
	hints := p.hints(env, w)
	chrome := 4 + len(hints)
	room := h - chrome
	rows := max(minRows, min(maxRows, room))
	n := len(p.matches)
	more := rows > minRows && n > rows
	dn := rows
	if more {
		dn--
	}
	if dn != p.dn {
		// Claude Code keeps the window and brings the focus into view.
		p.window = min(max(p.window, 0), max(n-dn, 0))
		p.window = max(p.window, p.focus-dn+1)
		p.dn = dn
	}

	out := []string{layout.Rule(w, env.Glyphs.Rule)}
	title := "  " + theme.Spec{Bold: true}.Render("Search prompts ") +
		boldOf(th, theme.Suggestion).Render(env.Glyphs.Sep+" "+Scopes[p.scope])
	out = append(out, term.Truncate(title, w))

	list := p.listRows(env, w, rows, dn, more)
	p.listTop, p.nRows = len(out), rows
	p.listW = 0
	for _, l := range list {
		p.listW = max(p.listW, term.Width(l))
	}
	wide := w >= previewWide
	var box []string
	if n > 0 {
		inner := wrapWidth(w)
		if wide {
			box = p.preview(env, p.shown().Expanded, w-2-(p.listW+2), rows, inner)
		} else {
			box = p.preview(env, p.shown().Expanded, w-4, room-rows, inner)
		}
	}
	if wide && len(box) > 0 {
		for i, l := range list {
			if i < len(box) {
				l = term.PadRight(l, p.listW+2) + box[i]
			}
			out = append(out, l)
		}
	} else {
		out = append(out, list...)
		for _, l := range box {
			out = append(out, "  "+l)
		}
	}
	out = append(out, p.filterLine(env, w))
	out = append(out, "")
	out = append(out, hints...)
	return layout.Fit(out, w, -1)
}

// listRows draws the list, bottom-up in rows rows: the newest visible
// prompt last, a "↑ N more  ↓ M more" row on top when the list scrolls
// (or arrows in the pointer column when it is too short for one).
func (p *Picker) listRows(env dialogs.Env, w, rows, dn int, more bool) []string {
	th := env.Theme
	n := len(p.matches)
	if n == 0 {
		out := []string{term.Truncate("  "+th.Render(theme.Subtle, p.emptyText()), w)}
		for len(out) < rows {
			out = append(out, "")
		}
		return out
	}
	end := min(p.window+dn, n)
	vis := p.matches[p.window:end]
	older := n - end
	newer := p.window
	textW := max(20, columnW(w)-dateW-1)
	var items []string
	for i := len(vis) - 1; i >= 0; i-- {
		idx := p.window + i
		focused := idx == p.focus
		ptr := "  "
		switch {
		case focused:
			ptr = th.Render(theme.Suggestion, env.Glyphs.Prompt) + " "
		case !more && i == len(vis)-1 && older > 0:
			ptr = th.Render(theme.Subtle, env.Glyphs.Up) + " "
		case !more && i == 0 && newer > 0:
			ptr = th.Render(theme.Subtle, env.Glyphs.Down) + " "
		}
		age := Age(env.Now, vis[i].TS)
		age += strings.Repeat(" ", max(0, dateW-term.Width(age)))
		text := " " + term.Truncate(term.Sanitize(vis[i].firstLine, term.Inline), textW)
		if focused {
			text = th.Render(theme.Suggestion, text)
		}
		items = append(items, term.Truncate("  "+ptr+th.Render(theme.Subtle, age)+text, w))
	}
	var out []string
	if more {
		var parts []string
		if older > 0 {
			parts = append(parts, th.Render(theme.Subtle, fmt.Sprintf("%s %d more", env.Glyphs.Up, older)))
		}
		if newer > 0 {
			parts = append(parts, th.Render(theme.Subtle, fmt.Sprintf("%s %d more", env.Glyphs.Down, newer)))
		}
		items = append([]string{"    " + strings.Join(parts, "  ")}, items...)
	}
	for i := len(items); i < rows; i++ {
		out = append(out, "")
	}
	return append(out, items...)
}

func (p *Picker) emptyText() string {
	l := p.list()
	q := strings.TrimSpace(string(p.query))
	switch {
	case l.failed:
		return "Couldn't read prompt history"
	case q != "":
		return `No prompts match "` + term.Truncate(q, 40) + `"`
	}
	return "No prompts yet"
}

// columnW is the list column budget (Claude Code: half the width less 3
// from 100 columns, else the width less 6).
func columnW(w int) int {
	if w >= previewWide {
		return (w - 6) / 2
	}
	return w - 6
}

// wrapWidth is the preview text width.
func wrapWidth(w int) int {
	if w >= previewWide {
		return max(20, w-columnW(w)-12)
	}
	return max(20, w-10)
}

// preview draws the rounded, dim box of the focused prompt: at most 6
// lines (blank lines dropped) wrapped to inner cells, then "… +N lines"
// for what does not fit. avail is the rows it may take; it is not drawn
// below 4.
func (p *Picker) preview(env dialogs.Env, text string, boxW, avail, inner int) []string {
	lines := min(previewLines, avail-2)
	if lines < 2 || boxW < 6 {
		return nil
	}
	var src []string
	for _, l := range strings.Split(text, "\n") {
		if strings.TrimSpace(l) != "" {
			src = append(src, term.Sanitize(l, term.Inline))
		}
	}
	shown := src[:min(lines, len(src))]
	cut := make([]string, len(shown))
	extra := 0
	for i, l := range shown {
		cut[i] = term.TruncateWith(l, inner*lines, "")
		if d := term.Width(l) - term.Width(cut[i]); d > 0 {
			extra += (d + inner - 1) / inner
		}
	}
	var wrapped []string
	for _, l := range term.Wrap(strings.Join(cut, "\n"), inner) {
		if strings.TrimSpace(l) != "" {
			wrapped = append(wrapped, l)
		}
	}
	hidden := len(src) - len(shown) + extra
	keep := lines
	if len(wrapped) > lines || hidden > 0 {
		keep = lines - 1
	}
	keep = min(keep, len(wrapped))
	body := wrapped[:keep]
	rest := len(wrapped) - keep + hidden
	th := env.Theme
	g := env.Glyphs
	faint := theme.Spec{Faint: true}
	innerW := boxW - 4
	out := []string{faint.Render(g.RoundTL + strings.Repeat(g.BoxH, boxW-2) + g.RoundTR)}
	row := func(s string) string {
		return faint.Render(g.BoxV) + " " + term.PadRight(s, innerW) + " " + faint.Render(g.BoxV)
	}
	for _, l := range body {
		out = append(out, row(th.Render(theme.Subtle, term.Truncate(l, innerW))))
	}
	if rest > 0 {
		unit := "lines"
		if rest == 1 {
			unit = "line"
		}
		out = append(out, row(th.Render(theme.Subtle, fmt.Sprintf("%s +%d %s", g.Ellipsis, rest, unit))))
	}
	for len(out) < lines+1 {
		out = append(out, row(""))
	}
	return append(out, faint.Render(g.RoundBL+strings.Repeat(g.BoxH, boxW-2)+g.RoundBR))
}

// filterLine is `⌕ <query>` with the caret drawn as a reverse cell, or
// the placeholder `Filter history…` with its first letter reversed.
func (p *Picker) filterLine(env dialogs.Env, w int) string {
	th := env.Theme
	rev := theme.Spec{Reverse: true}
	s := "  " + th.Render(theme.Suggestion, env.Glyphs.Search) + " "
	if len(p.query) == 0 {
		ph := []rune("Filter history" + env.Glyphs.Ellipsis)
		s += rev.Render(string(ph[0])) + th.Render(theme.Subtle, string(ph[1:]))
	} else {
		c := max(0, min(p.cur, len(p.query)))
		s += string(p.query[:c])
		if c < len(p.query) {
			s += rev.Render(string(p.query[c])) + string(p.query[c+1:])
		} else {
			s += rev.Render(" ")
		}
	}
	return term.Truncate(s, w)
}

func boldOf(th *theme.Theme, tok theme.Token) theme.Spec {
	sp := th.Spec(tok)
	sp.Bold = true
	return sp
}

// Age is Claude Code's narrow relative time: "25s ago", "40m ago",
// "5h ago", "1d ago", "2w ago", "3mo ago", "1y ago".
func Age(now, t time.Time) string {
	s := int64(now.Sub(t) / time.Second)
	if s < 0 {
		s = 0
	}
	units := []struct {
		sec  int64
		name string
	}{{31536000, "y"}, {2592000, "mo"}, {604800, "w"}, {86400, "d"}, {3600, "h"}, {60, "m"}, {1, "s"}}
	for _, u := range units {
		if s >= u.sec {
			return fmt.Sprintf("%d%s ago", s/u.sec, u.name)
		}
	}
	return "0s ago"
}
