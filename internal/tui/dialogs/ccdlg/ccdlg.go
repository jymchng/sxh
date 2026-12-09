// Package ccdlg holds two building blocks of Claude Code 2.1.337's
// settings dialogs that several sxh commands share: the dialog frame
// (a title, a dim subtitle, the body and the key hints) and the slider
// (pTn: a labelled row of stops moved with ←/→), used by /autocompact
// and /scroll-speed.
package ccdlg

import (
	"strings"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Margin is the body's left margin.
const Margin = 2

// Frame renders a Claude Code dialog: a rule, the title, the dim
// subtitle, the body (already indented), and the hint line.
func Frame(env dialogs.Env, title, subtitle string, body []string, hint string, w, h int) []string {
	out := []string{kit.Title(env, title)}
	if subtitle != "" {
		out = append(out, kit.Para(env, subtitle, w, Margin, theme.Subtle)...)
	}
	out = append(out, "")
	out = append(out, body...)
	f := dialogs.Frame{RuleTok: theme.Rule, Margin: Margin, Hint: hint}
	return f.Render(env, out, w, h)
}

// Height is the natural height of Frame.
func Height(env dialogs.Env, subtitle string, body []string, hint string, w int) int {
	n := 2 + len(body)
	if subtitle != "" {
		n += len(kit.Para(env, subtitle, w, Margin, theme.Subtle))
	}
	return dialogs.Frame{Hint: hint}.Height(n)
}

// Bold renders s bold in tok.
func Bold(th *theme.Theme, tok theme.Token, s string) string {
	sp := th.Spec(tok)
	sp.Bold = true
	return sp.Render(s)
}

// Warning is a warning row (Claude Code's status "warning" message:
// "⚠ text" in the warning colour), wrapped to w.
func Warning(env dialogs.Env, text string, w int) []string {
	var out []string
	for i, l := range term.Wrap(text, max(w-Margin-2, 8)) {
		lead := env.Glyphs.Warning + " "
		if i > 0 {
			lead = "  "
		}
		out = append(out, kit.Margin(Margin)+env.Theme.Render(theme.Warning, lead+l))
	}
	return out
}

// Para is a paragraph of the body.
func Para(env dialogs.Env, text string, w int) []string {
	return kit.Para(env, text, w, Margin, theme.Text)
}

// Stop is one stop of a slider.
type Stop struct {
	Value float64
	Label string
}

// Slider is Claude Code's pTn: "<Label>: <reading>" over a track of
// stops, the selected one marked ▲, the labels under it. On a narrow
// screen it folds to "<Label>: ‹ reading ›".
type Slider struct {
	Label   string
	Stops   []Stop
	Index   int
	Reading string // shown instead of the stop's label ("" = the label)
	Note    string // dim " (note)" after the reading
}

// Move moves the selection by d stops and reports whether it changed.
func (s *Slider) Move(d int) bool {
	n := min(max(s.Index+d, 0), len(s.Stops)-1)
	if n == s.Index {
		return false
	}
	s.Index = n
	return true
}

// Home and End jump to the first and last stop.
func (s *Slider) Home() bool { return s.Move(-len(s.Stops)) }
func (s *Slider) End() bool  { return s.Move(len(s.Stops)) }

// Value is the selected stop's value.
func (s *Slider) Value() float64 {
	if s.Index < 0 || s.Index >= len(s.Stops) {
		return 0
	}
	return s.Stops[s.Index].Value
}

func (s *Slider) reading() string {
	if s.Reading != "" {
		return s.Reading
	}
	if s.Index >= 0 && s.Index < len(s.Stops) {
		return s.Stops[s.Index].Label
	}
	return ""
}

// The layout constants of pTn.
const (
	sliderMaxGap  = 10 // be
	sliderMaxSpan = 64 // ge
	sliderMinRows = 22 // ke: fewer rows fold the track
)

// View renders the slider at width w (rows: the screen height, for the
// fold rule).
func (s *Slider) View(env dialogs.Env, w, rows int) []string {
	th := env.Theme
	w = max(w-Margin, 8)
	reading := Bold(th, theme.Suggestion, s.reading())
	note := ""
	if s.Note != "" {
		note = th.Render(theme.Subtle, " ("+s.Note+")")
	}
	n := len(s.Stops) - 1
	widths := make([]int, len(s.Stops))
	maxW := 0
	for i, st := range s.Stops {
		widths[i] = term.Width(st.Label)
		maxW = max(maxW, widths[i])
	}
	if n < 0 {
		return []string{kit.Margin(Margin) + s.Label + ": " + reading + note}
	}
	left := (widths[0] - 1) / 2
	right := (widths[n] + 1 - 1) / 2
	span := left + 1 + right
	gap := maxW + 1
	if span+(maxW+2)*n <= w {
		gap = maxW + 2
	}
	if n > 0 {
		gap = max(gap, min(sliderMaxGap, (min(w, sliderMaxSpan)-span)/max(1, n)))
	}
	full := span+gap*n <= w && rows >= sliderMinRows
	if !full {
		l, r := " ", " "
		if s.Index > 0 {
			l = "‹"
		}
		if s.Index < n {
			r = "›"
		}
		return []string{kit.Margin(Margin) + s.Label + ": " + th.Render(theme.Subtle, l) + " " + reading + " " + th.Render(theme.Subtle, r) + note}
	}
	head := kit.Margin(Margin) + s.Label + ": " + reading + note
	var track, labels strings.Builder
	col := 0 // the column the labels row has reached
	for i, st := range s.Stops {
		lw := (gap - 1) / 2
		if i == 0 {
			lw = left
		}
		rw := gap - 1 - (gap-1)/2
		if i == n {
			rw = right
		}
		sel := i == s.Index
		mark := env.Glyphs.Rule
		if sel {
			mark = "▲"
			if env.Glyphs.ASCII {
				mark = "^"
			}
		}
		track.WriteString(th.Render(theme.Subtle, strings.Repeat(env.Glyphs.Rule, lw)))
		if sel {
			track.WriteString(Bold(th, theme.Text, mark))
		} else {
			track.WriteString(th.Render(theme.Subtle, mark))
		}
		track.WriteString(th.Render(theme.Subtle, strings.Repeat(env.Glyphs.Rule, rw)))
		// The label is centred under its mark.
		start := col + lw - (widths[i]-1)/2
		col += lw + 1 + rw
		pad := start - term.Width(labels.String())
		if pad > 0 {
			labels.WriteString(strings.Repeat(" ", pad))
		}
		if sel {
			labels.WriteString(Bold(th, theme.Suggestion, st.Label))
		} else {
			labels.WriteString(th.Render(theme.Subtle, st.Label))
		}
	}
	return []string{head, kit.Margin(Margin) + track.String(), kit.Margin(Margin) + labels.String()}
}
