package app

import (
	"regexp"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/usageview"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// /context [all] (SESS-12, CMD-13) as Claude Code 2.1.337: the output is
// recorded inline as a display-only record (the grid in colour, the
// "Estimated tokens by category" legend, the collapsed detail sections
// or, with "all", the Memory files, and the Suggestions); the model reads
// Claude Code's "## Context Usage" markdown in its place. A daemon
// without display-only records shows the same lines in a pane.

func init() {
	commands.Register(&commands.Command{
		Name: "context", ArgHint: "[all]", Description: "Show what fills the context",
		Gate: string(daemonlink.GateContext),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.openContext(strings.TrimSpace(args))
		},
	})
}

type contextData struct {
	memOver string // memory.list index_over (memoryOver)
	ctx     usageview.Context
	instr   []usageview.InstructionFile
	mem     []usageview.MemoryEntry
}

func (m *Model) openContext(args string) tea.Cmd {
	all := strings.EqualFold(args, "all")
	// count: the figures counted with the provider's count_tokens, as
	// Claude Code 2.1.351's /context counts them (feature
	// context_count_tokens; an older daemon ignores it and estimates).
	return call(m, "session.context", map[string]any{"session_id": m.sid(), "count": true}, func(m *Model, c usageview.Context, err error) tea.Cmd {
		if err != nil {
			return m.failed("context", err)
		}
		d := &contextData{ctx: c}
		return m.contextFiles(d, func(m *Model) tea.Cmd {
			o := usageview.ContextOptions{Instructions: d.instr, Memory: d.mem, Home: m.o.Term.Home, All: all,
				ModelName: m.currentModelLabel(), ModelID: c.Model, Narrow: m.w > 0 && m.w < 80}
			if o.ModelName == "" {
				o.ModelName = c.Model
			}
			// Claude Code renders at the conversation width.
			w := max(m.w-transcript.ResultIndent-1, 20)
			text := strings.Join(usageview.ContextLines(m.env(), d.ctx, o, w), "\n")
			pane := func(m *Model) tea.Cmd {
				return m.Push(&kit.TextPane{
					PaneID: "context", Heading: "Context usage",
					Build: func(env dialogs.Env, w, _ int) []string {
						var out []string
						for _, l := range usageview.ContextLines(env, d.ctx, o, w-2)[1:] {
							out = append(out, "  "+l)
						}
						return out
					},
				})
			}
			return m.recordDisplayOnly("context", args, text, usageview.ContextMeta(d.ctx, o), pane)
		})
	})
}

// sgr matches an SGR escape (colours and attributes only).
var sgr = regexp.MustCompile("\x1b\\[[0-9;:]*m")

// sanitizeKeepSGR sanitises a display-only record's output and keeps its
// colours: SGR escapes stay, every other control is cleaned.
func sanitizeKeepSGR(s string) string {
	var b strings.Builder
	last := 0
	for _, loc := range sgr.FindAllStringIndex(s, -1) {
		b.WriteString(term.Sanitize(s[last:loc[0]], term.ToolOutput))
		b.WriteString(s[loc[0]:loc[1]])
		last = loc[1]
	}
	b.WriteString(term.Sanitize(s[last:], term.ToolOutput))
	return b.String()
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
			Over    map[string]string       `json:"index_over"`
		}, err error) tea.Cmd {
			if err == nil {
				d.memOver = memoryOver(r.Over)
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
