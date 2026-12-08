package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
)

// /init (CMD-35, MEM-12): sxh-daemon owns the prompt text
// (instructions.init_prompt, docs/protocol/workspace.md), so every client
// asks the same thing; the TUI submits it as an ordinary turn.

func init() {
	commands.Register(&commands.Command{
		Name:        "init",
		Prompt:      true,
		Description: "Initialize a new AGENTS.md file with codebase documentation",
		Gate:        string(daemonlink.GateInitPrompt),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return call(m, "instructions.init_prompt", map[string]any{"session_id": m.sid()}, func(m *Model, r struct {
				Prompt string `json:"prompt"`
				Target string `json:"target"`
				Exists bool   `json:"exists"`
			}, err error) tea.Cmd {
				if err != nil {
					return m.failed("instructions.init_prompt", err)
				}
				if strings.TrimSpace(r.Prompt) == "" {
					m.toast("sxh-daemon returned no /init prompt: nothing was sent", 5*time.Second)
					return nil
				}
				target := kit.Clean(r.Target)
				switch {
				case target == "":
				case r.Exists:
					m.toast(target+" exists: the model will suggest changes to it", 6*time.Second)
				default:
					m.toast("Asking the model to write "+target, 5*time.Second)
				}
				// As in Claude Code the transcript keeps "❯ /init", not
				// the prompt (customcmds.go).
				return m.sendCommandTurn("init", args, r.Prompt, "")
			})
		},
	})
}
