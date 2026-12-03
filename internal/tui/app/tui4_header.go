package app

import (
	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// The welcome header follows the attached session (model-at-launch). A
// session on the daemon's default model has no config.model in
// session.get, so cmd/sxh builds the header without a model; the
// effective model arrives with model.list's session entry (the attach
// hook in cmd_model.go) or a usage event, and the header takes it then.
// After /clear, /resume or a fork the header also takes the new
// session's working directory. Nothing is invented: an unknown model
// leaves the header line out.

type headerState struct{ session string }

func init() {
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		m.syncHeader()
		return nil
	})
}

func (m *Model) syncHeader() {
	if m.o.Header.IsZero() {
		return // no header (tests, embedded use)
	}
	hs := feature[headerState](m, "tui4.header")
	switch id := m.s.ID(); {
	case hs.session == "":
		hs.session = id // the header cmd/sxh built is this session's
	case hs.session != id:
		hs.session = id
		if ws := m.s.Info().WorkspacePath; ws != "" {
			m.o.Header.Cwd = term.HomeRel(ws, m.o.Term.Home)
		}
		m.o.Header.Model, m.o.Header.Provider, m.o.Header.Effort = "", "", ""
	}
	if e, ok := m.s.Ext(state.ExtSessionEffort).(string); ok {
		m.o.Header.Effort = e
	}
	if p, model := state.EffectiveModel(m.s); model != "" {
		m.o.Header.Model, m.o.Header.Provider = model, p
	}
}
