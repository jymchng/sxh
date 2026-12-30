package application

import (
	"context"
	"encoding/json"
	"strconv"
	"sync"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// The total tokens reminder (totalTokensReminder, Claude Code 2.1.337's
// total_tokens_reminder attachment). In every mode but "off" the model
// sees how many tokens it has left, as
//
//	<total_tokens>N tokens left</total_tokens>
//
// at the end of the system prompt, in the system message after each
// batch of tool results, and (totalTokensReminderAfterUserTurn, on by
// default) in the mid-conversation system message of each regular user
// prompt. N is:
//
//   - "infinite": the word Infinite;
//   - "fixed": 5000000;
//   - "countdown": the model's context window minus the context of the
//     last model call (input, cache and output tokens); the full window
//     in the system prompt;
//   - "padded-countdown": totalTokensReminderBudget (15000000) minus the
//     context used since the countdown was anchored: at each regular
//     user prompt when totalTokensReminderAfterUserTurn is on (so it
//     counts one task), else at the start of the session; the context
//     compaction removed still counts, and the figure never goes up
//     between anchors. The system prompt shows the full budget.
//
// The reminders after tool results are stored as api_system items (with
// source "total_tokens_reminder"; context items before 2026-12-20), the
// prompts' ones as notices of that kind,
// so the conversation keeps them where they were sent. The mode resolution is
// settings.(*Snapshot).TotalTokensReminder.

// TokenReminderModuleName is the name of the total tokens reminder
// module.
const TokenReminderModuleName = "token_reminder"

// ContextSourceTokensReminder is the context item source of a total
// tokens reminder.
const ContextSourceTokensReminder = "total_tokens_reminder"

// tokensReminderFixed is the "fixed" mode's figure.
const tokensReminderFixed = 5000000

func init() {
	RegisterModule(TokenReminderModuleName, func() Module { return &tokenReminderModule{} })
}

type tokenReminderModule struct {
	s *Services

	mu sync.Mutex
	// budgets are the padded countdowns per session.
	budgets map[string]*taskBudget
	// last is the context of each session's last model call.
	last map[string]int64
	// pending is the reminder of a turn's user prompt, per session, that
	// the turn's system message carries (notice).
	pending map[string]string
	// told is the call each session's last reminder after tool results
	// was made for: a call made again (after a compaction the provider's
	// refusal asked for) gets no second one (Claude Code 2.1.358, live,
	// probes x1t and rf8 of 2026-12-30).
	told map[string]toldCall
}

// toldCall names a model call of a turn.
type toldCall struct {
	turn      string
	iteration int
}

// taskBudget is a padded countdown (Claude Code's task budget tracker):
// rolled is the context compactions removed, base the cumulative size
// the countdown was anchored at, used the highest figure shown.
type taskBudget struct {
	rolled, base, used int64
}

func (m *tokenReminderModule) Name() string { return TokenReminderModuleName }

func (m *tokenReminderModule) Init(s *Services) error {
	m.s = s
	m.budgets = map[string]*taskBudget{}
	m.last = map[string]int64{}
	m.pending = map[string]string{}
	m.told = map[string]toldCall{}
	s.AddHooks(&agent.Hooks{
		Sections:            []agent.Section{{Kind: "system", Build: m.section}},
		Notices:             []agent.Notice{{Kind: ContextSourceTokensReminder, Order: agent.NoticeOrderTotalTokens, Build: m.notice}},
		AtToolRoundBoundary: []agent.RoundBoundaryHook{m.boundary},
		AfterModelCall:      []func(context.Context, *agent.CallState, *agent.ModelResult){m.afterModel},
	})
	s.Events().RegisterCommitHook(event.SessionCompacted, m.compacted)
	return nil
}

func (m *tokenReminderModule) Recover(context.Context) error { return nil }
func (m *tokenReminderModule) Close(context.Context) error   { return nil }

// TokensReminderText is the reminder line of a mode with remaining
// tokens left (Claude Code's I4o).
func TokensReminderText(mode string, remaining int64) string {
	n := ""
	switch mode {
	case settings.ReminderInfinite:
		n = "Infinite"
	case settings.ReminderFixed:
		n = strconv.Itoa(tokensReminderFixed)
	default:
		if remaining < 0 {
			remaining = 0
		}
		n = strconv.FormatInt(remaining, 10)
	}
	return "<total_tokens>" + n + " tokens left</total_tokens>"
}

// reminderOf resolves the reminder of a session's calls to model.
func (m *tokenReminderModule) reminderOf(ctx context.Context, sess *session.Session, model string) settings.TokensReminder {
	lookup := netx.Aliased(nil)
	if e := m.s.SessionNetEnv(ctx, sess); e != nil && e.Lookup() != nil {
		lookup = e.Lookup()
	}
	var snap *settings.Snapshot
	if sm := m.s.settingsMod(); sm != nil {
		snap = sm.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath)
	}
	return snap.TotalTokensReminder(lookup, model)
}

// window is the context window of a model (0 = unknown).
func (m *tokenReminderModule) window(ctx context.Context, provider, model string) int64 {
	if cw, ok := m.s.Module("history").(contextWindower); ok {
		return cw.ContextWindow(ctx, provider, model)
	}
	return 0
}

// section is the reminder at the end of the system prompt.
func (m *tokenReminderModule) section(ctx context.Context, info agent.TurnInfo) (string, error) {
	sess, err := m.s.SessionGet(ctx, info.SessionID)
	if err != nil {
		return "", nil
	}
	r := m.reminderOf(ctx, sess, info.Model)
	switch r.Mode {
	case settings.ReminderOff:
		return "", nil
	case settings.ReminderPaddedCountdown:
		return TokensReminderText(r.Mode, r.Budget), nil
	}
	return TokensReminderText(r.Mode, m.window(ctx, info.ProviderName, info.Model)), nil
}

// afterModel keeps the context of the session's last model call.
func (m *tokenReminderModule) afterModel(_ context.Context, cs *agent.CallState, res *agent.ModelResult) {
	if res == nil || res.Usage == nil || res.Usage.IsZero() {
		return
	}
	u := res.Usage
	m.mu.Lock()
	m.last[cs.SessionID] = u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens + u.OutputTokens
	m.mu.Unlock()
}

// lastContext is the context of the session's last model call: kept in
// memory, else read from its last usage.recorded event (0 when none).
func (m *tokenReminderModule) lastContext(ctx context.Context, sessionID string) int64 {
	m.mu.Lock()
	n, ok := m.last[sessionID]
	m.mu.Unlock()
	if ok {
		return n
	}
	rows, err := sqlite.HistoryRepo{}.LatestEventsTx(ctx, m.s.DB().SQL(), sessionID, event.UsageRecorded, 20)
	if err != nil {
		return 0
	}
	for _, r := range rows {
		var p map[string]any
		if json.Unmarshal(r.Payload, &p) != nil || p["purpose"] != nil {
			continue
		}
		return numOf(p["input_tokens"]) + numOf(p["cache_read_tokens"]) + numOf(p["cache_write_tokens"]) + numOf(p["output_tokens"])
	}
	return 0
}

// compacted rolls the context a compaction removed into the session's
// padded countdowns (Claude Code's rollOverContext): the context of the
// last model call, without what came after it (Claude Code 2.1.358,
// live, probes f1 to f4 of 2026-12-30: 15000000 less 168010 before a
// compaction, less 168120 after it and a call of 110). The event's own
// size stands for it when no call was seen.
func (m *tokenReminderModule) compacted(_ context.Context, _ sqlite.Runner, sessionID string, payload map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	before, seen := m.last[sessionID]
	if !seen {
		before = numOf(payload["tokens_before"])
	}
	if b := m.budgets[sessionID]; b != nil && before > 0 {
		b.rolled += before
	}
	delete(m.last, sessionID)
	return nil
}

// remaining is the padded countdown's figure for a context of z tokens;
// reanchor starts the countdown again from the full budget.
func (m *tokenReminderModule) remaining(sessionID string, z, budget int64, reanchor bool) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	b := m.budgets[sessionID]
	if b == nil {
		b = &taskBudget{}
		m.budgets[sessionID] = b
	}
	if reanchor {
		b.base, b.used = b.rolled+z, 0
	}
	used := b.rolled + z - b.base
	if used > b.used {
		b.used = used
	}
	return budget - b.used
}

// boundary adds the reminder after the turn's user prompt (iteration 1,
// a regular prompt, totalTokensReminderAfterUserTurn on) and after each
// batch of tool results (later iterations). The prompt's reminder goes
// in the turn's mid-conversation system message, after the skills and
// before the date, as Claude Code 2.1.339 folds it (parity harness
// model/haiku, 2026-12-10): boundary leaves it for notice.
func (m *tokenReminderModule) boundary(ctx context.Context, cs *agent.CallState) ([]providers.Message, error) {
	sess, err := m.s.SessionGet(ctx, cs.SessionID)
	if err != nil {
		return nil, nil
	}
	if m.s.attachmentsDisabled(ctx, cs.SessionID) {
		// Claude Code builds no total tokens reminder under
		// CLAUDE_CODE_DISABLE_ATTACHMENTS or in simple mode
		// (attachments_gate.go).
		return nil, nil
	}
	r := m.reminderOf(ctx, sess, cs.Model)
	if r.Mode == settings.ReminderOff {
		return nil, nil
	}
	userTurn := false
	if cs.Iteration == 1 {
		if !r.AfterUserTurn || !m.regularPrompt(ctx, cs.TurnID) {
			return nil, nil
		}
		userTurn = true
	} else {
		m.mu.Lock()
		call := toldCall{cs.TurnID, cs.Iteration}
		again := m.told[cs.SessionID] == call
		m.told[cs.SessionID] = call
		m.mu.Unlock()
		if again {
			return nil, nil
		}
	}
	var left int64
	switch r.Mode {
	case settings.ReminderCountdown:
		left = m.window(ctx, cs.ProviderName, cs.Model) - m.lastContext(ctx, cs.SessionID)
	case settings.ReminderPaddedCountdown:
		left = m.remaining(cs.SessionID, m.lastContext(ctx, cs.SessionID), r.Budget, userTurn)
	}
	if userTurn {
		m.mu.Lock()
		m.pending[cs.SessionID] = TokensReminderText(r.Mode, left)
		m.mu.Unlock()
		return nil, nil
	}
	// Claude Code 2.1.351 sends it in the system message that follows
	// the tool results (live, 2026-12-20:
	// docs/cc-parity/captures/cc-2.1.351/close351/after-tool-results.txt);
	// a model without such messages gets it as a <system-reminder> in
	// the last result (providers.LegacyReminders). Stored as an
	// api_system item, so a reloaded history has it in the same place.
	text := TokensReminderText(r.Mode, left)
	raw, err := json.Marshal(map[string]any{"text": text, "source": ContextSourceTokensReminder})
	if err != nil {
		return nil, err
	}
	item, err := conversation.New(cs.SessionID, cs.TurnID, conversation.APISystem, raw)
	if err != nil {
		return nil, err
	}
	if _, err := m.s.events.Commit(ctx, cs.SessionID, func(tx *sqlTx) error {
		return m.s.repos.Items.AppendTx(ctx, tx, item)
	}, evm(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": cs.TurnID, "type": string(item.Type)})); err != nil {
		return nil, err
	}
	return []providers.Message{{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}}}}, nil
}

// notice is the reminder of the turn's user prompt, in the turn's
// system message (boundary).
func (m *tokenReminderModule) notice(_ context.Context, info agent.TurnInfo, _ string) (string, string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	text := m.pending[info.SessionID]
	delete(m.pending, info.SessionID)
	return text, "", nil
}

// regularPrompt reports whether a turn is an ordinary turn started by
// the user's prompt (not a command, a notice or a scheduled prompt).
func (m *tokenReminderModule) regularPrompt(ctx context.Context, turnID string) bool {
	tr, err := m.s.TurnLookup(ctx, turnID)
	if err != nil || tr.Kind() != turn.KindAgent {
		return false
	}
	src := tr.Metadata[turn.MetaSource]
	return src == "" || src == SourceUser
}

// systemReminder wraps a reminder line in <system-reminder> tags, as
// Claude Code wraps its total_tokens_reminder attachment.
func systemReminder(line string) string {
	return "<system-reminder>\n" + line + "\n</system-reminder>"
}

func numOf(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case json.Number: // the payload an append hook gets
		n, _ := x.Int64()
		return n
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	}
	return 0
}
