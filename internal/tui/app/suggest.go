package app

import (
	"encoding/json"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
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
// Typing hides it; a new turn drops it. It is off unless the setting or
// CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION turns it on (owner decision
// 2026-12-09, question 17), and skipped as Claude Code skips it
// (suggestSkip).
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
	// unattended counts the completed turns since a key was last
	// pressed (Claude Code's unattendedTurns).
	unattended int
	// last is the usage of the conversation's most recent model call.
	last    state.UsageRecord
	hasLast bool
}

func suggestUI(m *Model) *suggestState { return feature[suggestState](m, "prompt_suggestion") }

// EnvPromptSuggestion is Claude Code's CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION
// (envx reads SXH_ENABLE_PROMPT_SUGGESTION first).
const EnvPromptSuggestion = "CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION"

// envPromptSuggestion reads the variable: set=false when it is unset or
// not a boolean.
func envPromptSuggestion() (on, set bool) {
	switch strings.ToLower(strings.TrimSpace(envx.Get(EnvPromptSuggestion))) {
	case "1", "true", "yes", "on":
		return true, true
	case "0", "false", "no", "off":
		return false, true
	}
	return false, false
}

// promptSuggestionsOn is Claude Code's `promptSuggestionEnabled ??
// gLr()`: the setting when it is set, else the variable, else off
// (Claude Code's gate tengu_chomp_inflection defaults to false).
func (m *Model) promptSuggestionsOn() bool {
	if !m.gate(gateSidePurpose) || !m.o.Role.CanSubmit() {
		return false
	}
	if m.prefs.IsSet(prefs.PromptSuggest) {
		return m.prefs.Bool(prefs.PromptSuggest, false)
	}
	on, set := envPromptSuggestion()
	return set && on
}

// promptSuggestDefault is /config's value of the row when the setting
// is not set: what the variable says, else off.
func promptSuggestDefault() string {
	if on, set := envPromptSuggestion(); set && on {
		return cfgdlg.On
	}
	return cfgdlg.Off
}

// Claude Code's limits of a suggestion (bundle M9i, q, U).
const (
	suggestMinAssistant = 2     // assistant messages before the first one
	suggestColdTokens   = 10000 // uncached tokens of the last call
	suggestUnattended   = 8     // turns without the person
)

// suggestSkip names why no suggestion is asked for after this turn, as
// Claude Code's suppression reasons ("" = ask).
func (m *Model) suggestSkip() string {
	st := suggestUI(m)
	switch {
	case !m.promptSuggestionsOn():
		return "disabled"
	case m.ti.blurred:
		return "unfocused"
	case m.s.ActiveTurn() != nil:
		return "busy"
	}
	assistants := 0
	for _, it := range m.s.Items() {
		if it.Type == state.ItemAssistant {
			assistants++
		}
	}
	if assistants < suggestMinAssistant {
		return "early_conversation"
	}
	switch {
	case len(m.s.PendingApprovals()) > 0:
		return "pending_permission"
	case len(state.PendingInteractions(m.s)) > 0:
		return "elicitation_active"
	case m.s.PermissionMode() == "plan":
		return "plan_mode"
	}
	if st.hasLast {
		// A cold prompt cache makes the suggestion a full-price call.
		fresh := st.last.InputTokens + st.last.OutputTokens
		if fresh > suggestColdTokens || fresh+st.last.CacheWriteTokens > suggestColdTokens {
			return "cache_cold"
		}
	}
	if on, set := envPromptSuggestion(); !(set && on) {
		// Turns that run without the person: after 8, only every power
		// of two asks.
		st.unattended++
		if n := st.unattended; n > suggestUnattended && n&(n-1) != 0 {
			return "not_user_started"
		}
	}
	return ""
}

// suggestAfterTurn asks for a suggestion after a completed turn.
func (m *Model) suggestAfterTurn() tea.Cmd {
	st := suggestUI(m)
	m.clearSuggestion()
	if m.suggestSkip() != "" {
		return nil
	}
	st.seq++
	seq, id := st.seq, newQueryID()
	st.pending = id
	params := map[string]any{"session_id": m.sid(), "query_id": id, "purpose": "prompt_suggestion"}
	if modsOf(m).st.HooksEvent("ui.offer") {
		// Claude Code 2.1.348 (D348-65): ui.offer fires before a prompt
		// suggestion is generated; a mod answering {isShown: false}
		// declines it.
		link, ctx, sid := m.o.Link, m.ctx, m.sid()
		return func() tea.Msg {
			ev, _ := json.Marshal(suggestOffer)
			res, err := daemonlink.ModsSendUIEvent(ctx, link, daemonlink.ModsUIEvent{SessionID: sid, Kind: "offer", Component: "prompt", Event: ev})
			var v struct {
				IsShown *bool `json:"isShown"`
			}
			shown := err != nil || json.Unmarshal(res.Result, &v) != nil || v.IsShown == nil || *v.IsShown
			return suggestOfferMsg{seq: seq, id: id, params: params, shown: shown}
		}
	}
	return m.askSuggestion(seq, params)
}

// suggestOffer is the ui.offer event of a prompt suggestion, raised
// before it is generated: kind "suggestion" (UiOfferInput in Claude
// Code's claude-code.d.ts: "the guess at the person's next prompt, not
// yet generated"), place "prompt" (a matcher on place "toast" hears
// toasts only). The id is Claude Code 2.1.353's own: a mod hooking
// ui.offer in a terminal run with CLAUDE_CODE_ENABLE_PROMPT_SUGGESTION=1
// heard `{"kind":"suggestion","place":"prompt","id":"prompt-suggestion"}`
// after the second, third and fourth turn
// (docs/cc-parity/captures/cc-2.1.353/mods-ui-offer-suggestion).
var suggestOffer = map[string]any{"kind": "suggestion", "place": "prompt", "id": "prompt-suggestion"}

// suggestOfferMsg is the mods' answer to a prompt suggestion's ui.offer.
type suggestOfferMsg struct {
	seq    int
	id     string
	params map[string]any
	shown  bool
}

// suggestOfferAnswered asks for the suggestion unless a mod declined it.
func (m *Model) suggestOfferAnswered(msg suggestOfferMsg) tea.Cmd {
	st := suggestUI(m)
	if st.seq != msg.seq || st.pending != msg.id {
		return nil
	}
	if !msg.shown {
		st.pending = ""
		return nil
	}
	return m.askSuggestion(msg.seq, msg.params)
}

// askSuggestion runs the side query of a prompt suggestion.
func (m *Model) askSuggestion(seq int, params map[string]any) tea.Cmd {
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

// No `Try "…"` example in a new session's empty prompt: Claude Code
// 2.1.339 draws none (its cc-plugin-example-prompts mod is not on by
// default; captured in the harness and live, git repository or not).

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
	// jobEnd: the last turn ended in a background job this client has
	// open while its terminal was out of focus (recapJob): the recap is
	// due at once and after one prompt.
	jobEnd bool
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
	if st.jobEnd {
		at = st.lastTurnEnd
	}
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
	first := recapPrompts
	if st.jobEnd {
		first = 1
	}
	if _, known := recapDueKnown(m.s, first); !known {
		// The prompts that decide are older than the loaded items: read
		// them first (PERF-HIST-06), then decide.
		return m.whenHistory(func(m *Model) tea.Cmd { return m.recapFire() })
	}
	st.armed = false
	if m.now.Sub(st.lastTurnEnd) > recapCacheTTL*9/10 || st.failures >= recapFailures ||
		m.comp.Value() != "" || !recapDue(m.s, first) {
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

// recapOnOpen asks for the recap of a session opened from the agents
// view whose turn ended while no client was attached. Claude Code
// 2.1.358 (live): such a session, opened 20 s after its one turn ended,
// sends the recap request at once and shows `※ recap: OK. (turn off
// recaps in /config)` under the turn; one opened 24 minutes after its
// turn asked nothing (the recap reuses the prompt cache). The rules of
// the recap while away (prompts counted, the terminal out of focus) do
// not apply here. sxh showed no recap.
func (m *Model) recapOnOpen(ended time.Time) tea.Cmd {
	st := recapUI(m)
	if !m.recapOn() || st.running || ended.IsZero() || m.now.Sub(ended) > recapCacheTTL*9/10 ||
		m.s.ActiveTurn() != nil || !recapHasTurn(m.s) {
		return nil
	}
	if items := m.s.Items(); len(items) > 0 && isRecap(items[len(items)-1]) {
		return nil
	}
	st.running = true
	sid := m.sid()
	params := map[string]any{"session_id": sid, "query_id": newQueryID(), "purpose": "away_summary"}
	return call(m, "session.side_query", params, func(m *Model, r sideAnswer, err error) tea.Cmd {
		st := recapUI(m)
		st.running = false
		text := strings.TrimSpace(r.Answer)
		if err != nil || text == "" || m.sid() != sid || m.s.ActiveTurn() != nil {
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
// first is how many prompts the first recap needs (recapPrompts; 1 in
// a background job, recapJob).
func recapDue(s *state.Session, first int) bool {
	due, _ := recapDueKnown(s, first)
	return due
}

// recapJob reports that the session is a background job: a task of the
// agents view or `sxh --bg`. Claude Code 2.1.358 (live, captures
// cc-2.1.358/session-marks: agents-opened-done.txt, bg-opened-done.txt,
// agent-bg-done.txt) follows the turn that ends in an opened job with
// its recap at once, after one prompt, in a terminal that is out of
// focus (a tmux pane no client shows); the next turn has none
// (bg-opened-second-turn.txt: the two prompts between recaps hold). A
// session of the terminal waits three minutes and three prompts, there
// and here. sxh waited as long in a job.
func recapJob(info state.SessionInfo) bool {
	return info.Config["background"] == "true" || info.Metadata["background"] != "" ||
		info.Metadata[state.MetaStartedFrom] == state.StartedFromAgents
}

// recapDueKnown is recapDue and whether the loaded items decide it
// (PERF-HIST-05): with older items not loaded and no recap among the
// loaded ones, enough prompts loaded is enough (the older ones only add
// prompts, or hold the last recap, before all of these); fewer need the
// older items.
func recapDueKnown(s *state.Session, first int) (due, known bool) {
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
	if items := s.Items(); len(items) > 0 && isRecap(items[len(items)-1]) {
		return false, true
	}
	if s.HasOlder() && !recapped {
		if since >= max(first, recapPromptsBy) {
			return true, true
		}
		return false, false
	}
	if prompts < first {
		return false, true
	}
	return !recapped || since >= recapPromptsBy, true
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
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(suggestOfferMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.suggestOfferAnswered(msg.(suggestOfferMsg)) }
		}
		return nil
	})
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		switch ev.Type {
		case "turn.started":
			m.clearSuggestion()
			return nil
		case "usage.recorded":
			var r state.UsageRecord
			if json.Unmarshal(ev.Payload, &r) == nil && r.Purpose == "" {
				st := suggestUI(m)
				st.last, st.hasLast = r, true
			}
			return nil
		case "turn.completed", "turn.failed", "turn.cancelled", "turn.interrupted":
			st := recapUI(m)
			st.lastTurnEnd, st.failures, st.armed = m.now, 0, true
			st.jobEnd = m.ti.blurred && recapJob(m.s.Info())
			if ev.Type == "turn.completed" {
				return m.suggestAfterTurn()
			}
			return nil
		}
		return nil
	})
	RegisterUpdateHook(func(m *Model, msg tea.Msg) tea.Cmd {
		switch msg.(type) {
		case tea.BlurMsg:
			recapUI(m).armed = true
		case tea.KeyPressMsg, tea.PasteMsg:
			suggestUI(m).unattended = 0 // the person is here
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
		if !m.promptSuggestionsOn() {
			m.clearSuggestion()
		}
	})
}
