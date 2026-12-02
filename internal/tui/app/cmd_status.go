package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/usageview"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// /status (CMD-05, CMD-51): versions, connection, session, the effective
// model and effort, cost so far, and — when sxhd serves them — the MCP
// servers, instruction files and memory files. It opens while a turn runs.

func init() {
	commands.Register(&commands.Command{
		Name:        "status",
		Description: "Show version, connection, session, model and daemon capabilities",
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return h.Push(dialogs.NewInfo("status", "Status", h.StatusLines()))
			}
			return m.openStatus()
		},
	})
}

// statusExtra are the facts fetched for /status.
type statusExtra struct {
	mcp    *mcpCount
	instr  []usageview.InstructionFile
	mem    []usageview.MemoryEntry
	hasIns bool
	hasMem bool
}

type mcpCount struct {
	total, connected, failed, pending, disabled int
}

func (m *Model) openStatus() tea.Cmd {
	x := &statusExtra{}
	show := func(m *Model) tea.Cmd {
		rows := m.statusReport(x)
		return m.Push(&kit.TextPane{PaneID: "status", Heading: "Status",
			Build: func(env dialogs.Env, w, _ int) []string { return kit.Columns(env, rows, w, 2) }})
	}
	afterFiles := func(m *Model) tea.Cmd {
		if !m.o.Caps.Gate(daemonlink.GateMCP) {
			return show(m)
		}
		return call(m, "mcp.list", map[string]any{"session_id": m.sid()}, func(m *Model, r struct {
			Servers []struct {
				Status  string `json:"status"`
				Enabled bool   `json:"enabled"`
			} `json:"servers"`
		}, err error) tea.Cmd {
			if err == nil {
				c := &mcpCount{total: len(r.Servers)}
				for _, s := range r.Servers {
					switch s.Status {
					case "connected":
						c.connected++
					case "failed":
						c.failed++
					case "pending_approval":
						c.pending++
					case "disabled":
						c.disabled++
					}
				}
				x.mcp = c
			}
			return show(m)
		})
	}
	d := &contextData{}
	return m.contextFiles(d, func(m *Model) tea.Cmd {
		x.instr, x.mem = d.instr, d.mem
		x.hasIns, x.hasMem = d.instr != nil, d.mem != nil
		return afterFiles(m)
	})
}

// statusReport is the core /status rows with the model rows replaced by
// the effective model and the TUI-4 facts inserted before the features.
func (m *Model) statusReport(x *statusExtra) [][2]string {
	base := m.statusLines()
	var rows [][2]string
	features := len(base)
	for i, r := range base {
		if r[0] == "Features" {
			features = i - 1 // the blank row before it
			break
		}
	}
	for _, r := range base[:max(features, 0)] {
		if r[0] == "Model" || r[0] == "Tokens" {
			continue
		}
		rows = append(rows, r)
	}
	rows = append(rows, m.statusModelRows()...)
	rows = append(rows, statusExtraRows(x)...)
	return append(rows, base[max(features, 0):]...)
}

func (m *Model) statusModelRows() [][2]string {
	var rows [][2]string
	provider, model := state.EffectiveModel(m.s)
	if model != "" {
		v := kit.Clean(model)
		if m.s.Model() == "" {
			v += " (daemon default)"
		}
		rows = append(rows, [2]string{"Model", v})
	}
	if provider != "" {
		rows = append(rows, [2]string{"Provider", kit.Clean(provider)})
	}
	if w := state.ContextWindow(m.s); w > 0 {
		rows = append(rows, [2]string{"Context window", kit.Tokens(w) + " tokens"})
	}
	if e := state.Effort(m.s); e != "" {
		rows = append(rows, [2]string{"Effort", e})
	}
	if t := state.SessionTotals(m.s); t != nil {
		v := fmt.Sprintf("%s in · %s out · %d requests", kit.Tokens(t.Input+t.CacheRead+t.CacheWrite), kit.Tokens(t.Output), t.Requests)
		switch {
		case t.CostMicroUSD != nil && t.Priced:
			v += " · " + kit.USD(*t.CostMicroUSD)
		case t.CostMicroUSD != nil:
			v += " · " + kit.USD(*t.CostMicroUSD) + " + unpriced"
		case t.Requests > 0:
			v += " · unpriced"
		}
		rows = append(rows, [2]string{"Usage", v})
	} else if u := m.s.Usage(); u.Known {
		rows = append(rows, [2]string{"Tokens", fmt.Sprintf("%d in · %d out · %d calls", u.Input, u.Output, u.Calls)})
	}
	return rows
}

func statusExtraRows(x *statusExtra) [][2]string {
	var rows [][2]string
	if x.mcp != nil {
		c := x.mcp
		v := fmt.Sprintf("%d server(s)", c.total)
		var parts []string
		if c.connected > 0 {
			parts = append(parts, fmt.Sprintf("%d connected", c.connected))
		}
		if c.failed > 0 {
			parts = append(parts, fmt.Sprintf("%d failed", c.failed))
		}
		if c.pending > 0 {
			parts = append(parts, fmt.Sprintf("%d awaiting approval", c.pending))
		}
		if c.disabled > 0 {
			parts = append(parts, fmt.Sprintf("%d disabled", c.disabled))
		}
		if len(parts) > 0 {
			v += " · " + strings.Join(parts, " · ")
		}
		rows = append(rows, [2]string{"MCP servers", v + " · /mcp"})
	}
	if x.hasIns {
		loaded := 0
		for _, f := range x.instr {
			if f.Loaded {
				loaded++
			}
		}
		rows = append(rows, [2]string{"Instruction files", fmt.Sprintf("%d loaded of %d", loaded, len(x.instr))})
	}
	if x.hasMem {
		rows = append(rows, [2]string{"Memory files", fmt.Sprintf("%d · /memory", len(x.mem))})
	}
	return rows
}
