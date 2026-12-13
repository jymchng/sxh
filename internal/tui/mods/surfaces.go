package mods

import (
	"math"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// ToastBox draws a mod's toast as Claude Code's fullscreen renderer does
// (capture 04-probe-toast): a round box with a dim border, the plugin's
// name in grey on the first row, the text in the default colour on the
// next, one space of padding each side; as wide as its longest line plus
// four, at most maxW and ToastColumns+4 columns (longer text wraps, to
// ToastLines lines).
func ToastBox(th *theme.Theme, plugin, text string, maxW int) []string {
	if maxW < 5 {
		return nil
	}
	plugin = term.Sanitize(plugin, term.Inline)
	room := min(maxW-4, ToastColumns)
	var body []line
	body = append(body, layoutText([]span{{text: plugin, sp: th.Spec(theme.Subtle)}}, room, "truncate-end", 0)...)
	body = append(body, toastText(clean(text), room)...)
	inner := 0
	for _, l := range body {
		inner = max(inner, l.width())
	}
	dim := theme.Spec{Faint: true}
	out := []string{dim.Render("╭" + strings.Repeat("─", inner+2) + "╮")}
	for _, l := range body {
		row := dim.Render("│") + " " + renderLine(l) + strings.Repeat(" ", inner-l.width()) + " " + dim.Render("│")
		out = append(out, row)
	}
	out = append(out, dim.Render("╰"+strings.Repeat("─", inner+2)+"╯"))
	return out
}

// A toast's text takes at most ToastColumns columns and ToastLines
// lines; the last line takes what is left, cut with "…" (Claude Code
// 2.1.341 and 2.1.346, live: a 44-column box of three text lines,
// docs/cc-parity/captures/cc-2.1.346/mod-floating-boxes). The box so
// covers at most six rows at the top of the transcript.
const (
	ToastColumns = 40
	ToastLines   = 3
)

// toastText wraps a toast's text into at most ToastLines lines.
func toastText(text string, room int) []line {
	lines := layoutText([]span{{text: text}}, room, "wrap", 0)
	if len(lines) <= ToastLines {
		return lines
	}
	plain := func(l line) string {
		var b strings.Builder
		for _, s := range l {
			b.WriteString(s.text)
		}
		return strings.TrimRight(b.String(), " ")
	}
	// The last line runs on into the rest, two blanks between, and is
	// cut at the box's width.
	rest := plain(lines[ToastLines-1])
	for _, l := range lines[ToastLines:] {
		rest += "  " + plain(l)
		if term.Width(rest) > room {
			break
		}
	}
	out := append([]line(nil), lines[:ToastLines-1]...)
	return append(out, layoutText([]span{{text: rest}}, room, "truncate-end", 0)...)
}

func renderLine(l line) string {
	var b strings.Builder
	for _, s := range l {
		if s.sp.IsZero() {
			b.WriteString(s.text)
			continue
		}
		b.WriteString(s.sp.Style().Styled(s.text))
	}
	return b.String()
}

// ToastBar is a toast on the notifications row (place: 'bar', capture
// 05-probe-bar): the text alone in grey, without the plugin's name. The
// row is right-aligned by the caller.
func ToastBar(th *theme.Theme, text string) string {
	return th.Render(theme.Subtle, term.Sanitize(text, term.Inline))
}

// ToastClassic is a toast in the classic renderer: one grey line on the
// notification bar, the plugin's name first (capture 49:
// `probe: probe: a toast`). sxh draws only the fullscreen renderer; this
// is kept for the inline seat of a future classic mode.
func ToastClassic(th *theme.Theme, plugin, text string) string {
	return th.Render(theme.Subtle, term.Sanitize(plugin+": "+text, term.Inline))
}

// StatusRow is a mod's status entry under the prompt (capture 06):
// `  ⚠ <plugin>: <text>` in the warning yellow, cut with `…` at w.
func StatusRow(th *theme.Theme, g *term.GlyphSet, plugin, text string, w int) string {
	if g == nil {
		g = term.Unicode
	}
	s := g.Warning + " " + term.Sanitize(plugin, term.Inline) + ": " + term.Sanitize(text, term.Inline)
	s = term.TruncateWith(s, max(w-2, 1), g.Ellipsis)
	return "  " + th.Render(theme.Warning, s)
}

// BandMark is the band's fold mark at the right end of its first row.
const BandMark = "[-]"

// BandColumns is the room a band row's tree gets at transcript width w:
// the `[-]` mark and a space each side of it are kept (capture 53:
// bodyColumns=115 at 120 wide, 65 beside a pane at 70).
func BandColumns(w int) int { return max(w-5, 1) }

// BandMaxRows is the band's row limit (e.props.maxRows, capture 53).
const BandMaxRows = 15

// BandRows lays the band out at transcript width w: each plugin's rows
// in chain order, the `[-]` mark in grey on the first row's right end
// (columns w-4 to w-2, capture 14).
func BandRows(th *theme.Theme, rows [][]string, w int) []string {
	var out []string
	for _, r := range rows {
		out = append(out, r...)
	}
	if len(out) > BandMaxRows {
		out = out[:BandMaxRows]
	}
	if len(out) == 0 {
		return nil
	}
	bw := BandColumns(w)
	for i, r := range out {
		r = term.PadRight(term.Truncate(r, bw), bw)
		if i == 0 {
			r += " " + th.Render(theme.Subtle, BandMark) + " "
		}
		out[i] = r
	}
	return out
}

// BandCollapsed is the folded band's one row: `▸ plugin panel hidden ·
// <keys> or click to show`, in grey.
func BandCollapsed(th *theme.Theme, keys string, w int) string {
	if keys == "" {
		keys = "ctrl+x ctrl+a"
	}
	s := "▸ plugin panel hidden · " + keys + " or click to show"
	return th.Render(theme.Subtle, term.Truncate(s, w))
}

// Pane geometry.
const (
	// DockMinWidth is the terminal width from which a pane docks beside
	// the transcript; below it sits inline above the prompt (capture 22).
	DockMinWidth = 110
	// UnaskedMinWidth is the width from which a pane the mod opened on
	// its own seats before the person has opened it once (skill text).
	UnaskedMinWidth = 144
	// dockMinTranscript is the transcript's least width beside a pane.
	dockMinTranscript = 70
	// dockMaxBody is the docked pane body's greatest width.
	dockMaxBody = 89
)

// DockSplit is the transcript's width beside a docked pane at terminal
// width w (0: the pane does not dock). Measured in Claude Code 2.1.339
// (live-captures §2.4): 110→70, 120→70, 125→70, 130→72, 135→75,
// 140→77, 144→80, 150→83, 160→88, 170→94, 180→99, 200→110, 250→160:
// at least 70 columns, about 55%, and a pane body of at most 89.
func DockSplit(w int) int {
	if w < DockMinWidth {
		return 0
	}
	cw := int(math.Ceil(0.55 * float64(w)))
	cw = max(cw, dockMinTranscript, w-1-dockMaxBody)
	return min(cw, w-2)
}

// DockBodyColumns is the docked pane's body width at terminal width w.
func DockBodyColumns(w int) int {
	cw := DockSplit(w)
	if cw == 0 {
		return 0
	}
	return w - cw - 1
}

// DockRows draws a docked pane's column (separator included) h rows
// tall: the `│` separator dim on dark grey (light blue when focused),
// the body on dark grey, row 0 holding only the `✕` one column in from
// the right edge, the drawing from row 1 (captures 12, 16).
func DockRows(th *theme.Theme, g *term.GlyphSet, body []string, bodyW, h int, focused bool) []string {
	if g == nil {
		g = term.Unicode
	}
	bg := th.Spec(theme.DiffPanelBg)
	sep := theme.Spec{Faint: true, BG: bg.BG}
	if focused {
		sep = theme.Spec{FG: th.Spec(theme.Suggestion).FG, BG: bg.BG}
	}
	out := make([]string, 0, h)
	for i := 0; i < h; i++ {
		var row string
		if i == 0 {
			row = bg.Render(strings.Repeat(" ", max(bodyW-2, 0))) +
				theme.Spec{FG: th.Spec(theme.Subtle).FG, BG: bg.BG}.Render(g.Close) + bg.Render(" ")
		} else if k := i - 1; k < len(body) {
			row = onBackground(body[k], bodyW, bg)
		} else {
			row = bg.Render(strings.Repeat(" ", bodyW))
		}
		out = append(out, sep.Render(g.Bar)+row)
	}
	return out
}

// onBackground pads a styled row to w and lays the background under its
// unstyled stretches.
func onBackground(row string, w int, bg theme.Spec) string {
	row = term.Truncate(row, w)
	if pad := w - term.Width(row); pad > 0 {
		row += strings.Repeat(" ", pad)
	}
	// Re-open the background after every reset in the row.
	open := bg.Style().Styled("")
	open = strings.TrimSuffix(open, "\x1b[m")
	if open == "" {
		return row
	}
	row = strings.ReplaceAll(row, "\x1b[m", "\x1b[m"+open)
	row = strings.ReplaceAll(row, "\x1b[0m", "\x1b[0m"+open)
	row = strings.ReplaceAll(row, "\x1b[49m", "\x1b[49m"+open)
	return open + row + "\x1b[m"
}

// InlinePane draws a pane above the prompt (below 110 columns, capture
// 22): a round box w wide, its border dim (normal when focused), the
// `✕` in grey set into the top border two columns from the right corner,
// one column of padding each side; as tall as its body.
func InlinePane(th *theme.Theme, g *term.GlyphSet, body []string, w int, focused bool) []string {
	if g == nil {
		g = term.Unicode
	}
	if w < 6 {
		return nil
	}
	bsp := theme.Spec{Faint: true}
	if focused {
		bsp = theme.Spec{}
	}
	x := th.Spec(theme.Subtle)
	top := bsp.Render("╭"+strings.Repeat("─", w-4)) + x.Render(g.Close) + bsp.Render("─╮")
	out := []string{top}
	bw := w - 4
	for _, r := range body {
		r = term.PadRight(term.Truncate(r, bw), bw)
		out = append(out, bsp.Render("│")+" "+r+" "+bsp.Render("│"))
	}
	out = append(out, bsp.Render("╰"+strings.Repeat("─", w-2)+"╯"))
	return out
}

// InlineBodyColumns is an inline pane's body width at terminal width w.
func InlineBodyColumns(w int) int { return max(w-4, 1) }

// InlineBodyRows is an inline pane's body height at terminal height h:
// a third of what the prompt leaves (capture 55: 6 rows at 24).
func InlineBodyRows(h int, rows int) int {
	if rows > 0 {
		return rows
	}
	return max((h-6)/3, 1)
}
