package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
)

// /radio and /stickers. In Claude Code 2.1.337 both come from the
// built-in "Extras" plugin (cc-plugin-promos); the command table only
// holds a stub (Evt) that is hidden in interactive sessions but still
// runs, and prints oEa(name) when no plugin answers. sxh has no Extras
// plugin (an Anthropic promotion), so the stub's text is the outcome.

func init() {
	for _, c := range []struct{ name, desc string }{
		{"radio", "Listen to Claude FM lo-fi radio"},
		{"stickers", "Check Claude Code sticker availability"},
	} {
		name := c.name
		commands.Register(&commands.Command{
			Name: name, Description: c.desc, Hidden: true,
			Run: func(h commands.Host, args string) tea.Cmd {
				m := modelOf(h)
				if m == nil {
					return nil
				}
				text := extrasMissing(name)
				return m.record(name, args, text, recUser, toastFallback(text, 5*time.Second))
			},
		})
	}
}

// extrasMissing is Claude Code's oEa text when the Extras plugin is not
// running.
func extrasMissing(name string) string {
	return "/" + name + " comes from Extras, which isn't running in this session."
}
