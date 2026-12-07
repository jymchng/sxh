package app

import (
	"encoding/json"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Prompt suggestions and the session recap (promptSuggestionEnabled,
// awaySummaryEnabled), as Claude Code 2.1.337 runs them. Both are model
// calls on a fork of the session context: session.side_query with a
// purpose (feature side_query_purpose); the daemon holds the prompts.
//
// Prompt suggestion: when a turn completes while the terminal has focus,
// the predicted next prompt is shown as the empty composer's placeholder.
// Tab puts it in the composer; Enter on the empty composer sends it.
// Typing hides it; a new turn drops it.
//
// Recap: once the terminal has lost focus and the session is idle for 3
// minutes, a one-line "※ recap: …" is added to the conversation, when
// at least 3 prompts were sent (and 2 since the last recap), the
// composer is empty and no turn runs.

const gateSidePurpose = "side_query_purpose"

type suggestState struct {
	text    string // the suggestion on show ("" = none)
	pending string // query id of the call in flight
	seq     int
}

func suggestUI(m *Model) *suggestState { return feature[suggestState](m, "prompt_suggestion") }

func (m *Model) promptSuggestionsOn() bool {
	return m.gate(gateSidePurpose) && m.prefs.Bool(prefs.PromptSuggest, true) && m.o.Role.CanSubmit()
}

// suggestAfterTurn asks for a suggestion after a completed turn.
func (m *Model) suggestAfterTurn() tea.Cmd {
	st := suggestUI(m)
	m.clearSuggestion()
	if !m.promptSuggestionsOn() || m.ti.blurred || m.s.PermissionMode() == "plan" ||
		len(m.s.PendingApprovals()) > 0 || m.s.ActiveTurn() != nil {
		return nil
	}
	st.seq++
	seq, id := st.seq, newQueryID()
	st.pending = id
	params := map[string]any{"session_id": m.sid(), "query_id": id, "purpose": "prompt_suggestion"}
	return call(m, "session.side_query", params, func(m *Model, r sideAnswer, err error) tea.Cmd {
		st := suggestUI(m)
		if st.seq != seq {
			return nil
		}
		st.pending = ""
		text := strings.TrimSpace(r.Answer)
		if err != nil || text == "" || m.comp.Value() != "" || m.s.ActiveTurn() != nil {
			return nil
		}
		st.text = text
		if m.comp.Placeholder() == "" {
			m.comp.SetPlaceholder(text)
		}
		return nil
	})
}

// clearSuggestion drops the suggestion (and a call in flight).
func (m *Model) clearSuggestion() {
	st := suggestUI(m)
	if st.pending != "" {
		id := st.pending
		st.pending = ""
		st.seq++
		link, ctx, sid := m.o.Link, m.ctx, m.sid()
		go func() {
			_ = link.Call(ctx, "session.side_query.cancel", map[string]any{"session_id": sid, "query_id": id}, nil)
		}()
	}
	if st.text != "" && m.comp.Placeholder() == st.text {
		m.comp.SetPlaceholder("")
	}
	st.text = ""
}

// suggestKeys: Tab takes the suggestion, Enter sends it.
func suggestKeys(m *Model, msg tea.KeyPressMsg, _ keymap.Action) (tea.Cmd, bool) {
	st := suggestUI(m)
	if st.text == "" || m.comp.Value() != "" || m.comp.Placeholder() != st.text || m.comp.Disabled() != "" {
		return nil, false
	}
	switch msg.String() {
	case "tab":
		text := st.text
		m.clearSuggestion()
		m.comp.SetValue(text)
		return nil, true
	case "enter":
		text := st.text
		m.clearSuggestion()
		m.comp.SetValue(text)
		return nil, false // the composer sends it
	}
	return nil, false
}

// Recap.

const (
	recapDelay     = 3 * time.Minute
	recapMinBlur   = 2 * time.Second
	recapCacheTTL  = 5 * time.Minute // a recap reuses the prompt cache
	recapPrompts   = 3               // prompts before the first recap
	recapPromptsBy = 2               // prompts between recaps
	recapHints     = 3               // recaps that name /config
	recapFailures  = 3               // failed calls before giving up until the next turn
	recapSuffix    = " (turn off recaps in /config)"
	recapSubtype   = "away_summary"
)

type recapState struct {
	lastTurnEnd time.Time
	armed       bool // a blur or a turn end since the last attempt
	running     bool
	failures    int
	shown       int
}

func recapUI(m *Model) *recapState { return feature[recapState](m, "away_summary") }

func (m *Model) recapOn() bool {
	return m.gate(gateSidePurpose) && m.prefs.Bool(prefs.AwaySummary, true) && m.o.Role.CanSubmit()
}

// recapDeadline is when the recap is due: 3 minutes after the last turn
// ended, and at least 2 seconds after the terminal lost focus (zero:
// not armed).
func (m *Model) recapDeadline() time.Time {
	st := recapUI(m)
	if !st.armed || st.running || !m.recapOn() || !m.ti.blurred || st.lastTurnEnd.IsZero() || m.s.ActiveTurn() != nil {
		return time.Time{}
	}
	at := st.lastTurnEnd.Add(recapDelay)
	if b := m.ti.blurAt.Add(recapMinBlur); b.After(at) {
		at = b
	}
	return at
}

// recapFire runs the recap once its deadline has passed.
func (m *Model) recapFire() tea.Cmd {
	st := recapUI(m)
	at := m.recapDeadline()
	if at.IsZero() || m.now.Before(at) {
		return nil
	}
	st.armed = false
	if m.now.Sub(st.lastTurnEnd) > recapCacheTTL*9/10 || st.failures >= recapFailures ||
		m.comp.Value() != "" || !recapDue(m.s) {
		return nil
	}
	st.running = true
	params := map[string]any{"session_id": m.sid(), "query_id": newQueryID(), "purpose": "away_summary"}
	return call(m, "session.side_query", params, func(m *Model, r sideAnswer, err error) tea.Cmd {
		st := recapUI(m)
		st.running = false
		text := strings.TrimSpace(r.Answer)
		if err != nil || text == "" {
			st.failures++
			return nil
		}
		if m.s.ActiveTurn() != nil {
			return nil
		}
		if st.shown < recapHints {
			text += recapSuffix
		}
		st.shown++
		m.addRecap(text)
		return nil
	})
}

// recapDue: enough prompts since the start, or since the last recap.
func recapDue(s *state.Session) bool {
	prompts, since, recapped := 0, 0, false
	for _, it := range s.Items() {
		switch {
		case it.Type == state.ItemUser && s.ItemFromUser(it):
			prompts++
			since++
		case isRecap(it):
			recapped, since = true, 0
		}
	}
	if prompts < recapPrompts {
		return false
	}
	if items := s.Items(); len(items) > 0 && isRecap(items[len(items)-1]) {
		return false
	}
	return !recapped || since >= recapPromptsBy
}

func isRecap(it *state.Item) bool {
	if it.Type != state.ItemSystem {
		return false
	}
	var c struct {
		Subtype string `json:"subtype"`
	}
	return json.Unmarshal(it.Content, &c) == nil && c.Subtype == recapSubtype
}

// addRecap appends the recap line to the conversation (this client's).
func (m *Model) addRecap(text string) {
	var seq int64
	if items := m.s.Items(); len(items) > 0 {
		seq = items[len(items)-1].Seq
	}
	content, _ := json.Marshal(map[string]string{"text": text, "subtype": recapSubtype})
	it := state.Item{ID: "recap-" + newQueryID(), SessionID: m.sid(), Type: state.ItemSystem,
		Content: content, Seq: seq, CreatedAt: m.now}
	m.tr.Sync(m.s, m.s.PutLocalItem(&it))
}

func init() {
	RegisterKeyHook(suggestKeys)
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		switch ev.Type {
		case "turn.started":
			m.clearSuggestion()
			return nil
		case "turn.completed", "turn.failed", "turn.cancelled", "turn.interrupted":
			st := recapUI(m)
			st.lastTurnEnd, st.failures, st.armed = m.now, 0, true
			if ev.Type == "turn.completed" {
				return m.suggestAfterTurn()
			}
			return nil
		}
		return nil
	})
	RegisterUpdateHook(func(m *Model, msg tea.Msg) tea.Cmd {
		if _, ok := msg.(tea.BlurMsg); ok {
			recapUI(m).armed = true
		}
		return nil
	})
	RegisterDeadlineHook(func(m *Model) time.Time { return m.recapDeadline() })
	RegisterFrameHook(func(m *Model) tea.Cmd { return m.recapFire() })
	RegisterSubmitHook(func(m *Model, _ composer.Submission) (tea.Cmd, bool) {
		m.clearSuggestion()
		return nil, false
	})
	RegisterPrefHook(func(m *Model) {
		if !m.prefs.Bool(prefs.PromptSuggest, true) {
			m.clearSuggestion()
		}
	})
}
