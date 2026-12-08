package app

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The Status and Usage tabs of the settings dialog (CMD-05: `Status ·
// Config · Usage`). /status fetches its facts first and opens the dialog
// on Status; /config opens it on Config with the facts /status last saw.

const extStatusExtra = "tui4.status_extra"

func init() {
	RegisterConfigTab("Status", 10, func(m *Model) cfgdlg.TabView {
		x, _ := m.s.Ext(extStatusExtra).(*statusExtra)
		if x == nil {
			x = &statusExtra{}
		}
		rows := m.statusReport(x)
		diag := statusDiagnostics(x, m.o.Term.Home)
		return &linesTab{lines: func(env dialogs.Env, w int) []string {
			out := kit.Columns(env, rows, w, 2)
			if len(diag) > 0 {
				// Claude Code's "System diagnostics" section: a bold title
				// and one warning line per finding.
				out = append(out, "", "  "+kit.Title(env, "System diagnostics"))
				for _, d := range diag {
					out = append(out, kit.Para(env, "⚠ "+d, w, 2, theme.Warning)...)
				}
			}
			return out
		}}
	})
	RegisterConfigTab("Usage", 30, func(m *Model) cfgdlg.TabView {
		t := state.SessionTotals(m.s)
		return &linesTab{lines: func(env dialogs.Env, w int) []string { return usageTabLines(env, t, w) }}
	})
}

// usageTabLines summarises the session totals usage.recorded carries
// (session_totals); /usage has the per-model report.
func usageTabLines(env dialogs.Env, t *state.UsageTotals, w int) []string {
	if t == nil {
		return []string{"  " + kit.Dim(env, "No usage reported for this session yet."), "", "  " + kit.Dim(env, "/usage shows the full report.")}
	}
	cost := "unpriced"
	switch {
	case t.Requests == 0:
		cost = "no model calls yet"
	case t.CostMicroUSD != nil && t.Priced:
		cost = kit.USD(*t.CostMicroUSD)
	case t.CostMicroUSD != nil:
		cost = kit.USD(*t.CostMicroUSD) + fmt.Sprintf(" + %d unpriced request(s)", t.UnpricedRequests)
	}
	rows := [][2]string{
		{"Cost", cost},
		{"Input tokens", kit.Tokens(t.Input)},
		{"Output tokens", kit.Tokens(t.Output)},
		{"Cache read", kit.Tokens(t.CacheRead)},
		{"Cache write", kit.Tokens(t.CacheWrite)},
		{"API time", kit.Duration(t.APIMS)},
		{"Requests", fmt.Sprint(t.Requests)},
	}
	out := kit.Columns(env, rows, w, 2)
	return append(out, "", "  "+kit.Dim(env, "/usage shows wall time, code changes and the per-model report."))
}

// linesTab is a read-only, scrollable tab.
type linesTab struct {
	lines  func(env dialogs.Env, w int) []string
	offset int
	room   int
	n      int
}

func (t *linesTab) HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd) {
	switch a {
	case keymap.SelectPrev:
		t.offset = max(t.offset-1, 0)
		return true, nil
	case keymap.SelectNext:
		if t.offset+t.room < t.n {
			t.offset++
		}
		return true, nil
	}
	return false, nil
}

func (t *linesTab) HandleKey(env dialogs.Env, msg tea.KeyPressMsg) (bool, tea.Cmd) { return false, nil }

func (t *linesTab) Lines(env dialogs.Env, w, h int) []string {
	all := t.lines(env, w)
	t.n = len(all)
	if len(all) <= h || h < 3 {
		t.room = len(all)
		t.offset = 0
		if len(all) > h && h > 0 {
			return all[:h]
		}
		return all
	}
	t.room = h - 1
	t.offset = min(t.offset, max(len(all)-t.room, 0))
	out := append([]string(nil), all[t.offset:t.offset+t.room]...)
	if rest := len(all) - t.offset - t.room; rest > 0 {
		out = append(out, kit.More(env, false, rest, 2))
	} else if t.offset > 0 {
		out = append([]string{kit.More(env, true, t.offset, 2)}, out[1:]...)
	}
	return out
}

func (t *linesTab) Height(env dialogs.Env, w int) int { return len(t.lines(env, w)) }

func (t *linesTab) Hint(multi, narrow bool) string {
	switch {
	case multi && narrow:
		return "←/→ · Esc"
	case multi:
		return "←/→ to switch · ↑/↓ to scroll · Esc to close"
	}
	return "Esc to close"
}
