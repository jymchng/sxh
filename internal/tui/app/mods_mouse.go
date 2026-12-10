package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/mods"
)

// modsClick takes a left click on the band (Claude Code 2.1.339, live
// capture 57): the `[-]` mark folds the band, a click on the folded row
// unfolds it, and a click on a Button presses it. The band's rows end
// one blank row above the prompt's top border.
func (m *Model) modsClick(x, y int) (tea.Cmd, bool) {
	if !m.modsOn() || m.ti.lay.compTop < 0 {
		return nil, false
	}
	p := m.modsPlan(m.w, m.h)
	n := len(m.modsBandRows(p))
	top := m.ti.lay.compTop - 2 - n
	if n == 0 || y < top || y >= top+n || x >= p.cw {
		return nil, false
	}
	if modsOf(m).st.Collapsed {
		return m.modsToggleBand(), true
	}
	if bw := mods.BandColumns(p.cw); y == top && x > bw && x <= bw+len(mods.BandMark) {
		return m.modsToggleBand(), true
	}
	if d := m.modsBandDrawing(p); d != nil {
		for _, c := range d.Controls {
			if c.Kind == "Button" && y-top >= c.Y && y-top < c.Y+max(c.H, 1) && x >= c.X && x < c.X+c.W {
				return m.modsPress(siteBand, bandRequestID, c), true
			}
		}
	}
	return nil, true
}
