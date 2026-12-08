package app

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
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
		builtinProgress[c.name] = "running"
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
	builtinProgress["insights"] = "analyzing your sessions"
	// While the prompt is made, the command line shows with Claude Code's
	// progress message; Esc stops waiting for it.
	RegisterLiveRows(func(m *Model, w int) []string { return m.builtinPromptLiveRows(w) })
	RegisterKeyHook(func(m *Model, msg tea.KeyPressMsg, _ keymap.Action) (tea.Cmd, bool) {
		p := builtinPending(m)
		if p.cancel == nil || msg.String() != "esc" || m.dlg.Len() > 0 {
			return nil, false
		}
		p.cancel()
		*p = builtinPendingState{}
		return nil, true
	})
}

// builtinProgress is each command's progressMessage.
var builtinProgress = map[string]string{}

// builtinPendingState is the prompt being made.
type builtinPendingState struct {
	name, args string
	cancel     context.CancelFunc
	seq        int
}

func builtinPending(m *Model) *builtinPendingState {
	return feature[builtinPendingState](m, "builtin_prompt.pending")
}

func (m *Model) builtinPromptLiveRows(w int) []string {
	p := builtinPending(m)
	if p.cancel == nil {
		return nil
	}
	o := m.trOptions()
	out := transcript.UserPrompt(strings.TrimSpace("/"+p.name+" "+p.args), w, o, transcript.UserPromptStyle{Glyph: true, Plain: true})
	return append(out, "  "+o.Theme.Render(theme.Subtle, builtinProgress[p.name]+"…"))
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
	// /insights makes many model calls: the call waits past the RPC
	// timeout until it answers or Esc cancels it.
	p := builtinPending(m)
	if p.cancel != nil {
		p.cancel()
	}
	ctx, cancel := context.WithCancel(daemonlink.LongCall(m.ctx))
	seq := p.seq + 1
	*p = builtinPendingState{name: name, args: args, cancel: cancel, seq: seq}
	link := m.o.Link
	render := func() tea.Msg {
		var r builtinPrompt
		err := link.Call(ctx, "commands.builtin_prompt", params, &r)
		return callMsg{then: func(m *Model) tea.Cmd {
			p := builtinPending(m)
			if p.seq != seq || p.cancel == nil {
				return nil // cancelled with Esc
			}
			p.cancel()
			*p = builtinPendingState{seq: seq}
			return m.builtinPromptDone(name, args, r, err)
		}}
	}
	return tea.Batch(stamp, render)
}

func (m *Model) builtinPromptDone(name, args string, r builtinPrompt, err error) tea.Cmd {
	if err != nil {
		m.customFailed(name, args, err)
		return nil
	}
	if strings.TrimSpace(r.Prompt) == "" {
		m.toast("/"+name+" rendered an empty prompt", 4*time.Second)
		return nil
	}
	return m.sendCommandTurn(name, args, r.Prompt, r.Effort)
}
