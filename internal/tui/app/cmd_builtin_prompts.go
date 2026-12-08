package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// Claude Code 2.1.337's built-in prompt commands whose prompt is
// computed on the machine: /security-review, /team-onboarding and
// /insights. sxh-daemon renders the prompt (commands.builtin_prompt,
// feature builtin_prompts, docs/protocol/extensions.md); the client
// submits it as a command turn, so the transcript keeps "❯ /name args"
// and the model gets the prompt, as for /init.

// GateBuiltinPrompts opens commands.builtin_prompt.
const GateBuiltinPrompts daemonlink.Gate = "builtin_prompts"

func init() {
	daemonlink.RegisterGate(GateBuiltinPrompts, []string{"commands.builtin_prompt"})
	for _, c := range []struct{ name, desc string }{
		{"security-review", "Complete a security review of the pending changes on the current branch"},
		{"team-onboarding", "Help teammates ramp on sxh with a guide from your usage"},
		{"insights", "Generate a report analyzing your sxh sessions"},
	} {
		name := c.name
		commands.Register(&commands.Command{
			Name: name, Description: c.desc, Prompt: true,
			Gate: string(GateBuiltinPrompts),
			Run: func(h commands.Host, args string) tea.Cmd {
				m := modelOf(h)
				if m == nil {
					return nil
				}
				return m.runBuiltinPrompt(name, args)
			},
		})
	}
}

// builtinPrompt is the result of commands.builtin_prompt.
type builtinPrompt struct {
	Prompt       string   `json:"prompt"`
	AllowedTools []string `json:"allowed_tools"`
	Effort       string   `json:"effort"`
}

// teamOnboardingUsed is the global state key /team-onboarding stamps
// (Claude Code's teamOnboardingLastUsedAt, milliseconds).
var teamOnboardingUsed = prefs.G("teamOnboardingLastUsedAt")

func (m *Model) runBuiltinPrompt(name, args string) tea.Cmd {
	var stamp tea.Cmd
	if name == "team-onboarding" {
		stamp = m.setPrefsThen(func(*Model, error) tea.Cmd { return nil },
			prefs.Change{Pref: teamOnboardingUsed, Value: m.now.UnixMilli()})
	}
	params := map[string]any{"session_id": m.sid(), "name": name, "arguments": args}
	render := call(m, "commands.builtin_prompt", params, func(m *Model, r builtinPrompt, err error) tea.Cmd {
		if err != nil {
			m.customFailed(name, args, err)
			return nil
		}
		if strings.TrimSpace(r.Prompt) == "" {
			m.toast("/"+name+" rendered an empty prompt", 4*time.Second)
			return nil
		}
		return m.sendCommandTurn(name, args, r.Prompt, r.Effort)
	})
	return tea.Batch(stamp, render)
}
