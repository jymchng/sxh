// Package kit holds the building blocks shared by the TUI-4 dialogs
// (resume, model, context, usage, settings, diff, rewind, memory,
// extensions, side question): a search box, list windows with "↑ N more"
// rows, bordered panels, read-only text panes, numbered menus, result
// notices and the formatting of ages, sizes and token counts.
//
// Like every dialog, these never call the daemon: they return tea.Msg
// intents that the app turns into RPCs.
package kit

import (
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Age formats how long ago t was, the way Claude Code's pickers do:
// "15 seconds ago", "3 minutes ago", "2 hours ago", "yesterday",
// "4 days ago", then the date.
func Age(now, t time.Time) string {
	if t.IsZero() {
		return ""
	}
	d := now.Sub(t)
	if d < 0 {
		d = 0
	}
	unit := func(n int64, word string) string {
		if n == 1 {
			return fmt.Sprintf("1 %s ago", word)
		}
		return fmt.Sprintf("%d %ss ago", n, word)
	}
	switch {
	case d < time.Minute:
		return unit(int64(d/time.Second), "second")
	case d < time.Hour:
		return unit(int64(d/time.Minute), "minute")
	case d < 24*time.Hour:
		return unit(int64(d/time.Hour), "hour")
	case d < 48*time.Hour:
		return "yesterday"
	case d < 14*24*time.Hour:
		return unit(int64(d/(24*time.Hour)), "day")
	}
	if t.Year() == now.Year() {
		return t.Format("Jan 2")
	}
	return t.Format("Jan 2, 2006")
}

// Bytes formats a size: 512B, 23.1KB, 1.2MB, 3.4GB.
func Bytes(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%dB", n)
	case n < 1024*1024:
		return trim1(float64(n)/1024) + "KB"
	case n < 1024*1024*1024:
		return trim1(float64(n)/(1024*1024)) + "MB"
	}
	return trim1(float64(n)/(1024*1024*1024)) + "GB"
}

func trim1(f float64) string {
	s := fmt.Sprintf("%.1f", f)
	return strings.TrimSuffix(s, ".0")
}

// Tokens formats a token count (1.2k, 22.2k, 1m).
func Tokens(n int64) string {
	if n >= 1_000_000 {
		return trim1(float64(n)/1_000_000) + "m"
	}
	return anim.FormatTokens(n)
}

// Percent formats part/whole as "2%", "0.2%" or "<0.1%".
func Percent(part, whole int64) string {
	if whole <= 0 {
		return ""
	}
	p := float64(part) * 100 / float64(whole)
	switch {
	case part <= 0:
		return "0%"
	case p < 0.1:
		return "<0.1%"
	case p < 1:
		return fmt.Sprintf("%.1f%%", p)
	}
	return fmt.Sprintf("%.0f%%", p)
}

// USD formats micro-dollars as $0.0123 / $1.23.
func USD(micro int64) string {
	d := float64(micro) / 1e6
	if d < 1 {
		return fmt.Sprintf("$%.4f", d)
	}
	return fmt.Sprintf("$%.2f", d)
}

// Duration formats a duration in milliseconds: 41s, 2m 16s, 1h 3m.
func Duration(ms int64) string {
	return anim.FormatElapsed(time.Duration(ms) * time.Millisecond)
}

// Clean sanitises untrusted single-line text.
func Clean(s string) string { return term.Sanitize(s, term.Inline) }

// FirstLine returns the first non-empty line of s, sanitised.
func FirstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return Clean(l)
		}
	}
	return ""
}

// Margin returns n spaces.
func Margin(n int) string { return strings.Repeat(" ", max(n, 0)) }

// Title renders a pane title row ("  Select model"): bold, as Claude
// Code's dialog titles.
func Title(env dialogs.Env, text string) string {
	return "  " + dialogs.RenderTitle(env.Theme, 0, text)
}

// Dim renders text in the Subtle token.
func Dim(env dialogs.Env, text string) string { return env.Theme.Render(theme.Subtle, text) }

// Para wraps a paragraph with a margin.
func Para(env dialogs.Env, text string, w, margin int, tok theme.Token) []string {
	var out []string
	// Claude Code 2.1.341 (live, /model at 40 columns): a dialog's text
	// wraps at spaces within the margins on both sides ("…, use" /
	// "--model.").
	var lines []string
	for _, l := range term.WrapWords(term.Sanitize(text, term.Prose), max(w-2*margin, 1)) {
		if l != "" {
			l = Margin(margin) + l
		}
		lines = append(lines, l)
	}
	for _, l := range lines {
		if tok != theme.Text {
			l = Margin(margin) + env.Theme.Render(tok, strings.TrimPrefix(l, Margin(margin)))
		}
		out = append(out, l)
	}
	return out
}

// Columns renders label/value rows with the labels padded to a common
// width ("  Version:       0.1.0"). An empty pair is a blank row.
func Columns(env dialogs.Env, rows [][2]string, w, margin int) []string {
	return columns(env, rows, w, margin, 2, false)
}

// BoldColumns is Columns as Claude Code 2.1.341 draws its /mcp details:
// bold "Label:" and the values two cells after the longest one.
func BoldColumns(env dialogs.Env, rows [][2]string, w, margin int) []string {
	return columns(env, rows, w, margin, 3, true)
}

func columns(env dialogs.Env, rows [][2]string, w, margin, gap int, bold bool) []string {
	labelW := 0
	for _, r := range rows {
		if r[0] != "" {
			labelW = max(labelW, term.Width(r[0])+gap)
		}
	}
	labelW = min(labelW, max(w/2, 12))
	pad := Margin(margin + labelW)
	var out []string
	for _, r := range rows {
		if r[0] == "" && r[1] == "" {
			out = append(out, "")
			continue
		}
		label := term.PadRight(r[0]+":", labelW)
		if bold {
			label = theme.Spec{Bold: true}.Render(r[0]+":") + strings.Repeat(" ", max(labelW-term.Width(r[0])-1, 1))
		}
		avail := w - margin - labelW
		val := r[1]
		lines := []string{val}
		if avail > 4 && term.Width(val) > avail {
			lines = term.Wrap(val, avail)
		}
		for i, l := range lines {
			if i == 0 {
				out = append(out, Margin(margin)+label+l)
			} else {
				out = append(out, pad+l)
			}
		}
	}
	return out
}

// Window returns the first visible index of a list of n entries so that
// cursor stays visible in room entries, keeping the previous offset when
// possible.
func Window(n, cursor, offset, room int) int {
	if room <= 0 || n <= room {
		return 0
	}
	if cursor < offset {
		offset = cursor
	}
	if cursor >= offset+room {
		offset = cursor - room + 1
	}
	return min(max(offset, 0), n-room)
}

// More renders the "↑ N more" / "↓ N more" rows.
func More(env dialogs.Env, up bool, n, margin int) string {
	g := env.Glyphs.Down
	if up {
		g = env.Glyphs.Up
	}
	return Margin(margin) + Dim(env, fmt.Sprintf("%s %d more", g, n))
}

// Box draws body inside a rounded border of width w with one column of
// inner padding; close puts ✕ in the top border (design §2.4.10).
func Box(env dialogs.Env, body []string, w int, close bool) []string {
	g := env.Glyphs
	th := env.Theme
	inner := max(w-4, 1)
	top := g.RoundTL + strings.Repeat(g.BoxH, max(w-2, 0)) + g.RoundTR
	if close && w >= 6 {
		top = g.RoundTL + strings.Repeat(g.BoxH, w-5) + g.Close + g.BoxH + g.RoundTR
	}
	out := []string{th.Render(theme.Rule, top)}
	for _, l := range body {
		l = term.Truncate(l, inner)
		out = append(out, th.Render(theme.Rule, g.BoxV)+" "+term.PadRight(l, inner)+" "+th.Render(theme.Rule, g.BoxV))
	}
	out = append(out, th.Render(theme.Rule, g.RoundBL+strings.Repeat(g.BoxH, max(w-2, 0))+g.RoundBR))
	return out
}

// Rule is a full-width solid rule.
func Rule(env dialogs.Env, w int) string {
	return env.Theme.Render(theme.Rule, layout.Rule(w, env.Glyphs.Rule))
}

// RightAlign joins left and right on one row of width w.
func RightAlign(left, right string, w int) string {
	gap := w - term.Width(left) - term.Width(right)
	if gap < 1 {
		return term.Truncate(left, max(w-term.Width(right)-1, 0)) + " " + right
	}
	return left + strings.Repeat(" ", gap) + right
}
