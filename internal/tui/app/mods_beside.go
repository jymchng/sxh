package app

// Mods (area 5): the BesidePrompt site. A mod's cell stands at the right
// of the footer row under the prompt; the prompt, its two rules and the
// footer give its columns up. A Box of the cell that floats
// (`position: "absolute"`, `anchor: "above"`) is drawn over the rows
// above the prompt and cut at the queued lines (Claude Code 2.1.346,
// captures cc-2.1.346/mod-floating-boxes).

import (
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/mods"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// besideRequestID is Claude Code's request id of the site.
const besideRequestID = "site:beside-prompt"

// besideRaised reports whether the site is raised: not while a picker,
// the help or a question is open, the band is folded, or in the linear
// (screen reader) layout.
func (m *Model) besideRaised() bool {
	if !m.modsOn() || m.o.Term.Linear || m.w <= 0 || m.h < smallRows {
		return false
	}
	st := modsOf(m).st
	if !st.Hooked(siteBeside) || st.Collapsed {
		return false
	}
	if m.dlg.TopAt(dialogs.Pane) != nil || m.dlg.TopAt(dialogs.Below) != nil || m.comp.MenuOpen() && !m.comp.SlashMenuOpen() {
		return false
	}
	footToast, _ := m.toastsByRow()
	return footToast == ""
}

// besideSite is the site's request at terminal width w.
func (m *Model) besideSite(w, h int) (siteReq, bool) {
	if !m.besideRaised() {
		return siteReq{}, false
	}
	rows, cols := mods.BesideFloat(w, h)
	props := map[string]any{"maxColumns": max(0, mods.BesideColumns(w)-1), "floatRows": rows, "floatColumns": cols, "isWorking": m.busy()}
	return m.site(siteBeside, besideRequestID, "", props, &daemonlink.ModsViewport{Columns: w, Rows: h, IsFullscreen: true}), true
}

// modsBeside is the site's drawing (the zero value when it is not
// raised or not answered).
func (m *Model) modsBeside(w, h int) mods.Beside {
	s, ok := m.besideSite(w, h)
	if !ok {
		return mods.Beside{}
	}
	a := m.answer(s)
	if a == nil || a.Tree == nil {
		return mods.Beside{}
	}
	rows, cols := mods.BesideFloat(w, h)
	c := m.modsCtx(a.Plugin(), mods.Site{Component: siteBeside, RequestID: besideRequestID})
	return mods.DrawBeside(a.Tree, max(0, mods.BesideColumns(w)-1), rows, cols, c)
}

// modsBesideCell draws the cell on the prompt block's rows (the upper
// rule first): its last row on row foot, the footer's, flush right. A
// cell taller than the block is cut at its top.
func modsBesideCell(block []string, b mods.Beside, foot, w int) []string {
	if b.Cell == nil || foot >= len(block) {
		return block
	}
	lines := b.Cell.Lines
	if len(lines) > foot+1 {
		lines = lines[len(lines)-foot-1:]
	}
	left := w - b.Cell.W
	for i, l := range lines {
		y := foot - len(lines) + 1 + i
		block[y] = term.PadRight(term.Truncate(block[y], left), left) + l
	}
	return block
}

// modsBesideFloat paints the floating Boxes over the rows above the
// prompt, cw cells wide. Their room ends on the row above the blank row
// over the prompt (and above the tail rows stacked on the prompt: a
// band, an inline pane, a panel) and is flush with the right edge. The
// rows of a queued message are not painted over.
func (m *Model) modsBesideFloat(upper []string, b mods.Beside, cw, tail int) []string {
	if b.Float == nil {
		return upper
	}
	bottom := len(upper) - 2 - tail
	queued := m.queuedRowsIn(upper, cw)
	x := cw - b.Float.W
	for y := 0; y < b.Float.H; y++ {
		i := bottom - (b.Float.H - 1 - y)
		if i < 0 || i >= len(upper) || queued[i] {
			continue
		}
		upper[i] = b.Float.Over(term.PadRight(upper[i], cw), y, x, cw)
	}
	return upper
}

// queuedRowsIn finds the queued messages' rows among the rows above the
// prompt (the `Queued` hint row under them is not one).
func (m *Model) queuedRowsIn(upper []string, cw int) map[int]bool {
	q := m.queueRows(cw)
	if len(q) < 2 {
		return nil
	}
	for at := len(upper) - len(q); at >= 0; at-- {
		match := true
		for i := range q {
			if upper[at+i] != q[i] {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		out := map[int]bool{}
		for i := range q[:len(q)-1] {
			if q[i] != "" {
				out[at+i] = true
			}
		}
		return out
	}
	return nil
}
