package kit

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ExtRevKey is the session Ext key the app bumps whenever the daemon says
// extension state changed (mcp.status_changed, extensions.reloaded); an
// open Browser watching it asks for fresh data.
const ExtRevKey = "tui4x.ext_rev"

// BackValue is the Value of a Doc action that returns to the list.
const BackValue = "back"

// Back is the usual last action of a detail view.
func Back(label string) dialogs.Option { return dialogs.Option{Label: label, Value: BackValue} }

// Row is one line of a Browser list. A row without a Key is a group
// heading (not selectable).
type Row struct {
	Key    string
	Glyph  string      // status glyph ("" = none)
	Tok    theme.Token // glyph colour
	Text   string      // label; sanitised by the caller
	Detail string      // dim text after the label; sanitised by the caller
	// Tight: a heading drawn without the blank line before it.
	Tight bool
	// Spacer: a row that is only one blank line (Key and Text unused).
	Spacer bool
	// Note: a row without a Key that is an entry under its heading and
	// cannot be chosen (Claude Code's /mcp rows of servers waiting for
	// approval): Text at the heading's place, Detail dim right after it.
	Note bool
	// Free: a row outside the label column (Claude Code's "All 12
	// built-in plugins →"): its text is neither counted in the column's
	// width nor cut to it.
	Free bool
}

// Doc is a Browser detail view: pre-styled Head lines, numbered Actions,
// then pre-styled Tail lines. The whole document scrolls when it does not
// fit.
type Doc struct {
	Title string
	// Subtitle is a dim line right under the title (Claude Code's pane
	// subtitle, e.g. "MCP server").
	Subtitle string
	// HideIndexes drops the "1. " numbers of the actions (Claude Code's
	// hideIndexes lists).
	HideIndexes bool
	// DetailColumn puts the actions' Detail in a column after the labels.
	DetailColumn bool
	Head         []string
	// NoGap puts the actions right under Head, without a blank line.
	NoGap   bool
	Actions []dialogs.Option
	Default int // action focused when the view opens
	// Top keeps a long document at its first line when it opens (text to
	// read before choosing); otherwise it opens at the actions.
	Top  bool
	Tail []string
}

// Problem is one entry of an extension list's `problems`.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// browserPage is how many rows select:pageUp and select:pageDown move.
const browserPage = 10

// Browser is a list-and-detail pane (Placement Pane): grouped rows with a
// cursor, and a detail view per row with actions. The extension views
// (/mcp, /hooks, /skills, /plugin) are built on it. Like every dialog it
// never calls the daemon: Choose returns intents.
type Browser struct {
	PaneID string
	// Tabs, when set, replaces the heading; ←/→ switch and reset the
	// cursor (Rows and Summary read Tabs.Index).
	Tabs    *dialogs.Tabs
	Heading func() string
	// Subtitle, when set, is a dim line under the heading (Claude Code's
	// pane subtitle, e.g. "3 servers").
	Subtitle func() string
	// Parent, when set, names the view Esc and Back return to from a
	// detail view ("" = the list): nested views (a server's tools).
	Parent func(key string) string
	// Summary returns pre-styled rows under the heading.
	Summary func(env dialogs.Env, w int) []string
	Rows    func(env dialogs.Env) []Row
	// Notes returns pre-styled rows under the list (why it is empty).
	Notes func(env dialogs.Env, w int) []string
	// Detail builds the view of a row key; ok false returns to the list.
	Detail func(env dialogs.Env, w int, key string) (doc Doc, ok bool)
	// Choose handles an action other than BackValue.
	Choose func(key string, o dialogs.Option) tea.Cmd
	// DocOnly panes have no list: leaving the detail closes the pane.
	DocOnly bool
	// Changed is called when the Ext value under Watch changes.
	Watch   string
	Changed func() tea.Cmd
	// Hint, when set and returning a non-empty string, replaces the key
	// hint line (detail is true in a detail view).
	Hint func(w int, detail bool) string
	// Search, when set, is the placeholder of a search box under the
	// heading (Claude Code's "⌕ Search installed items…"): typing filters
	// the rows by label (headings stay over the rows they keep),
	// Backspace deletes, Esc clears the query before it closes.
	Search string
	// GroupIndent, GroupGap and DetailGap lay the list out as Claude
	// Code's /hooks list: GroupIndent more columns before a group
	// heading, GroupGap spaces before its dim text (0 = 1) and DetailGap
	// spaces before a row's detail (0 = 2).
	GroupIndent, GroupGap, DetailGap int
	// FocusDetail draws the focused row's detail in the text colour,
	// not dim (Claude Code's /plugin Built-in tab).
	FocusDetail bool
	// Unaligned puts each row's detail right after its own label (gap
	// DetailGap) instead of in a column (Claude Code's /mcp list).
	Unaligned bool
	// GroupBold draws group headings bold in the text colour.
	GroupBold bool
	// MinText is the least width of the label column, the glyph and its
	// space included (0 = the widest label).
	MinText int
	// Viewport windows a list that does not fit as Claude Code's /plugin
	// tabs do (2.1.358, live): the blank lines stay, the list is a
	// window of lines, and the first and the last line of the window
	// turn into "↑ N more" and "↓ N more" (N counts rows, not lines).
	Viewport bool

	query       string
	cur, offset int
	open        string
	act, docOff int
	flash       string
	flashTok    theme.Token
	last        any
	// Layout of the last View (the detail scrolls against it).
	w, docN, docRoom int
	fresh            bool // the detail has not been laid out since Open
	actLines         []int
}

func (b *Browser) ID() string                   { return b.PaneID }
func (b *Browser) Placement() dialogs.Placement { return dialogs.Pane }
func (b *Browser) Modal() bool                  { return true }
func (b *Browser) Contexts() []keymap.Context {
	if b.Tabs != nil {
		return []keymap.Context{keymap.Tabs, keymap.Select}
	}
	return []keymap.Context{keymap.Select}
}

// Flash shows a one-line message above the hint until the next key (an
// action's progress or outcome).
func (b *Browser) Flash(text string, tok theme.Token) { b.flash, b.flashTok = text, tok }

// Open shows the detail view of key.
func (b *Browser) Open(key string) { b.open, b.act, b.docOff, b.fresh = key, -1, 0, true }

// Opened returns the key of the open detail view ("" in the list).
func (b *Browser) Opened() string { return b.open }

// Focus moves the list cursor to the row with key.
func (b *Browser) Focus(env dialogs.Env, key string) {
	for i, k := range b.keys(env) {
		if k == key {
			b.cur = i
		}
	}
}

// Current returns the key of the focused list row ("" when the list has
// no selectable row).
func (b *Browser) Current(env dialogs.Env) string {
	keys := b.keys(env)
	if b.cur < 0 || b.cur >= len(keys) {
		return ""
	}
	return keys[b.cur]
}

// Query returns the search text.
func (b *Browser) Query() string { return b.query }

// SetQuery replaces the search text.
func (b *Browser) SetQuery(q string) { b.query, b.cur, b.offset = q, 0, 0 }

// rows returns Rows filtered by the search text.
func (b *Browser) rows(env dialogs.Env) []Row {
	if b.Rows == nil {
		return nil
	}
	rows := b.Rows(env)
	q := strings.ToLower(strings.TrimSpace(b.query))
	if b.Search == "" || q == "" {
		return rows
	}
	var out []Row
	var head *Row
	for _, r := range rows {
		if r.Key == "" {
			r := r
			head = &r
			continue
		}
		if !strings.Contains(strings.ToLower(r.Text), q) {
			continue
		}
		if head != nil {
			out = append(out, *head)
			head = nil
		}
		out = append(out, r)
	}
	return out
}

func (b *Browser) keys(env dialogs.Env) []string {
	var out []string
	for _, r := range b.rows(env) {
		if r.Key != "" {
			out = append(out, r.Key)
		}
	}
	return out
}

func (b *Browser) doc(env dialogs.Env, w int) (Doc, bool) {
	if b.open == "" || b.Detail == nil {
		return Doc{}, false
	}
	d, ok := b.Detail(env, w, b.open)
	if !ok {
		b.open = ""
		return Doc{}, false
	}
	if b.act < 0 {
		b.act = d.Default
	}
	b.act = min(max(b.act, 0), max(len(d.Actions)-1, 0))
	return d, true
}

func (b *Browser) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	b.flash = ""
	if d, ok := b.doc(env, max(b.w, 20)); ok {
		return true, b.docAction(d, a, key)
	}
	if b.Tabs != nil && b.Tabs.Action(a) {
		b.cur, b.offset = 0, 0
		return true, nil
	}
	keys := b.keys(env)
	switch a {
	case keymap.SelectPrev:
		b.cur = max(b.cur-1, 0)
	case keymap.SelectNext:
		b.cur = min(b.cur+1, max(len(keys)-1, 0))
	case keymap.SelectFirst:
		b.cur = 0
	case keymap.SelectLast:
		b.cur = max(len(keys)-1, 0)
	case keymap.SelectPageUp:
		b.cur = max(b.cur-browserPage, 0)
	case keymap.SelectPageDown:
		b.cur = min(b.cur+browserPage, max(len(keys)-1, 0))
	case keymap.SelectAccept:
		if b.cur < len(keys) && b.Detail != nil {
			b.Open(keys[b.cur])
		}
	case keymap.SelectCancel, keymap.AppEscape:
		if b.query != "" {
			b.SetQuery("")
			return true, nil
		}
		return true, dialogs.Close(b.PaneID, "")
	}
	return true, nil
}

// docAction moves through the actions; past the first or last one (or
// while the focused action is off screen) it scrolls the document.
func (b *Browser) docAction(d Doc, a keymap.Action, key string) tea.Cmd {
	step := func(dir int) bool {
		for i := b.act + dir; i >= 0 && i < len(d.Actions); i += dir {
			if !d.Actions[i].Disabled {
				b.act = i
				return true
			}
		}
		return false
	}
	line := -1
	if b.act < len(b.actLines) {
		line = b.actLines[b.act]
	}
	scrolls := b.docRoom > 0 && b.docN > b.docRoom
	above := scrolls && line >= 0 && line < b.docOff
	below := scrolls && line >= b.docOff+b.docRoom
	choose := func() tea.Cmd {
		if above || below {
			b.reveal()
			return nil
		}
		if b.act >= len(d.Actions) || d.Actions[b.act].Disabled {
			return nil
		}
		o := d.Actions[b.act]
		if o.Value == BackValue {
			return b.leave()
		}
		if b.Choose == nil {
			return nil
		}
		return b.Choose(b.open, o)
	}
	switch a {
	case keymap.SelectPrev:
		if above || !step(-1) {
			b.docOff--
		} else {
			b.reveal()
		}
	case keymap.SelectNext:
		if below || !step(1) {
			b.docOff++
		} else {
			b.reveal()
		}
	case keymap.ScrollHalfPageUp, keymap.SelectPageUp:
		b.docOff -= max(b.docRoom/2, 1)
	case keymap.ScrollHalfPageDown, keymap.SelectPageDown:
		b.docOff += max(b.docRoom/2, 1)
	case keymap.SelectFirst:
		b.docOff = 0
	case keymap.SelectLast:
		b.docOff = 1 << 30
	case keymap.SelectAccept:
		return choose()
	case keymap.SelectChoose:
		var n int
		if _, err := fmt.Sscanf(key, "%d", &n); err != nil || n < 1 || n > len(d.Actions) || d.Actions[n-1].Disabled {
			return nil
		}
		b.act = n - 1
		if n-1 < len(b.actLines) {
			line = b.actLines[n-1]
			above = scrolls && line < b.docOff
			below = scrolls && line >= b.docOff+b.docRoom
		}
		return choose()
	case keymap.SelectCancel, keymap.AppEscape:
		return b.leave()
	}
	b.docOff = max(b.docOff, 0)
	return nil
}

// leave returns from the detail to the list (or closes a DocOnly pane).
func (b *Browser) leave() tea.Cmd {
	if b.DocOnly {
		return dialogs.Close(b.PaneID, "")
	}
	if b.Parent != nil {
		if p := b.Parent(b.open); p != "" {
			b.Open(p)
			return nil
		}
	}
	b.open = ""
	return nil
}

// reveal scrolls so that the focused action is on screen.
func (b *Browser) reveal() {
	if b.act >= len(b.actLines) || b.docRoom <= 0 {
		return
	}
	line := b.actLines[b.act]
	if line < b.docOff+1 {
		b.docOff = max(line-1, 0)
	}
	if line >= b.docOff+b.docRoom-1 {
		b.docOff = line - b.docRoom + 2
	}
}

func (b *Browser) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if b.Search == "" || b.open != "" {
		return true, nil
	}
	switch k := msg.String(); {
	case k == "backspace":
		if r := []rune(b.query); len(r) > 0 {
			b.SetQuery(string(r[:len(r)-1]))
		}
	case msg.Text == "/" && b.query == "":
		// "/" focuses the search (Claude Code's settings:search).
	case msg.Text != "" && k != "space" && !strings.HasPrefix(k, "ctrl+") && !strings.HasPrefix(k, "alt+"):
		b.SetQuery(b.query + msg.Text)
	}
	return true, nil
}

func (b *Browser) Sync(env dialogs.Env, ch state.Change) tea.Cmd {
	if b.Watch == "" || env.Session == nil || b.Changed == nil {
		return nil
	}
	if v := env.Session.Ext(b.Watch); v != b.last {
		b.last = v
		return b.Changed()
	}
	return nil
}

// Baseline records the current value under Watch (the app passes it when
// it opens the dialog), so only later changes ask for fresh data.
func (b *Browser) Baseline(v any) { b.last = v }

func (b *Browser) hint(w int, detail bool) string {
	if b.Hint != nil {
		if h := b.Hint(w, detail); h != "" {
			return h
		}
	}
	switch {
	case detail && b.DocOnly:
		return "↑/↓ to scroll · esc to close"
	case detail && w < 50:
		return "Enter select · Esc back"
	case detail:
		return "enter to select · esc to go back"
	case b.Tabs != nil && w < 50:
		return "←/→ tabs · Enter · Esc close"
	case b.Tabs != nil:
		return "←/→ to switch · Enter for details · esc to close"
	case w < 50:
		return "Enter details · Esc close"
	}
	return "Enter for details · esc to close"
}

func (b *Browser) flashLines(env dialogs.Env, w int) []string {
	if b.flash == "" {
		return nil
	}
	return []string{"  " + env.Theme.Render(b.flashTok, term.Truncate(Clean(b.flash), max(w-2, 4)))}
}

func (b *Browser) Height(env dialogs.Env, w int) int {
	return len(b.render(env, w, 1<<20, false))
}

func (b *Browser) View(env dialogs.Env, w, h int) []string {
	b.w = w
	return b.render(env, w, h, true)
}

func (b *Browser) render(env dialogs.Env, w, h int, layout bool) []string {
	if d, ok := b.doc(env, w); ok {
		return b.docView(env, d, w, h, layout)
	}
	return b.listView(env, w, h)
}

func (b *Browser) listView(env dialogs.Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	var head []string
	if b.Tabs != nil {
		head = append(head, b.Tabs.View(th, w))
	} else if b.Heading != nil {
		head = append(head, Title(env, term.Truncate(Clean(b.Heading()), max(w-2, 4))))
	}
	if b.Subtitle != nil {
		if st := b.Subtitle(); st != "" {
			head = append(head, "  "+Dim(env, term.Truncate(Clean(st), max(w-2, 4))))
		}
	}
	if b.Summary != nil {
		head = append(head, b.Summary(env, w)...)
	}
	if b.Search != "" {
		box := Dim(env, b.Search)
		if b.query != "" {
			box = Clean(b.query) + "▏"
		}
		if len(head) > 0 {
			head = append(head, "")
		}
		head = append(head, term.Truncate("  ⌕ "+box, w))
	}
	rows := b.rows(env)
	var notes []string
	if b.Notes != nil {
		notes = b.Notes(env, w)
	}
	flash := b.flashLines(env, w)
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: b.hint(w, false)}

	nKeys, groups, textW := 0, 0, 0
	for _, r := range rows {
		if r.Key == "" {
			if !r.Spacer && !r.Tight && !r.Note {
				groups++
			}
			continue
		}
		nKeys++
		if r.Free {
			continue
		}
		tw := term.Width(r.Text)
		if r.Glyph != "" {
			tw += term.Width(r.Glyph) + 1
		}
		textW = max(textW, tw)
	}
	b.cur = min(max(b.cur, 0), max(nKeys-1, 0))
	textW = min(max(textW, b.MinText), max(w/2, 10))

	// Natural layout: blank rows around the list and between groups; a
	// tight pane drops them, then windows the rows.
	fixed := f.Height(len(head) + len(notes) + len(flash))
	gaps := 0
	if len(head) > 0 && len(rows)+len(notes) > 0 {
		gaps++
	}
	if len(rows) > 0 && len(notes) > 0 {
		gaps++
	}
	spaced := max(groups-1, 0)
	tight := fixed+gaps+len(rows)+spaced > h
	// viewport: the list does not fit and is windowed by lines.
	viewport := tight && b.Viewport
	if viewport {
		tight = false
	}
	room := h - fixed
	if !tight {
		room -= gaps
	}

	render := func(i int, r Row, focused bool) string {
		if r.Note {
			return term.Truncate(strings.Repeat(" ", 2+b.GroupIndent)+r.Text+Dim(env, r.Detail), w)
		}
		if r.Key == "" {
			l := strings.Repeat(" ", 2+b.GroupIndent) + th.Render(theme.TextStrong, r.Text)
			if b.GroupBold {
				l = strings.Repeat(" ", 2+b.GroupIndent) + theme.Spec{Bold: true}.Render(r.Text)
			}
			if r.Detail != "" {
				l += strings.Repeat(" ", max(b.GroupGap, 1)) + Dim(env, r.Detail)
			}
			return term.Truncate(l, w)
		}
		marker := "  "
		// The glyph shares the label column, so rows with and without
		// one line up on the detail.
		tw := textW
		if r.Glyph != "" {
			tw -= term.Width(r.Glyph) + 1
		}
		tw = max(tw, 1)
		text := term.Truncate(r.Text, tw)
		if r.Free {
			text = term.Truncate(r.Text, max(w-4, 1))
		}
		if !b.Unaligned && !r.Free {
			text = term.PadRight(text, tw)
		}
		if focused {
			marker = th.Render(theme.Suggestion, g.Prompt) + " "
			text = th.Render(theme.Suggestion, text)
		}
		l := "  " + marker
		if r.Glyph != "" {
			l += th.Render(r.Tok, r.Glyph) + " "
		}
		l += text
		gap := 2
		if b.DetailGap > 0 {
			gap = b.DetailGap
		}
		used := 4 + textW
		if b.Unaligned {
			used = term.Width(l)
		}
		if avail := w - used - gap; r.Detail != "" && avail > 3 {
			if focused && b.FocusDetail {
				l += strings.Repeat(" ", gap) + term.Truncate(r.Detail, avail)
			} else {
				l += strings.Repeat(" ", gap) + Dim(env, term.Truncate(r.Detail, avail))
			}
		}
		return strings.TrimRight(l, " ")
	}

	// Flat index of the focused row and of its heading.
	curFlat, headFlat, k := 0, 0, 0
	for i, r := range rows {
		if r.Key == "" {
			if k <= b.cur {
				headFlat = i
			}
			continue
		}
		if k == b.cur {
			curFlat = i
		}
		k++
	}
	if headFlat > curFlat {
		headFlat = curFlat
	}

	var list []string
	start, end := 0, len(rows)
	more := false
	if len(rows) > room && !viewport {
		more = room >= 4
		win := max(room, 1)
		if more {
			win = room - 2
		}
		b.offset = Window(len(rows), headFlat, b.offset, win)
		b.offset = Window(len(rows), curFlat, b.offset, win)
		start, end = b.offset, min(b.offset+win, len(rows))
	}
	if more {
		if start > 0 {
			list = append(list, More(env, true, start, 4))
		} else {
			list = append(list, "")
		}
	}
	// item[i]: line i of the list is a row that can be chosen; curLine
	// is the focused one (the viewport counts and scrolls by them).
	item := map[int]bool{}
	curLine := 0
	k = 0
	for i, r := range rows {
		focused := r.Key != "" && k == b.cur
		if r.Key != "" {
			k++
		}
		if i < start || i >= end {
			continue
		}
		if r.Spacer {
			if !tight && len(list) > 0 {
				list = append(list, "")
			}
			continue
		}
		if r.Key == "" && !tight && !r.Tight && !r.Note && len(list) > 0 {
			list = append(list, "")
		}
		if r.Key == "" && r.Text == "" {
			continue // a gap without a heading
		}
		if r.Key != "" {
			item[len(list)] = true
			if focused {
				curLine = len(list)
			}
		}
		list = append(list, render(i, r, focused))
	}
	if more && end < len(rows) {
		list = append(list, More(env, false, len(rows)-end, 4))
	}
	if viewport {
		list = b.window(env, list, item, curLine, max(room, 3))
	}

	body := append([]string(nil), head...)
	if !tight && len(head) > 0 && len(rows)+len(notes) > 0 {
		body = append(body, "")
	}
	body = append(body, list...)
	if !tight && len(rows) > 0 && len(notes) > 0 {
		body = append(body, "")
	}
	body = append(body, notes...)
	body = append(body, flash...)
	return f.Render(env, body, w, h)
}

// window cuts list to room lines around line cur (Viewport): it scrolls
// no further than the focused row needs, and the first and the last
// line shown give way to the counts of the rows above and below.
func (b *Browser) window(env dialogs.Env, list []string, item map[int]bool, cur, room int) []string {
	n := len(list)
	if n <= room {
		b.offset = 0
		return list
	}
	off := min(max(b.offset, 0), n-room)
	// The focused row is not under a count line.
	for off > 0 && cur < off+1 {
		off--
	}
	for off+room < n && cur > off+room-2 {
		off++
	}
	b.offset = off
	out := append([]string(nil), list[off:off+room]...)
	count := func(from, to int) (c int) {
		for i := from; i < to; i++ {
			if item[i] {
				c++
			}
		}
		return c
	}
	if off > 0 {
		out[0] = More(env, true, count(0, off+1), 4)
	}
	if off+room < n {
		out[room-1] = More(env, false, count(off+room-1, n), 4)
	}
	return out
}

func (b *Browser) docView(env dialogs.Env, d Doc, w, h int, layout bool) []string {
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: b.hint(w, true)}
	flash := b.flashLines(env, w)
	title := []string{Title(env, term.Truncate(Clean(d.Title), max(w-2, 4)))}
	if d.Subtitle != "" {
		title = append(title, "  "+Dim(env, term.Truncate(Clean(d.Subtitle), max(w-2, 4))))
	}

	sel := dialogs.NewSelect(d.Actions)
	sel.Cursor = b.act
	sel.HideIndexes = d.HideIndexes
	sel.DetailColumn = d.DetailColumn
	lines := append([]string(nil), d.Head...)
	if len(lines) > 0 && len(d.Actions) > 0 && !d.NoGap {
		lines = append(lines, "")
	}
	actStart := len(lines)
	actLines := make([]int, len(d.Actions))
	for i := range d.Actions {
		pre := dialogs.NewSelect(d.Actions[:i])
		pre.HideIndexes = d.HideIndexes
		pre.DetailColumn = d.DetailColumn
		actLines[i] = actStart + len(pre.View(env.Theme, env.Glyphs, w-1))
	}
	for _, l := range sel.View(env.Theme, env.Glyphs, w-1) {
		lines = append(lines, " "+l)
	}
	actEnd := len(lines)
	if len(d.Tail) > 0 {
		lines = append(lines, "")
		lines = append(lines, d.Tail...)
	}

	fixed := f.Height(len(title) + len(flash))
	gap := 1
	if fixed+gap+len(lines) > h {
		gap = 0 // tight: no blank row under the title
	}
	room := max(h-fixed-gap, 1)
	off := b.docOff
	if layout {
		b.docN, b.docRoom, b.actLines = len(lines), room, actLines
		if b.fresh {
			b.fresh = false
			if !d.Top && len(lines) > room && len(actLines) > 0 {
				if actEnd > room-1 {
					b.docOff = actEnd - room + 1
				}
				b.reveal()
			}
		}
		off = b.docOff
	}
	off = min(max(off, 0), max(len(lines)-room, 0))
	if layout {
		b.docOff = off
	}
	body := title
	if gap == 1 {
		body = append(body, "")
	}
	if len(lines) > room {
		win := append([]string(nil), lines[off:off+room]...)
		if room >= 4 {
			if off > 0 {
				win[0] = More(env, true, off+1, 2)
			}
			if rest := len(lines) - off - room; rest > 0 {
				win[room-1] = More(env, false, rest+1, 2)
			}
		}
		body = append(body, win...)
	} else {
		body = append(body, lines...)
	}
	body = append(body, flash...)
	return f.Render(env, body, w, h)
}

// Section renders a bold section heading with a count ("Tools (2)").
func Section(env dialogs.Env, name string, n int) string {
	return "  " + env.Theme.Render(theme.TextStrong, fmt.Sprintf("%s (%d)", name, n))
}

// Item renders one entry of a section: `    <text>  <dim detail>`, cut to
// w. Both strings are sanitised.
func Item(env dialogs.Env, text, detail string, w int) string {
	text = term.Truncate(Clean(text), max(w-4, 4))
	l := "    " + text
	if avail := w - 4 - term.Width(text) - 2; detail != "" && avail > 5 {
		l += "  " + Dim(env, term.Truncate(FirstLine(detail), avail))
	}
	return l
}

// Plural formats a count with its noun ("1 tool", "2 tools").
func Plural(n int, noun string) string {
	if n == 1 {
		return fmt.Sprintf("1 %s", noun)
	}
	return fmt.Sprintf("%d %ss", n, noun)
}

// State is the session state every extension list embeds, so a client can
// explain an empty list.
type State struct {
	Workspace string `json:"workspace"`
	Trusted   bool   `json:"trusted"`
	Off       bool   `json:"off"`
}

// StateNotes explains what the session loads: nothing when extensions are
// off, user scope only in an untrusted workspace. empty is the sentence
// shown when the list is empty although everything is loaded ("" = the
// list has entries). project names what an untrusted workspace withholds.
func StateNotes(env dialogs.Env, w int, st State, project, empty string) []string {
	var out []string
	add := func(tok theme.Token, text string) {
		for _, l := range term.Wrap(text, max(w-4, 10)) {
			out = append(out, "  "+env.Theme.Render(tok, l))
		}
	}
	switch {
	case st.Off:
		add(theme.Warning, "Extensions are off for this session (--bare): nothing is loaded.")
	case !st.Trusted:
		add(theme.Warning, "This workspace is not trusted: "+project+" are not loaded.")
		if empty != "" {
			add(theme.Subtle, empty)
		}
	case empty != "":
		add(theme.Subtle, empty)
	}
	return out
}

// ProblemsKey is the row key of the problems entry.
const ProblemsKey = "\x00problems"

// ProblemsRow is the list row that opens the problems of a list.
func ProblemsRow(env dialogs.Env, p []Problem) []Row {
	if len(p) == 0 {
		return nil
	}
	return []Row{{Text: "Problems"}, {Key: ProblemsKey, Glyph: env.Glyphs.Warning, Tok: theme.Warning,
		Text: Plural(len(p), "problem"), Detail: "files sxh-daemon could not load"}}
}

// ProblemsDoc is the detail view of the problems entry.
func ProblemsDoc(env dialogs.Env, w int, p []Problem) Doc {
	var head []string
	for _, x := range p {
		head = append(head, "  "+term.Truncate(Clean(x.Path), max(w-2, 4)))
		head = append(head, Para(env, x.Message, w, 4, theme.Warning)...)
	}
	return Doc{Title: Plural(len(p), "problem"), Head: head, Actions: []dialogs.Option{Back("Back to the list")}}
}

// Join joins the non-empty parts with " · ".
func Join(parts ...string) string {
	var out []string
	for _, p := range parts {
		if p != "" {
			out = append(out, p)
		}
	}
	return strings.Join(out, " · ")
}
