package ccdlg

import (
	"math"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Item is one row of Claude Code's labelled list (2.1.337 `nr`, It/hn:
// /memory's files, /skills): a label, dim facts joined with " · " in a
// column after it, and an optional dim description under it.
type Item struct {
	Label       string
	Meta        []string
	Description string
}

// ListCursor says how the selected row is marked: Focused draws the
// pointer and the label in the suggestion colour; a list that is not
// focused keeps a dim pointer on its selected row (Claude Code's two
// lists of /memory).
type ListCursor struct {
	Index   int
	Focused bool
}

// The layout constants of It: the pointer column (yt), the gap after
// the name column (yo), the widest name column (Rt) and the narrowest
// facts column (xt).
const (
	listPointerW = 2
	listGap      = 3
	listMaxName  = 50
	listMinFacts = 6
)

// List renders items at width w with Claude Code's column rule: the
// name column is as wide as the widest label of a row with facts
// (at most 50), the facts take what is left after a 3-cell gap, and
// both give way on a narrow screen. Rows are indented by margin, and
// the same margin is kept on the right.
//
// Claude Code 2.1.347 (D347-42; live 2.1.351 at 41-70 columns): a row
// whose label is wider than the name column keeps its whole label and
// puts its facts on the next line, under the label, instead of cutting
// the label; the name column then shrinks to the widest label that
// still fits, and the facts beside it take the room this frees.
func List(env dialogs.Env, items []Item, cur ListCursor, w, margin int) []string {
	th, g := env.Theme, env.Glyphs
	avail := w - 2*margin - listPointerW
	l := avail - listGap
	nameMax, factsMax := 0, 0
	for _, it := range items {
		if f := metaText(it.Meta); f != "" {
			nameMax = max(nameMax, term.Width(kit.Clean(it.Label)))
			factsMax = max(factsMax, term.Width(f))
		}
	}
	nameMax = min(nameMax, listMaxName)
	h := l - min(nameMax, max(int(math.Ceil(float64(l)/2)), l-factsMax))
	factsW := 0
	switch {
	case nameMax+factsMax > l && l < 2*listMinFacts:
	case factsMax <= h:
		factsW = factsMax
	default:
		for _, it := range items {
			if len(it.Meta) > 0 {
				factsW = max(factsW, term.Width(fitFacts(it.Meta, h)))
			}
		}
		factsW = min(h, factsW)
	}
	nameW := max(min(nameMax, l-factsW), 0)
	if factsW > 0 {
		fit := 0
		for _, it := range items {
			if lw := term.Width(kit.Clean(it.Label)); metaText(it.Meta) != "" && lw <= nameW {
				fit = max(fit, lw)
			}
		}
		if fit < nameW {
			nameW = fit
			factsW = l - nameW
		}
	}
	pad := kit.Margin(margin)
	var out []string
	for i, it := range items {
		sel := i == cur.Index
		ptr := "  "
		if sel {
			tok := theme.Subtle
			if cur.Focused {
				tok = theme.Suggestion
			}
			ptr = th.Render(tok, g.Prompt) + " "
		}
		label := kit.Clean(it.Label)
		facts, below := "", ""
		if len(it.Meta) > 0 && factsW > 0 {
			if term.Width(label) <= nameW {
				facts = fitFacts(it.Meta, factsW)
			} else {
				below = metaText(it.Meta)
			}
		}
		var line string
		if facts != "" {
			cell := term.PadRight(label, nameW)
			if sel && cur.Focused {
				cell = th.Render(theme.Suggestion, label) + strings.Repeat(" ", max(nameW-term.Width(label), 0))
			}
			line = cell + strings.Repeat(" ", listGap) + th.Render(theme.Subtle, term.Truncate(facts, factsW))
		} else {
			cell := term.Truncate(label, max(avail, 1))
			if sel && cur.Focused {
				cell = th.Render(theme.Suggestion, cell)
			}
			line = cell
		}
		out = append(out, pad+ptr+line)
		if below != "" {
			out = append(out, pad+"  "+th.Render(theme.Subtle, term.Truncate(below, max(avail, 1))))
		}
		if d := kit.FirstLine(it.Description); d != "" {
			out = append(out, pad+"  "+th.Render(theme.Subtle, term.Truncate(d, max(avail, 1))))
		}
	}
	return out
}

func metaText(meta []string) string {
	var parts []string
	for _, m := range meta {
		if m = kit.Clean(m); m != "" {
			parts = append(parts, m)
		}
	}
	return strings.Join(parts, " · ")
}

// fitFacts is Claude Code's xo: the most leading facts that fit in w,
// else the first one.
func fitFacts(meta []string, w int) string {
	var parts []string
	for _, m := range meta {
		if m = kit.Clean(m); m != "" {
			parts = append(parts, m)
		}
	}
	for i := len(parts); i > 1; i-- {
		if s := strings.Join(parts[:i], " · "); term.Width(s) <= w {
			return s
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return parts[0]
}
