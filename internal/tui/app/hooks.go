package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Feature hooks: generic seams that let one feature file wire itself into
// the root model without editing the core files. Register from init();
// hooks run in registration order.

// SetupHook runs at the end of New (composer options, interceptors, menu
// sources). The returned command runs from Init.
type SetupHook func(m *Model) tea.Cmd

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
	keyHooks      []KeyHook
	submitHooks   []SubmitHook
	liveRowsHooks []LiveRowsHook
	statusValues  = map[string]func(m *Model) string{}
)

// RegisterSetupHook adds a SetupHook.
func RegisterSetupHook(h SetupHook) { setupHooks = append(setupHooks, h) }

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

// AttachHook runs when a session is loaded into the model (program start,
// a session swap, a reconnect); the command it returns typically reads
// feature state from sxh-daemon. Register from init().
type AttachHook func(m *Model) tea.Cmd

var attachHooks []AttachHook

// RegisterAttachHook adds an AttachHook.
func RegisterAttachHook(fn AttachHook) { attachHooks = append(attachHooks, fn) }

// runAttachHooks collects the attach hooks' commands.
func (m *Model) runAttachHooks() tea.Cmd {
	var cmds []tea.Cmd
	for _, fn := range attachHooks {
		cmds = append(cmds, fn(m))
	}
	return tea.Batch(cmds...)
}

// DeadlineHook reports when a feature next needs a frame (zero: never);
// FrameHook runs on every accepted frame and may return a command (for
// example a poll that is due). Both use the one app clock (design §4.1).
// Register from init().
type (
	DeadlineHook func(m *Model) time.Time
	FrameHook    func(m *Model) tea.Cmd
)

var (
	deadlineHooks []DeadlineHook
	frameHooks    []FrameHook
)

// RegisterDeadlineHook adds a DeadlineHook.
func RegisterDeadlineHook(fn DeadlineHook) { deadlineHooks = append(deadlineHooks, fn) }

// RegisterFrameHook adds a FrameHook.
func RegisterFrameHook(fn FrameHook) { frameHooks = append(frameHooks, fn) }

func (m *Model) runFrameHooks() tea.Cmd {
	var cmds []tea.Cmd
	for _, fn := range frameHooks {
		cmds = append(cmds, fn(m))
	}
	return tea.Batch(cmds...)
}

// ChangeHook runs after a batch of events was applied to the mirror (for
// features that react to state, such as opening a child's approval).
// Register from init().
type ChangeHook func(m *Model, ch state.Change) tea.Cmd

var changeHooks []ChangeHook

// RegisterChangeHook adds a ChangeHook.
func RegisterChangeHook(fn ChangeHook) { changeHooks = append(changeHooks, fn) }

// BelowFooterFunc renders rows drawn under the footer row (the agent
// panel); they are shed first when the screen is short. Views are pure.
type BelowFooterFunc func(m *Model, w int) []string

var belowFooter []BelowFooterFunc

// RegisterBelowFooter adds rows under the footer (call from init()).
func RegisterBelowFooter(fn BelowFooterFunc) { belowFooter = append(belowFooter, fn) }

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
