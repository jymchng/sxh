package app

import (
	"encoding/json"
	"path"
	"strings"
	"time"
	"unicode/utf16"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/tui/composer"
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
	// example is the `Try "…"` placeholder of a new session; file is the
	// workspace file it names ("" = "<filepath>").
	example string
	file    string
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
		m.clearExample()
		st.text = text
		if m.comp.Placeholder() == "" {
			m.comp.SetPlaceholder(text)
		}
		return nil
	})
}

// The example of a new session's empty prompt: Claude Code's built-in
// plugin cc-plugin-example-prompts (`Try "…"`, picked by a hash of the
// session id).

// exampleOf is the plugin's exampleOf({sessionId, file}).
func exampleOf(sessionID, file string) string {
	var e int32
	for _, c := range utf16.Encode([]rune(sessionID)) {
		e = (e << 5) - e + int32(c)
	}
	if file == "" {
		file = "<filepath>"
	}
	list := []string{
		"fix lint errors", "fix typecheck errors", "how does " + file + " work?", "refactor " + file,
		"how do I log an error?", "edit " + file + " to…", "write a test for " + file,
		"create a util logging.py that…",
	}
	abs := uint32(e)
	if e < 0 {
		abs = uint32(-int64(e))
	}
	return `Try "` + list[int(abs>>8)%len(list)] + `"`
}

// syncExample shows the example while the session is new (no prompt
// yet) and the placeholder is free, and takes it away afterwards.
func (m *Model) syncExample() {
	st := suggestUI(m)
	fresh := m.s.ActiveTurn() == nil && m.o.Role.CanSubmit()
	if fresh {
		for _, it := range m.s.Items() {
			if it.Type == state.ItemUser || it.Type == state.ItemAssistant {
				fresh = false
				break
			}
		}
	}
	if !fresh {
		m.clearExample()
		return
	}
	want := exampleOf(m.sid(), st.file)
	cur := m.comp.Placeholder()
	if cur == "" || (cur == st.example && cur != want) {
		m.comp.SetPlaceholder(want)
		st.example = want
	}
}

// exampleShown reports whether the example is the placeholder.
func (m *Model) exampleShown() bool {
	st := suggestUI(m)
	return st.example != "" && m.comp.Placeholder() == st.example
}

func (m *Model) clearExample() {
	st := suggestUI(m)
	if st.example != "" && m.comp.Placeholder() == st.example {
		m.comp.SetPlaceholder("")
	}
	st.example = ""
}

// exampleFile asks the daemon for a file of the workspace to name.
func (m *Model) exampleFile() tea.Cmd {
	if !m.gate("workspace_files") || m.sid() == "" || m.fileSuggestionCommand() != "" || !m.exampleShown() {
		return nil
	}
	params := map[string]any{"session_id": m.sid(), "query": "", "limit": 20}
	type files struct {
		Files []struct {
			Path string `json:"path"`
			Dir  bool   `json:"dir"`
		} `json:"files"`
	}
	return call(m, "workspace.files", params, func(m *Model, r files, err error) tea.Cmd {
		if err != nil {
			return nil
		}
		for _, f := range r.Files {
			if !f.Dir && f.Path != "" && !strings.HasSuffix(f.Path, "/") {
				suggestUI(m).file = path.Base(f.Path)
				break
			}
		}
		m.syncExample()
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
			m.clearExample()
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
	RegisterSetupHook(func(m *Model) tea.Cmd {
		m.syncExample()
		return m.exampleFile()
	})
	RegisterDeadlineHook(func(m *Model) time.Time { return m.recapDeadline() })
	RegisterFrameHook(func(m *Model) tea.Cmd { return m.recapFire() })
	RegisterSubmitHook(func(m *Model, _ composer.Submission) (tea.Cmd, bool) {
		m.clearSuggestion()
		m.clearExample()
		return nil, false
	})
	RegisterPrefHook(func(m *Model) {
		if !m.promptSuggestionsOn() {
			m.clearSuggestion()
		}
	})
}
