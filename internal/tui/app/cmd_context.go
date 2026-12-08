package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/usageview"
)

// /context [all] (SESS-12, CMD-13): the context grid from session.context,
// with the instruction files (instructions.list) and memory files
// (memory.list) that feed it.

func init() {
	commands.Register(&commands.Command{
		Name: "context", ArgHint: "[all]", Description: "Show what fills the context",
		Gate: string(daemonlink.GateContext),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.openContext(strings.TrimSpace(args) == "all")
		},
	})
}

type contextData struct {
	ctx   usageview.Context
	instr []usageview.InstructionFile
	mem   []usageview.MemoryEntry
}

func (m *Model) openContext(all bool) tea.Cmd {
	return call(m, "session.context", map[string]any{"session_id": m.sid()}, func(m *Model, c usageview.Context, err error) tea.Cmd {
		if err != nil {
			return m.failed("context", err)
		}
		d := &contextData{ctx: c}
		return m.contextFiles(d, func(m *Model) tea.Cmd {
			o := usageview.ContextOptions{Instructions: d.instr, Memory: d.mem, Home: m.o.Term.Home, All: all}
			return m.Push(&kit.TextPane{
				PaneID: "context", Heading: "Context usage",
				Build: func(env dialogs.Env, w, _ int) []string {
					return usageview.ContextLines(env, d.ctx, o, w)
				},
			})
		})
	})
}

// contextFiles loads the instruction and memory files when the daemon
// serves them; a closed gate or an error leaves the list out (nil).
func (m *Model) contextFiles(d *contextData, then func(m *Model) tea.Cmd) tea.Cmd {
	loadMem := func(m *Model) tea.Cmd {
		if !m.o.Caps.Gate(daemonlink.GateMemory) {
			return then(m)
		}
		return call(m, "memory.list", map[string]any{"session_id": m.sid()}, func(m *Model, r struct {
			Entries []usageview.MemoryEntry `json:"entries"`
		}, err error) tea.Cmd {
			if err == nil {
				d.mem = append([]usageview.MemoryEntry{}, r.Entries...)
			}
			return then(m)
		})
	}
	if !m.o.Caps.Gate(daemonlink.GateInstructions) {
		return loadMem(m)
	}
	return call(m, "instructions.list", map[string]any{"session_id": m.sid()}, func(m *Model, r struct {
		Files []usageview.InstructionFile `json:"files"`
	}, err error) tea.Cmd {
		if err == nil {
			d.instr = append([]usageview.InstructionFile{}, r.Files...)
		}
		return loadMem(m)
	})
}
