package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/keymap"
)

// Feature hooks: generic seams that let one feature file wire itself into
// the root model without editing the core files. Register from init();
// hooks run in registration order.

// SetupHook runs at the end of New (composer options, interceptors, menu
// sources). The returned command runs from Init.
type SetupHook func(m *Model) tea.Cmd

// UpdateHook runs after Update handled any message (before the frame is
// armed): debounced fetches, reloads, placeholders.
type UpdateHook func(m *Model, msg tea.Msg) tea.Cmd

// KeyHook sees a key, with the action the keymap resolved ("" = none),
// before the action router and the composer when no modal pane is open.
// ok=true consumes the key.
type KeyHook func(m *Model, msg tea.KeyPressMsg, a keymap.Action) (cmd tea.Cmd, ok bool)

// SubmitHook sees a composer submission before the built-in routing
// (slash command, prompt). ok=true consumes it.
type SubmitHook func(m *Model, sub composer.Submission) (cmd tea.Cmd, ok bool)

// LiveRowsHook adds rows to the live area, above the queued prompts (for
// example a running "!" command). Rows are at most w cells wide.
type LiveRowsHook func(m *Model, w int) []string

var (
	setupHooks    []SetupHook
	updateHooks   []UpdateHook
	keyHooks      []KeyHook
	submitHooks   []SubmitHook
	liveRowsHooks []LiveRowsHook
	statusValues  = map[string]func(m *Model) string{}
)

// RegisterSetupHook adds a SetupHook.
func RegisterSetupHook(h SetupHook) { setupHooks = append(setupHooks, h) }

// RegisterUpdateHook adds an UpdateHook.
func RegisterUpdateHook(h UpdateHook) { updateHooks = append(updateHooks, h) }

// RegisterKeyHook adds a KeyHook.
func RegisterKeyHook(h KeyHook) { keyHooks = append(keyHooks, h) }

// RegisterSubmitHook adds a SubmitHook.
func RegisterSubmitHook(h SubmitHook) { submitHooks = append(submitHooks, h) }

// RegisterLiveRows adds a LiveRowsHook.
func RegisterLiveRows(h LiveRowsHook) { liveRowsHooks = append(liveRowsHooks, h) }

// RegisterStatusValue publishes a named local value to footer segments and
// warnings (statusline.Ctx.Value).
func RegisterStatusValue(name string, fn func(m *Model) string) { statusValues[name] = fn }

func (m *Model) runSetupHooks() {
	for _, h := range setupHooks {
		if cmd := h(m); cmd != nil {
			m.initCmds = append(m.initCmds, cmd)
		}
	}
}

func (m *Model) runUpdateHooks(msg tea.Msg) tea.Cmd {
	var cmds []tea.Cmd
	for _, h := range updateHooks {
		if cmd := h(m, msg); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

func (m *Model) runKeyHooks(msg tea.KeyPressMsg, a keymap.Action) (tea.Cmd, bool) {
	for _, h := range keyHooks {
		if cmd, ok := h(m, msg, a); ok {
			return cmd, true
		}
	}
	return nil, false
}

func (m *Model) runSubmitHooks(sub composer.Submission) (tea.Cmd, bool) {
	for _, h := range submitHooks {
		if cmd, ok := h(m, sub); ok {
			return cmd, true
		}
	}
	return nil, false
}

func (m *Model) liveRows(w int) []string {
	var out []string
	for _, h := range liveRowsHooks {
		out = append(out, h(m, w)...)
	}
	return out
}

func (m *Model) statusValue(name string) string {
	if fn, ok := statusValues[name]; ok {
		return fn(m)
	}
	return ""
}

// feature returns the per-model state of a feature file, creating it on
// first use (features keep their state here instead of Model fields).
func feature[T any](m *Model, key string) *T {
	if m.feat == nil {
		m.feat = map[string]any{}
	}
	if v, ok := m.feat[key].(*T); ok {
		return v
	}
	v := new(T)
	m.feat[key] = v
	return v
}
