package dialogs

import (
	"strings"

	"github.com/charmbracelet/x/ansi"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Frame is the common pane chrome (design §2.4): a full-width top rule,
// then Body, then a blank row and the key hint line. Margin is the left
// margin of the hint and of rows the dialog builds with Indent.
type Frame struct {
	// RuleTok colours the top rule (permission panes use Suggestion).
	RuleTok theme.Token
	Margin  int
	Hint    string
	// Prompt marks a pane the model's tool opened (AskUserQuestion): it
	// keeps the `─` rule. Other panes with the Rule or RuleDashed colour
	// are slash-command dialogs, which Claude Code 2.1.339 tops with a
	// full-width `▔` row in the default text colour (/tasks,
	// /permissions, /theme, /hooks, the rewind list).
	Prompt bool
	// Upper draws the `▔` row in the RuleTok colour: the trust question
	// of /cd and /add-dir (Claude Code 2.1.358, live: `▔` in the warning
	// colour; the start-up trust question keeps `─`).
	Upper bool
}

// rule is the frame's top row.
func (f Frame) rule(env Env, w int) string {
	if !f.Prompt && (f.RuleTok == theme.Rule || f.RuleTok == theme.RuleDashed) {
		return layout.Rule(w, env.Glyphs.UpperRule)
	}
	if f.Upper {
		return env.Theme.Render(f.RuleTok, layout.Rule(w, env.Glyphs.UpperRule))
	}
	if f.Prompt && f.RuleTok == theme.Rule {
		// Claude Code 2.1.358 (captures cc-2.1.358/colours, `ask` in
		// every theme and depth): the rule over AskUserQuestion has no
		// colour of its own.
		return layout.Rule(w, env.Glyphs.Rule)
	}
	return env.Theme.Render(f.RuleTok, layout.Rule(w, env.Glyphs.Rule))
}

// Render draws the frame around body, cutting body (never the rule or the
// hint) to fit h rows.
func (f Frame) Render(env Env, body []string, w, h int) []string {
	out := []string{f.rule(env, w)}
	var tail []string
	if f.Hint != "" {
		tail = append([]string{""}, f.hintRows(env, w)...)
	}
	out = append(out, body...)
	out = append(out, tail...)
	// Claude Code 2.1.341 (live, captures cc-2.1.341/small): a dialog
	// taller than its rows is cut at the bottom, the key row first.
	if h >= 0 && len(out) > h {
		out = out[:h]
	}
	return layout.Fit(out, w, -1)
}

// hintRows is the key row as Claude Code 2.1.341 draws it on a narrow
// screen (live, captures cc-2.1.341/small): when it does not fit within
// the margins on both sides, "↑/↓ to navigate · " goes first (/export:
// kept at 53 columns, gone at 52), and what is left wraps at words
// within those margins ("s to use this session only · enter to save ·
// esc to" / "cancel" at 60).
func (f Frame) hintRows(env Env, w int) []string {
	pad := strings.Repeat(" ", f.Margin)
	room := max(w-2*f.Margin, 1)
	hint := f.Hint
	if term.Width(hint) > room {
		for _, nav := range []string{"↑/↓ to navigate · ", "↓ to navigate · ", "↑ to navigate · "} {
			if strings.HasPrefix(hint, nav) {
				hint = strings.TrimPrefix(hint, nav)
				break
			}
		}
	}
	var out []string
	for _, l := range term.WrapWords(hint, room) {
		out = append(out, pad+env.Theme.Render(theme.Subtle, l))
	}
	return out
}

// Height is the frame's natural height for a body of n rows.
func (f Frame) Height(n int) int {
	h := 1 + n
	if f.Hint != "" {
		h += 2
	}
	return h
}

// Dashed returns a full-width dashed rule (`╌`) in the RuleDashed colour.
func Dashed(env Env, w int) string {
	return env.Theme.Render(theme.RuleDashed, layout.Rule(w, env.Glyphs.Dashed))
}

// Indent wraps text to w with a margin-column indent on every line.
func Indent(text string, w, margin int) []string {
	pad := strings.Repeat(" ", margin)
	return term.WrapIndent(text, w, pad, pad)
}

// Tabs is a tab header (`  Help  General   Commands`): the first label is
// the dialog title (bold), the selected tab is reverse video. As in Claude
// Code 2.1.337 every tab is ` label `, one cell follows the title and one
// cell separates two tabs (`  Permissions  Recently blocked   Allow`).
type Tabs struct {
	Title  string
	Labels []string
	Index  int
	// Blurred: the focus is in the tab's content (a search field or
	// a list), not on the header; Claude Code then draws the selected
	// tab in bold reverse video.
	Blurred bool
}

// TitleSpec is a dialog title's style: bold, in the terminal's own
// colour (Claude Code 2.1.341's Dialog title; live 2026-12-11).
var TitleSpec = theme.Spec{Bold: true}

// RenderTitle renders a dialog title, bold, in tok's colour when tok is
// not the zero token (Accent).
func RenderTitle(th *theme.Theme, tok theme.Token, text string) string {
	if tok == 0 {
		return TitleSpec.Render(text)
	}
	sp := th.Spec(tok)
	sp.Bold = true
	return sp.Render(text)
}

// selectedTab is Claude Code's selected tab: bold, the inverse text
// colour on the suggestion colour while the header has the focus; bold
// reverse video while the content has it.
func (t *Tabs) selectedTab(th *theme.Theme, label string) string {
	sp := theme.Spec{Bold: true, Reverse: true}
	if !t.Blurred && !th.NoColor {
		sp = theme.Spec{Bold: true, FG: InverseText(th), BG: th.Spec(theme.Suggestion).FG}
	}
	return sp.Render(label)
}

// InverseText is Claude Code's inverseText, the text drawn on a band of
// a theme colour: black on the dark themes, white on the light ones.
// Claude Code 2.1.358 (live, captures cc-2.1.358/colours, the selected
// tab of /status): 38;5;16 and 38;5;231 at 256 colours, 38;2;0;0;0 and
// 38;2;255;255;255 at 24 bits, and the palette's own black (30) and
// white (37) in the ANSI themes.
func InverseText(th *theme.Theme) ansi.Color {
	switch {
	case th.ANSI16 && th.Dark:
		return ansi.Black
	case th.ANSI16:
		return ansi.White
	case th.TrueColor && th.Dark:
		return ansi.TrueColor(0x000000)
	case th.TrueColor:
		return ansi.TrueColor(0xffffff)
	case th.Dark:
		return ansi.IndexedColor(16)
	}
	return ansi.IndexedColor(231)
}

// Action applies tabs:prev/next; it reports whether the tab changed.
func (t *Tabs) Action(a keymap.Action) bool {
	if len(t.Labels) < 2 {
		return false
	}
	switch a {
	case keymap.TabsPrev:
		t.Index = (t.Index - 1 + len(t.Labels)) % len(t.Labels)
		return true
	case keymap.TabsNext:
		t.Index = (t.Index + 1) % len(t.Labels)
		return true
	}
	return false
}

// View renders the header row with a 2-column margin.
func (t *Tabs) View(th *theme.Theme, w int) string {
	var b strings.Builder
	b.WriteString("  ")
	if t.Title != "" {
		b.WriteString(TitleSpec.Render(t.Title))
		b.WriteString(" ")
	}
	for i, l := range t.Labels {
		if i == t.Index {
			b.WriteString(t.selectedTab(th, " "+l+" "))
		} else {
			b.WriteString(" " + l + " ")
		}
		b.WriteString(" ")
	}
	return term.Truncate(b.String(), w)
}

// Columns lays entries out column-first in n columns of equal width
// (the ? panel and /help shortcuts: never wraps an entry; entries wider
// than a column are truncated).
func Columns(entries []string, w, margin int) []string {
	if len(entries) == 0 {
		return nil
	}
	maxW := 0
	for _, e := range entries {
		maxW = max(maxW, term.Width(e))
	}
	colW := maxW + 2
	n := (w - margin) / max(colW, 26)
	n = min(max(n, 1), 3)
	rows := (len(entries) + n - 1) / n
	cw := (w - margin) / n
	out := make([]string, rows)
	for r := 0; r < rows; r++ {
		var b strings.Builder
		b.WriteString(strings.Repeat(" ", margin))
		for c := 0; c < n; c++ {
			i := c*rows + r
			if i >= len(entries) {
				break
			}
			cell := entries[i]
			if c < n-1 {
				cell = term.PadRight(cell, cw)
			} else {
				cell = term.Truncate(cell, cw)
			}
			b.WriteString(cell)
		}
		out[r] = strings.TrimRight(b.String(), " ")
	}
	return out
}
