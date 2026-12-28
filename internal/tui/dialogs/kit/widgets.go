package kit

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// SearchBox is the rounded search field of pickers (`│ ⌕ Search… │`).
type SearchBox struct {
	Query       string
	Placeholder string // default "Search…"
}

// Type appends sanitised text.
func (b *SearchBox) Type(s string) { b.Query += term.Sanitize(s, term.Inline) }

// Backspace deletes the last rune; it reports whether anything changed.
func (b *SearchBox) Backspace() bool {
	r := []rune(b.Query)
	if len(r) == 0 {
		return false
	}
	b.Query = string(r[:len(r)-1])
	return true
}

// HandleKey applies text input and backspace; it reports whether the key
// was consumed.
func (b *SearchBox) HandleKey(msg tea.KeyPressMsg) bool {
	switch {
	case msg.Code == tea.KeyBackspace:
		b.Backspace()
		return true
	case msg.Text != "" && msg.Mod&(tea.ModCtrl|tea.ModAlt) == 0:
		b.Type(msg.Text)
		return true
	}
	return false
}

// View renders the three box rows with a 2-column margin.
func (b *SearchBox) View(env dialogs.Env, w int, focused bool) []string {
	ph := b.Placeholder
	if ph == "" {
		ph = "Search" + env.Glyphs.Ellipsis
	}
	text := env.Glyphs.Search + " "
	if b.Query == "" {
		text += Dim(env, ph)
	} else {
		text += b.Query
		if focused {
			text += "▏"
		}
	}
	box := Box(env, []string{text}, max(w-2, 6), false)
	for i := range box {
		box[i] = "  " + box[i]
	}
	return box
}

// ViewLine is Claude Code 2.1.341's one-row search field (the /resume
// and /permissions lists): "⌕ type to search" dim while empty; the glyph
// in the suggestion colour, the query and a reverse-video caret while it
// has the focus and a query; the query dim otherwise.
func (b *SearchBox) ViewLine(env dialogs.Env, w int, focused bool) string {
	g, th := env.Glyphs, env.Theme
	switch {
	case b.Query == "":
		return "  " + Dim(env, term.Truncate(g.Search+" type to search", max(w-2, 1)))
	case focused:
		return "  " + term.Truncate(th.Render(theme.Suggestion, g.Search)+" "+b.Query+theme.Spec{Reverse: true}.Render(" "), max(w-2, 1))
	}
	return "  " + Dim(env, term.Truncate(g.Search+" "+b.Query, max(w-2, 1)))
}

// Match reports whether every whitespace-separated word of q occurs in s
// (case-insensitive).
func Match(q, s string) bool {
	s = strings.ToLower(s)
	for _, w := range strings.Fields(strings.ToLower(q)) {
		if !strings.Contains(s, w) {
			return false
		}
	}
	return true
}

// TextPane is a read-only, scrollable pane (Placement Pane): a title,
// optional tabs, pre-styled lines and a hint. Esc (or Enter) closes it.
type TextPane struct {
	PaneID  string
	Heading string
	Tabs    *dialogs.Tabs // optional; OnTab switches content
	Lines   []string
	// Render, when set, rebuilds Lines for the pane width on every draw
	// (width-aware content: wrapped text, aligned columns).
	Render   func(env dialogs.Env, w int) []string
	Hint     string
	OnTab    func(i int) []string
	OnAction func(a keymap.Action, key string) (bool, tea.Cmd)
	OnKey    func(msg tea.KeyPressMsg) (bool, tea.Cmd)
	// Build, when set, renders Lines for the width and tab at draw time
	// (width-aware layouts such as the /context grid).
	Build    func(env dialogs.Env, w, tab int) []string
	offset   int
	lastRoom int
}

func (p *TextPane) build(env dialogs.Env, w int) {
	if p.Build == nil {
		if p.Render != nil {
			p.Lines = p.Render(env, w)
		}
		return
	}
	tab := 0
	if p.Tabs != nil {
		tab = p.Tabs.Index
	}
	p.Lines = p.Build(env, w, tab)
}

func (p *TextPane) ID() string                   { return p.PaneID }
func (p *TextPane) Placement() dialogs.Placement { return dialogs.Pane }
func (p *TextPane) Modal() bool                  { return true }
func (p *TextPane) Contexts() []keymap.Context {
	if p.Tabs != nil {
		return []keymap.Context{keymap.Tabs, keymap.Select}
	}
	return []keymap.Context{keymap.Select}
}

func (p *TextPane) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if p.OnAction != nil {
		if ok, cmd := p.OnAction(a, key); ok {
			return true, cmd
		}
	}
	if p.Tabs != nil && p.Tabs.Action(a) {
		p.offset = 0
		if p.OnTab != nil {
			p.Lines = p.OnTab(p.Tabs.Index)
		}
		return true, nil
	}
	switch a {
	case keymap.SelectCancel, keymap.AppEscape, keymap.SelectAccept:
		return true, dialogs.Close(p.PaneID, "")
	case keymap.SelectPrev, keymap.ScrollHalfPageUp, keymap.SelectPageUp:
		step := 1
		if a != keymap.SelectPrev {
			step = max(p.lastRoom/2, 1)
		}
		p.offset = max(p.offset-step, 0)
		return true, nil
	case keymap.SelectNext, keymap.ScrollHalfPageDown, keymap.SelectPageDown:
		step := 1
		if a != keymap.SelectNext {
			step = max(p.lastRoom/2, 1)
		}
		if p.offset+p.lastRoom < len(p.Lines) {
			p.offset = min(p.offset+step, max(len(p.Lines)-p.lastRoom, 0))
		}
		return true, nil
	}
	return true, nil
}

func (p *TextPane) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if p.OnKey != nil {
		return p.OnKey(msg)
	}
	return true, nil
}

func (p *TextPane) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

func (p *TextPane) head(env dialogs.Env, w int) []string {
	var out []string
	if p.Tabs != nil {
		out = append(out, p.Tabs.View(env.Theme, w), "")
	} else if p.Heading != "" {
		out = append(out, Title(env, p.Heading), "")
	}
	return out
}

func (p *TextPane) Height(env dialogs.Env, w int) int {
	p.build(env, w)
	f := dialogs.Frame{Hint: p.hint()}
	return f.Height(len(p.head(env, w)) + len(p.Lines))
}

func (p *TextPane) hint() string {
	if p.Hint != "" {
		return p.Hint
	}
	if p.Tabs != nil {
		return "←/→ to switch · esc to close"
	}
	return "esc to close"
}

func (p *TextPane) View(env dialogs.Env, w, h int) []string {
	p.build(env, w)
	head := p.head(env, w)
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: 2, Hint: p.hint()}
	room := h - f.Height(len(head))
	body := append([]string(nil), head...)
	lines := p.Lines
	if room < len(lines) && room > 2 {
		// The head's trailing blank row holds the "↑ N more" indicator.
		reuse := len(body) > 0 && body[len(body)-1] == ""
		p.lastRoom = room - 2
		if reuse {
			p.lastRoom = room - 1
		}
		p.offset = min(p.offset, max(len(lines)-p.lastRoom, 0))
		switch {
		case p.offset > 0 && reuse:
			body[len(body)-1] = More(env, true, p.offset, 2)
		case p.offset > 0:
			body = append(body, More(env, true, p.offset, 2))
		case !reuse:
			body = append(body, "")
		}
		end := min(p.offset+p.lastRoom, len(lines))
		body = append(body, lines[p.offset:end]...)
		if rest := len(lines) - end; rest > 0 {
			body = append(body, More(env, false, rest, 2))
		}
	} else {
		p.lastRoom = max(room, len(lines))
		body = append(body, lines...)
	}
	return f.Render(env, body, w, h)
}

// Menu is a numbered choice pane: a title, an optional subtitle, options
// and a hint. Enter or a digit calls Choose; Esc calls Cancel.
type Menu struct {
	PaneID   string
	Heading  string
	Subtitle []string // pre-styled rows under the title
	// Wrapped, when set, adds rows under Subtitle laid out for the
	// pane's width (text that wraps).
	Wrapped func(env dialogs.Env, w int) []string
	Footer  []string // pre-styled rows under the options
	Sel     *dialogs.Select
	Hint    string
	// HeadingTok and RuleTok colour the title and the top rule (zero:
	// Accent and Rule); Claude Code's warning dialogs use Warning.
	HeadingTok, RuleTok theme.Token
	// UpperRule draws a coloured top rule as `▔` (dialogs.Frame.Upper).
	UpperRule bool
	// Indent shifts the whole pane right by that many columns (Claude
	// Code's trust prompts sit three columns in, one more than other
	// dialogs).
	Indent int
	Choose func(o dialogs.Option) tea.Cmd
	Cancel func() tea.Cmd
	Keys   func(msg tea.KeyPressMsg) (bool, tea.Cmd)
	// Scroll windows the options to the pane's height, with "↑ N more" /
	// "↓ N more" rows (Claude Code's long pickers, /release-notes).
	Scroll bool
	// BoundKeys, when set, sees the keys the keymap binds (up, down, …)
	// before the options do; it returns true when it took the key.
	BoundKeys func(key string) (bool, tea.Cmd)
}

func (d *Menu) ID() string                   { return d.PaneID }
func (d *Menu) Placement() dialogs.Placement { return dialogs.Pane }
func (d *Menu) Modal() bool                  { return true }
func (d *Menu) Contexts() []keymap.Context   { return []keymap.Context{keymap.Select} }

func (d *Menu) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if d.BoundKeys != nil {
		if ok, cmd := d.BoundKeys(key); ok {
			return true, cmd
		}
	}
	switch d.Sel.Action(a, key) {
	case dialogs.SelectChosen:
		o, _ := d.Sel.Current()
		if d.Choose == nil {
			return true, dialogs.Close(d.PaneID, "")
		}
		return true, d.Choose(o)
	case dialogs.SelectCancel:
		if d.Cancel != nil {
			return true, d.Cancel()
		}
		return true, dialogs.Close(d.PaneID, "")
	}
	if a == keymap.AppEscape {
		return true, dialogs.Close(d.PaneID, "")
	}
	return true, nil
}

func (d *Menu) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) {
	if d.Keys != nil {
		return d.Keys(msg)
	}
	return true, nil
}

func (d *Menu) Sync(env dialogs.Env, ch state.Change) tea.Cmd { return nil }

func (d *Menu) body(env dialogs.Env, w int) []string {
	out := []string{Title(env, d.Heading)}
	if d.HeadingTok != 0 {
		out[0] = "  " + dialogs.RenderTitle(env.Theme, d.HeadingTok, d.Heading)
	}
	out = append(out, d.Subtitle...)
	if d.Wrapped != nil {
		out = append(out, d.Wrapped(env, w)...)
	}
	out = append(out, "")
	for _, l := range d.Sel.View(env.Theme, env.Glyphs, w-1) {
		out = append(out, " "+l)
	}
	if len(d.Footer) > 0 {
		out = append(out, "")
		out = append(out, d.Footer...)
	}
	return out
}

func (d *Menu) hint() string {
	if d.Hint != "" {
		return d.Hint
	}
	return "enter to select · esc to cancel"
}

func (d *Menu) Height(env dialogs.Env, w int) int {
	if d.Sel != nil && !d.Scroll && d.Sel.ArrowMarks {
		// The natural height: every option (View shrinks them again).
		room := d.Sel.Room
		d.Sel.Room = 0
		defer func() { d.Sel.Room = room }()
	}
	return dialogs.Frame{Hint: d.hint()}.Height(len(d.indented(env, w)))
}

// indented is the body shifted right by Indent columns.
func (d *Menu) indented(env dialogs.Env, w int) []string {
	if d.Indent <= 0 {
		return d.body(env, w)
	}
	pad := Margin(d.Indent)
	out := d.body(env, max(w-d.Indent, 10))
	for i, l := range out {
		if l != "" {
			out[i] = pad + l
		}
	}
	return out
}

func (d *Menu) View(env dialogs.Env, w, h int) []string {
	rule := theme.Rule
	if d.RuleTok != 0 {
		rule = d.RuleTok
	}
	if d.Scroll && d.Sel != nil {
		// Room: the pane's height less every row but the options, and
		// one row for each "more" line.
		d.Sel.Room = 0
		all := len(d.indented(env, w))
		fixed := dialogs.Frame{Hint: d.hint()}.Height(all) - len(d.Sel.Options)
		if room := h - fixed - 2; room > 0 && len(d.Sel.Options) > h-fixed {
			d.Sel.Room = room
		}
	} else if d.Sel != nil && h > 0 {
		// Claude Code 2.1.341 (live, /export at 8 rows; captures
		// cc-2.1.341/small): on a short screen the options shrink to
		// the rows left, one at least, "↑"/"↓" marking options beyond
		// them; what still does not fit is cut at the bottom.
		d.Sel.Room, d.Sel.ArrowMarks = 0, false
		f := dialogs.Frame{Hint: d.hint()}
		if over := f.Height(len(d.indented(env, w))) - h; over > 0 {
			d.Sel.Room, d.Sel.ArrowMarks = max(len(d.Sel.Options)-over, 1), true
		}
	}
	return dialogs.Frame{RuleTok: rule, Upper: d.UpperRule, Margin: 2 + max(d.Indent, 0), Hint: d.hint()}.Render(env, d.indented(env, w), w, h)
}

// Notice is a non-modal result panel above the composer: `  ⎿  <text>`
// lines (a command's outcome, e.g. "Branched session …"). It leaves no
// transcript entry (plan D17); it closes on Esc or when the conversation
// moves on.
type Notice struct {
	NoticeID string
	Text     []string // plain lines, sanitised on render
	Tok      theme.Token
}

// NewNotice builds a notice; tok colours the text (theme.Text = plain).
func NewNotice(id string, tok theme.Token, lines ...string) *Notice {
	return &Notice{NoticeID: id, Text: lines, Tok: tok}
}

func (n *Notice) ID() string                   { return n.NoticeID }
func (n *Notice) Placement() dialogs.Placement { return dialogs.Panel }
func (n *Notice) Modal() bool                  { return false }
func (n *Notice) Contexts() []keymap.Context   { return nil }
func (n *Notice) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	return false, nil
}
func (n *Notice) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) { return false, nil }
func (n *Notice) Sync(env dialogs.Env, ch state.Change) tea.Cmd {
	if ch.NewItems > 0 {
		return dialogs.Close(n.NoticeID, "")
	}
	return nil
}
func (n *Notice) Height(env dialogs.Env, w int) int { return len(n.View(env, w, 1<<20)) }
func (n *Notice) View(env dialogs.Env, w, h int) []string {
	var out []string
	for i, t := range n.Text {
		// "  ⎿ " and a no-break space, as Claude Code 2.1.351's result
		// rows ("⎿ \u00a0Session renamed to: …", cc-2.1.341/slash-mz).
		gap := "\u00a0"
		if env.Glyphs.ASCII {
			gap = " "
		}
		first := "  " + env.Glyphs.Gutter + " " + gap
		if i > 0 {
			first = "     "
		}
		for j, l := range term.WrapIndent(term.Sanitize(t, term.Prose), w, first, "     ") {
			if n.Tok != theme.Text {
				prefix := "     "
				if j == 0 {
					prefix = first
				}
				l = prefix + env.Theme.Render(n.Tok, strings.TrimPrefix(l, prefix))
			}
			out = append(out, l)
		}
	}
	if len(out) > h {
		out = out[len(out)-h:]
	}
	return out
}
