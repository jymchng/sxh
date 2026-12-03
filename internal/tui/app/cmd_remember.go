package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /remember [--user|--project] <text> (MEM-14): memory.remember appends
// the note as one dated line to the scope's MEMORY.md
// (docs/protocol/memory.md). The default scope is the project.

const rememberUsage = "Usage: /remember [--user] <text>"

// rememberArgs splits the scope flag from the note. ok is false when
// there is no text to save.
func rememberArgs(args string) (scope, text string, ok bool) {
	text = strings.TrimSpace(args)
	scope = "project"
	for {
		flag, rest, _ := strings.Cut(text, " ")
		switch flag {
		case "--user", "-u":
			scope = "user"
		case "--project", "-p":
			scope = "project"
		default:
			return scope, text, text != ""
		}
		text = strings.TrimSpace(rest)
	}
}

func init() {
	commands.Register(&commands.Command{
		Name: "remember", ArgHint: "[--user] <text>",
		Description: "Save a note to memory (project scope, or --user for every project)",
		Gate:        string(daemonlink.GateRemember),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			scope, text, ok := rememberArgs(args)
			if !ok {
				m.toast(rememberUsage, 5*time.Second)
				return nil
			}
			p := map[string]any{"session_id": m.sid(), "text": text, "scope": scope}
			return call(m, "memory.remember", p, func(m *Model, r struct {
				Scope string `json:"scope"`
				Path  string `json:"path"`
				Line  string `json:"line"`
			}, err error) tea.Cmd {
				switch {
				case daemonlink.IsCode(err, daemonlink.CodeUnavailable):
					return m.Push(kit.NewNotice("notice", theme.Error, "Nothing was saved: memory is disabled in sxh-daemon (memory.disabled)."))
				case err != nil:
					return m.failed("memory.remember", err)
				}
				if r.Scope == "" {
					r.Scope = scope
				}
				lines := []string{"Saved memory: " + r.Path + " (" + r.Scope + ")"}
				if r.Line != "" {
					lines = append(lines, r.Line)
				}
				return m.Push(kit.NewNotice("notice", theme.Text, lines...))
			})
		},
	})
}
