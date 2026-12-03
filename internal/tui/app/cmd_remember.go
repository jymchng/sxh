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

// /remember [--user|--project] [type] <text> (MEM-14): memory.remember
// appends the note as one dated line to the scope's MEMORY.md
// (docs/protocol/memory.md). The default scope is the project. A leading
// type word (user, feedback, project, reference) tags the note. The
// daemon reports near-duplicates already in the index, found before the
// note was saved; they are shown first.

const rememberUsage = "Usage: /remember [--user] [user|feedback|project|reference] <text>"

// rememberTypes are the type words /remember recognises.
var rememberTypes = map[string]bool{"user": true, "feedback": true, "project": true, "reference": true}

// rememberArgs splits the scope flag from the note. ok is false when
// there is no text to save.
func rememberArgs(args string) (scope, text string, ok bool) {
	scope, _, text, ok = rememberArgsTyped(args)
	return scope, text, ok
}

// rememberArgsTyped also splits a leading type word ("feedback prefer
// tabs"); a type word alone is the note itself.
func rememberArgsTyped(args string) (scope, typ, text string, ok bool) {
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
			if w, rest, cut := strings.Cut(text, " "); cut && rememberTypes[strings.ToLower(w)] && strings.TrimSpace(rest) != "" {
				typ, text = strings.ToLower(w), strings.TrimSpace(rest)
			}
			return scope, typ, text, text != ""
		}
		text = strings.TrimSpace(rest)
	}
}

func init() {
	commands.Register(&commands.Command{
		Name: "remember", ArgHint: "[--user] [type] <text>",
		Description: "Save a note to memory (project scope, or --user for every project)",
		Gate:        string(daemonlink.GateRemember),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			scope, typ, text, ok := rememberArgsTyped(args)
			if !ok {
				m.toast(rememberUsage, 5*time.Second)
				return nil
			}
			p := map[string]any{"session_id": m.sid(), "text": text, "scope": scope}
			if typ != "" {
				p["type"] = typ
			}
			return call(m, "memory.remember", p, func(m *Model, r struct {
				Scope string   `json:"scope"`
				Path  string   `json:"path"`
				Line  string   `json:"line"`
				Dups  []string `json:"near_duplicates"`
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
				var lines []string
				if len(r.Dups) > 0 {
					lines = append(lines, "Similar memories already saved:")
					for _, d := range r.Dups {
						lines = append(lines, "  "+d)
					}
				}
				lines = append(lines, "Saved memory: "+r.Path+" ("+r.Scope+")")
				if r.Line != "" {
					lines = append(lines, r.Line)
				}
				return m.Push(kit.NewNotice("notice", theme.Text, lines...))
			})
		},
	})
}
