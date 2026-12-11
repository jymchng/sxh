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
}

// rule is the frame's top row.
func (f Frame) rule(env Env, w int) string {
	if !f.Prompt && (f.RuleTok == theme.Rule || f.RuleTok == theme.RuleDashed) {
		return layout.Rule(w, env.Glyphs.UpperRule)
	}
	return env.Theme.Render(f.RuleTok, layout.Rule(w, env.Glyphs.Rule))
}

// Render draws the frame around body, cutting body (never the rule or the
// hint) to fit h rows.
func (f Frame) Render(env Env, body []string, w, h int) []string {
	out := []string{f.rule(env, w)}
	var tail []string
	if f.Hint != "" {
		tail = []string{"", strings.Repeat(" ", f.Margin) + env.Theme.Render(theme.Subtle, f.Hint)}
	}
	room := h - len(out) - len(tail)
	if room < 0 {
		room = 0
	}
	if len(body) > room {
		body = body[:room]
	}
	out = append(out, body...)
	out = append(out, tail...)
	return layout.Fit(out, w, -1)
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
	// Blurred: the focus is below the header (a list row, a search
	// field). Claude Code 2.1.341 (live) draws the selected tab bold
	// black on the suggestion colour while the header has the focus,
	// and bold reverse video once the focus moves down.
	Blurred bool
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
		b.WriteString(theme.Spec{Bold: true}.Render(t.Title))
		b.WriteString(" ")
	}
	for i, l := range t.Labels {
		if i == t.Index {
			sel := theme.Spec{Bold: true, Reverse: true}
			if !t.Blurred && th.Colorful() {
				sel = theme.Spec{Bold: true, FG: ansi.IndexedColor(16), BG: th.Spec(theme.Suggestion).FG}
			}
			b.WriteString(sel.Render(" " + l + " "))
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
