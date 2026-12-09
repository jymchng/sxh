package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The warm-cache confirmation (SESS-22): Claude Code 2.1.337's JIe
// without a hook reason. A model or effort change re-reads the whole
// history when the conversation's prompt cache may still be warm, so it
// asks first:
//
//	Switch model? / Change effort level?
//	Your next response will be slower and use more tokens
//
//	This conversation is cached for the current model. Switching to
//	**<model>** means the full history gets re-read.
//
//	❯ 1. Yes, switch to <model>
//	  2. No, go back
//
// It asks only while the main thread's cache may be warm (its last
// request within the TTL) and output was produced since the user last
// said yes (cacheMissAckedAtOutputTokens; a compaction counts as yes).

const cacheWarnID = "cache-miss-confirm"

// modelSwitchLosesCache is Claude Code's x6s: the cache may be warm, the
// target differs from the session's model, and the last response did
// not come from the target already.
func (m *Model) modelSwitchLosesCache(provider, model string) bool {
	if !state.CacheMissNeedsConfirm(m.s, m.clock.Now()) || model == "" {
		return false
	}
	curP, cur := state.EffectiveModel(m.s)
	if cur == model && (provider == "" || curP == "" || provider == curP) {
		return false
	}
	return state.SessionPromptCache(m.s).Model != model
}

// effortChangeLosesCache is Claude Code's Uqd: the cache may be warm,
// the model takes an effort, and the effective effort changes ("" =
// the model's default).
func (m *Model) effortChangeLosesCache(t *effortTarget, target string) bool {
	if t == nil || !state.CacheMissNeedsConfirm(m.s, m.clock.Now()) {
		return false
	}
	if t.known && !t.info.SupportsEffort {
		return false
	}
	eff := func(l string) string {
		if l == "" {
			return t.info.DefaultEffort
		}
		return l
	}
	return eff(target) != eff(t.current)
}

// confirmCacheMiss opens the confirmation. kind is "model" or "effort";
// target is the model's display name or the effort level ("" = auto).
// Yes acknowledges the miss and runs yes; No or Esc run no.
func (m *Model) confirmCacheMiss(kind, target string, yes, no func(m *Model) tea.Cmd) tea.Cmd {
	title, what := "Switch model?", "model"
	if kind != "model" {
		title, what = "Change effort level?", "effort level"
		if target == "" {
			target = "auto"
		}
	}
	target = term.Sanitize(target, term.Inline)
	env := m.env()
	sel := dialogs.NewSelect([]dialogs.Option{
		{Label: "Yes, switch to " + target, Value: "yes"},
		{Label: "No, go back", Value: "no"},
	})
	closeCmd := dialogs.Close(cacheWarnID, "")
	return m.Push(&kit.Menu{
		PaneID: cacheWarnID, Heading: title, HeadingTok: theme.Warning, RuleTok: theme.Warning,
		Subtitle: []string{"  " + env.Theme.Render(theme.Subtle, "Your next response will be slower and use more tokens"), ""},
		Wrapped: func(env dialogs.Env, w int) []string {
			bold := theme.Spec{Bold: true}.Render(target)
			text := "This conversation is cached for the current " + what + ". Switching to " + bold + " means the full history gets re-read."
			return dialogs.Indent(text, max(w-2, 10), 2)
		},
		Sel:  sel,
		Hint: "Enter to confirm · Esc to cancel",
		Choose: func(o dialogs.Option) tea.Cmd {
			if o.Value != "yes" {
				return tea.Batch(closeCmd, no(m))
			}
			state.AckCacheMiss(m.s)
			return tea.Batch(closeCmd, yes(m))
		},
		Cancel: func() tea.Cmd { return tea.Batch(closeCmd, no(m)) },
	})
}
