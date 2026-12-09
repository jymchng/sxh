package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/workflow/keyword"
)

// The ultracode keyword in the draft, as Claude Code 2.1.337: while the
// draft carries "ultracode" (and dynamic workflows are on) the
// notifications row says "Dynamic workflow requested for this turn ·
// alt+w to ignore" (30 s); chat:workflowKeywordToggle (alt+w) ignores the
// keyword for this prompt ("Ultracode keyword ignored for this prompt ·
// alt+w to undo", 5 s) and again restores it. The prompt is then sent
// with turn.submit workflow_keyword_ignored (feature
// workflow_keyword_ignore), so the daemon adds no workflow reminder.
// Removing the keyword from the draft forgets the choice.

// GateWorkflowKeywordIgnore is turn.submit workflow_keyword_ignored.
const GateWorkflowKeywordIgnore daemonlink.Gate = "workflow_keyword_ignore"

const (
	keywordActiveFor  = 30 * time.Second
	keywordIgnoredFor = 5 * time.Second
)

type keywordUI struct {
	ignored bool
	shown   string // the keyword notice on the notifications row
	had     bool   // the draft had the keyword at the last frame
}

func keywordState(m *Model) *keywordUI { return feature[keywordUI](m, "workflow_keyword") }

func (m *Model) keywordKey() string {
	if ks := m.keys.KeysFor(keymap.Composer, keymap.ComposerWorkflowKeyword); len(ks) > 0 {
		return ks[0]
	}
	return ""
}

func (m *Model) keywordWorks() bool {
	return m.gate(string(GateWorkflows))
}

// toggleWorkflowKeyword is chat:workflowKeywordToggle; it acts only
// while the draft carries the keyword.
func (m *Model) toggleWorkflowKeyword() tea.Cmd {
	if !m.keywordWorks() || !keyword.Has(m.comp.Value()) {
		return nil
	}
	st := keywordState(m)
	st.ignored = !st.ignored
	if st.ignored {
		text := "Ultracode keyword ignored for this prompt"
		if k := m.keywordKey(); k != "" {
			text += " · " + k + " to undo"
		}
		m.toasts.Show(text, m.now, keywordIgnoredFor)
		st.shown = text
		return nil
	}
	if m.toasts.Current(m.now) == st.shown {
		m.toasts.Clear()
	}
	st.shown = ""
	return nil
}

// keywordFrame keeps the notice in step with the draft.
func (m *Model) keywordFrame() {
	if !m.keywordWorks() {
		return
	}
	st := keywordState(m)
	has := keyword.Has(m.comp.Value())
	switch {
	case !has:
		if st.had && st.shown != "" && m.toasts.Current(m.now) == st.shown {
			m.toasts.Clear()
		}
		st.ignored, st.shown = false, ""
	case !st.had && !st.ignored:
		text := "Dynamic workflow requested for this turn"
		if k := m.keywordKey(); k != "" {
			text += " · " + k + " to ignore"
		}
		m.toasts.Show(text, m.now, keywordActiveFor)
		st.shown = text
	}
	st.had = has
}

func init() {
	daemonlink.RegisterGate(GateWorkflowKeywordIgnore, nil, "workflow_keyword_ignore")
	RegisterFrameHook(func(m *Model) tea.Cmd { m.keywordFrame(); return nil })
	RegisterSubmitOptionsHook(func(m *Model, text string, o *daemonlink.SubmitOptions) {
		st := keywordState(m)
		if st.ignored && keyword.Has(text) && m.gate(string(GateWorkflowKeywordIgnore)) {
			o.IgnoreWorkflowKeyword = true
		}
		st.ignored, st.had, st.shown = false, false, ""
	})
}
