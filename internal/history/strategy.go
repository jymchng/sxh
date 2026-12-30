package history

import (
	"context"
	"errors"
	"maps"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// The compaction strategy of Claude Code 2.1.337
// (docs/cc-parity/compaction-strategy.md):
//
//   - before every model call (mid-turn included) the context is
//     measured; at the threshold, when the threshold is enforced, the
//     conversation is compacted: every round but the last is summarized
//     (rounds.go), the last round kept verbatim;
//   - a threshold that is not enforced (the model's window is known and
//     no auto-compact window is configured) waits for the provider to
//     refuse the request as too long: the oldest rounds are then
//     summarized, as many recent rounds kept as the summary request
//     needs to fit, and the request is sent again (reactiveCompact);
//   - three failed automatic compactions in a turn stop the attempts;
//     three compactions in a row each within three model calls of the
//     previous one trip the thrash breaker;
//   - a request at the blocking limit is not sent when no compaction
//     made room: auto-compact is off, or it failed. The blocking limit
//     is measured with Claude Code's coarse count (roughTokens), the
//     threshold with the estimate (currentTokens): live 2.1.358, a
//     failed compaction of a context the estimate puts over the limit
//     and the coarse count under it is followed by the request.

const (
	// maxAutoFailures is Claude Code's G6r: consecutive failed automatic
	// compactions after which a turn stops trying.
	maxAutoFailures = 3
	// rapidRefillCalls and maxRapidRefills are Claude Code's KXs and
	// $io: a compaction within rapidRefillCalls model calls of the
	// previous one is a rapid refill; maxRapidRefills of them in a row
	// trip the breaker.
	rapidRefillCalls = 3
	maxRapidRefills  = 3
	// summaryAttempts bounds the summary requests of one compaction
	// (the first one, then the requests that keep more rounds after the
	// summary request itself was too long).
	summaryAttempts = 3
)

// Claude Code's texts of a request that is not sent (bundle K6, IZd, B4r,
// jad).
const (
	PromptTooLongText = "Prompt is too long"
	// RefillNotice is Claude Code 2.1.347's note after a compaction that
	// came within 3 model calls of the turn's previous one (S347-02;
	// live 2.1.351, in the system message of the next calls).
	RefillNotice  = "The context filled up again within 3 replies of the compaction before this one. If that came from a large file or a long output, read it in parts (with offset and limit, or a search) and keep outputs short. After 3 such refills in a row the turn is stopped."
	thrashingText = "Autocompact is thrashing: the context refilled to the limit within 3 turns of the previous compact, 3 times in a row. A file being read or a tool output is likely too large for the context window. Try reading in smaller chunks, or use /clear to start fresh."
)

// ErrBlockingLimit is the error of a model call that is not made: the
// context is at the blocking limit and no compaction made room
// (errors.Is of a blockedError).
var ErrBlockingLimit = errors.New(PromptTooLongText)

// APIErrorBlockingLimit is the turn's error_api of a request that was
// not sent at the blocking limit (Claude Code's terminal_reason).
const APIErrorBlockingLimit = "blocking_limit"

// CompactionFailedSep joins "Prompt is too long" and why the automatic
// compaction failed.
const CompactionFailedSep = " · automatic compaction failed: "

// blockedError is ErrBlockingLimit with why the compaction that should
// have made room failed ("" when none ran). It ends the turn with
// Claude Code's message, as a failed model call does
// (providers.Described).
type blockedError struct{ failure string }

func (e *blockedError) Error() string {
	if e.failure != "" {
		return PromptTooLongText + CompactionFailedSep + e.failure
	}
	return PromptTooLongText
}

func (e *blockedError) Is(target error) bool { return target == ErrBlockingLimit }

// APIErrorMessage implements providers.Described.
func (e *blockedError) APIErrorMessage() providers.APIErrorMessage {
	return providers.APIErrorMessage{Text: e.Error(), Error: "invalid_request", APIError: APIErrorBlockingLimit}
}

// CompactErrorEmpty is Claude Code's compact_error of a summary request
// answered without text.
const CompactErrorEmpty = "summarization produced empty response"

// compactErrorText is Claude Code's compact_error of a failed automatic
// compaction (live 2.1.358): its own words for a reply without text and
// for a summary request refused as too long, the API error message for
// a failed request.
func compactErrorText(err error) string {
	if errors.Is(err, ErrEmptySummary) {
		return CompactErrorEmpty
	}
	if _, tooLong := providers.PromptTooLong(err); tooLong {
		return CompactErrorExhausted
	}
	if m, ok := providers.DescribeAPIError(err); ok && m.Text != "" {
		return m.Text
	}
	return err.Error()
}

// autoTrack is the automatic compaction state of one turn (Claude
// Code's compactTracking).
type autoTrack struct {
	compacted bool // a compaction ran in this turn
	calls     int  // model calls since that compaction
	failures  int  // consecutive failed compactions
	refills   int  // consecutive rapid refills
}

// trackFor returns the turn's tracking state, counting the call.
func (m *Module) trackFor(turnID string) *autoTrack {
	m.mu.Lock()
	defer m.mu.Unlock()
	t := m.track[turnID]
	if t == nil {
		t = &autoTrack{}
		m.track[turnID] = t
	}
	if t.compacted {
		t.calls++
	}
	return t
}

// currentTokens is the context of the call about to be made: the
// provider-reported size of the session's last call plus the estimated
// growth since, or the estimate of the request when no call was seen.
// What the provider reported is trusted, as Claude Code trusts it (live
// 2.1.358): a count below sxh's own estimate of the request stands.
func (m *Module) currentTokens(cs *agent.CallState) (int64, bool) {
	est := requestEstimate(cs.Request)
	m.mu.Lock()
	cal, ok := m.calib[cs.SessionID]
	m.mu.Unlock()
	if ok {
		if v := cal.real + (est - cal.estimate); v > 0 {
			return v, true
		}
	}
	return est, ok
}

// roughTokens is Claude Code's coarse count of the call about to be
// made, which decides the blocking limit: what the last response's usage
// said, plus one token for four characters of the messages after that
// response; with no response seen, the messages alone (live 2.1.358: a
// 391794-byte result after a usage of 110 is 98081 tokens in
// compact_boundary's pre_tokens, and a context of usage plus characters/4
// over the limit is blocked where one whose estimate alone is over it
// is not).
func (m *Module) roughTokens(cs *agent.CallState) int64 {
	if cs == nil || cs.Request == nil {
		return 0
	}
	m.mu.Lock()
	a := m.anchors[cs.SessionID]
	m.mu.Unlock()
	msgs := cs.Request.Messages
	var used int64
	if a.hasLast && a.last.messages < len(msgs) && msgs[a.last.messages].Role == providers.RoleAssistant {
		// The response itself is in the usage (its output tokens).
		used, msgs = a.last.total, msgs[a.last.messages+1:]
	}
	return used + coarseTokens(msgs)
}

// coarseTokens is Claude Code's coarse count of messages: a token for
// four characters (UTF-16 units, as JavaScript counts: a result of 8000
// "é" is 2000 tokens, not 4000; live, probes nc1 to nc4 of 2026-12-30)
// of each text, call and result, each rounded on its own, a notice
// counted as the <system-reminder> text it is
// (compact_boundary's pre_tokens and post_tokens, live 2.1.358: 159480
// for a usage of 140010, a 77790-character result and the 86-character tokens-left
// reminder after it; 2704 for six texts of 443, 1880, 6552, 846, 167
// and 923 characters).
func coarseTokens(msgs []providers.Message) int64 {
	var n int64
	for _, msg := range msgs {
		for _, b := range msg.Blocks {
			size := messageChars(providers.Message{Role: msg.Role, Blocks: []providers.ContentBlock{b}})
			if tb, ok := b.(providers.TextBlock); ok && tb.Text != "" && msg.Role == providers.RoleSystem {
				size += reminderWrap
			}
			n += (size + 2) / 4
		}
	}
	return n
}

// messageChars is the size in UTF-16 units of a message's texts, calls and results; an
// image counts as its token estimate.
func messageChars(m providers.Message) int64 {
	var n int64
	for _, b := range m.Blocks {
		switch v := b.(type) {
		case providers.TextBlock:
			n += int64(jsLen(v.Text))
		case providers.ToolUseBlock:
			n += int64(jsLen(v.Name) + jsLen(string(v.Input)))
		case providers.ToolResultBlock:
			n += int64(jsLen(v.Content))
			for _, p := range v.Parts {
				if p.Type == "image" {
					n += 4 * imageTokens
				}
			}
		}
	}
	return n
}

// jsLen is the JavaScript length of a string.
func jsLen(s string) int {
	n := 0
	for _, r := range s {
		if n++; r > 0xffff {
			n++
		}
	}
	return n
}

// autoCompact is the BeforeModelCall hook of automatic compaction. It
// also starts the background summary (precompute.go) once the context
// reaches the policy's ArmAt.
func (m *Module) autoCompact(ctx context.Context, cs *agent.CallState) error {
	sess, err := m.svc.SessionGet(ctx, cs.SessionID)
	if err != nil {
		return nil
	}
	pol := m.policyFor(ctx, sess, cs.ProviderName, cs.Request.Model)
	tr := m.trackFor(cs.TurnID)
	current, calibrated := m.currentTokens(cs)
	m.tellRaise(ctx, cs, pol, current)
	blocked := pol.Blocking > 0 && m.roughTokens(cs) >= pol.Blocking
	if !pol.Enabled {
		// Nothing makes room: a request at the blocking limit is not
		// sent (Claude Code: "Context limit reached").
		return blockedIf(blocked, "")
	}
	if pol.ArmAt > 0 && current >= pol.ArmAt && (current < pol.Threshold || !pol.Enforced) {
		m.armPrecompute(ctx, cs, current, calibrated)
	}
	if !pol.Enforced {
		// Claude Code 2.1.337 sends the request and compacts when the
		// provider refuses it (reactiveCompact).
		return nil
	}
	m.mu.Lock()
	last, done := m.autoAt[cs.TurnID]
	m.mu.Unlock()
	if current < pol.Threshold || pol.Threshold <= 0 || (done && last == cs.Iteration) {
		return nil
	}
	// The system prompt and tool definitions alone crossing the threshold
	// cannot be fixed by compacting the conversation; Claude Code logs it
	// (nKs) and compacts all the same.
	if overhead := EstimateText(cs.Request.System) + EstimateTools(cs.Request.Tools); overhead >= pol.Threshold {
		m.svc.Logger().Debug("auto-compaction cannot help: system prompt and tools exceed the threshold",
			"session", cs.SessionID, "overhead", overhead, "threshold", pol.Threshold)
	}
	if tr.failures >= maxAutoFailures {
		return blockedIf(blocked, "")
	}
	refills := 0
	if tr.compacted && tr.calls < rapidRefillCalls {
		refills = tr.refills + 1
	}
	if refills >= maxRapidRefills {
		m.svc.Logger().Warn("auto-compaction: rapid-refill breaker tripped", "session", cs.SessionID, "turn", cs.TurnID)
		if blocked {
			return errors.New(thrashingText)
		}
		return nil
	}
	m.mu.Lock()
	m.autoAt[cs.TurnID] = cs.Iteration
	m.mu.Unlock()

	// A background summary written earlier covers its own range;
	// otherwise every round but the last.
	pre := m.takePrecompute(ctx, cs.SessionID)
	var plan compactPlan
	if pre != nil {
		plan = compactPlan{from: pre.from, through: pre.through, items: pre.items}
	} else {
		plan, err = m.thresholdPlan(ctx, cs.SessionID, cs.Iteration)
		if err == nil && refills > 0 {
			// The context filled up again within three model calls of
			// the last compaction: everything is summarized and nothing
			// kept (Claude Code 2.1.358, live, probes p1, c1 and e1 of
			// 2026-12-30: "round ladder exhausted, last resort (keeping
			// 0 trailing messages", one and two calls after a
			// compaction, not three; the next request is the summary
			// with the notice of the refill).
			plan, err = m.wholePlan(ctx, cs.SessionID)
		}
		if err == nil && !substantive(plan.items) && blocked {
			// At the blocking limit with one round only, everything is
			// summarized, the round included (live 2.1.358: a usage
			// over the limit after the first response; the request
			// that follows is the summary alone).
			plan, err = m.wholePlan(ctx, cs.SessionID)
		}
		if err != nil {
			return blockedIf(blocked, "")
		}
		if !substantive(plan.items) {
			// One round is too little to summarize: Claude Code 2.1.358
			// says so (compact_error too_few_groups, live) and counts
			// it as a failed compaction.
			tr.failures++
			reactiveFailed(ctx, m.svc.Events(), cs, CompactErrorTooFewGroups, false, tr.failures)
			return blockedIf(blocked, CompactErrorTooFewGroups)
		}
	}
	ev := m.svc.Events()
	ev.Ephemeral(ctx, cs.SessionID, event.SessionCompacting, map[string]any{
		"session_id": cs.SessionID, "turn_id": cs.TurnID, "automatic": true, "phase": "started",
		"tokens": current, "threshold": pol.Threshold, "after_call_id": lastResult(cs),
	})
	c := Compaction{
		FromSeq: plan.from, ThroughSeq: plan.through, TokensBefore: current, TokensEstimated: !calibrated, PreTokens: m.roughTokens(cs),
		Automatic: true, Scope: ScopeAll,
		NoResume: cs.Iteration <= 1, Refill: refills > 0,
		first: plan.first,
	}
	if _, err := m.summarizeAndCommit(ctx, cs.SessionID, cs.TurnID, cs.Iteration, cs.Provider, cs.ProviderName, cs.Request.Model, c, plan.items, plan.seen, pre); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		tr.failures++
		// Claude Code 2.1.358 (live): the failure is told, with its own
		// words for it, and the request is sent all the same unless the
		// context is at the blocking limit.
		code := compactErrorText(err)
		compactionFailed(ctx, ev, cs, map[string]any{
			"session_id": cs.SessionID, "turn_id": cs.TurnID, "automatic": true, "phase": "failed", "error": err.Error(),
			"error_code": code, "failures": tr.failures,
		})
		m.svc.Logger().Warn("auto-compaction failed", "session", cs.SessionID, "turn", cs.TurnID, "err", err)
		return blockedIf(blocked, code)
	}
	tr.compacted, tr.calls, tr.failures, tr.refills = true, 0, 0, refills
	cs.ReloadHistory = true
	return nil
}

// lastResult is the id of the call whose result ends the request, ""
// when it ends otherwise. The compaction's live events name it: they
// are not ordered against the stored ones, and a client that writes
// lines in order waits for that result (docs/protocol.md,
// session.compacting).
func lastResult(cs *agent.CallState) string {
	if cs == nil || cs.Request == nil || cs.Iteration <= 1 {
		return "" // the turn has no result yet
	}
	for i := len(cs.Request.Messages) - 1; i >= 0; i-- {
		m := cs.Request.Messages[i]
		for j := len(m.Blocks) - 1; j >= 0; j-- {
			if b, ok := m.Blocks[j].(providers.ToolResultBlock); ok {
				return b.CallID
			}
		}
		if m.Role == providers.RoleAssistant {
			break
		}
	}
	return ""
}

// blockedIf is the error of a call at the blocking limit that no
// compaction made room for (nil below the limit); failure is Claude
// Code's word for why the compaction failed.
func blockedIf(blocked bool, failure string) error {
	if !blocked {
		return nil
	}
	return &blockedError{failure: failure}
}

// wholePlan plans a compaction of every round, the last included. A
// prompt that waits for its answer is not summarized: it follows the
// summary.
func (m *Module) wholePlan(ctx context.Context, sessionID string) (compactPlan, error) {
	rounds, err := m.viewRounds(ctx, sessionID)
	if err != nil {
		return compactPlan{}, err
	}
	return answeredPlan(rounds), nil
}

func answeredPlan(rounds [][]conversation.Item) compactPlan {
	all := flatten(rounds)
	if done := answered(all); userPrompts(all[len(done):]) > 0 {
		all = done
	}
	if len(all) == 0 {
		return compactPlan{}
	}
	return compactPlan{from: 1, through: lastSeq(all), items: all}
}

// answered is the conversation as it stood when the last answer or tool
// result came: without the new prompt and what came with it.
func answered(all []conversation.Item) []conversation.Item {
	for i := len(all) - 1; i >= 0; i-- {
		switch all[i].Type {
		case conversation.AssistantMessage, conversation.ToolCall, conversation.ToolResult, conversation.Reasoning:
			return all[:i+1]
		}
	}
	return nil
}

// compactPlan is what one compaction replaces: the first and last
// replaced sequence and the replaced view entries; seen, when set, is
// what the summary request reads instead of items (a threshold
// compaction reads the conversation as sent, the kept round included).
//
// first, when set, is what the first summary request reads: the whole
// conversation, the kept round included (thresholdPlan).
type compactPlan struct {
	from, through int64
	items, seen   []conversation.Item
	first         []conversation.Item
}

// viewRounds returns the session's current view in rounds.
func (m *Module) viewRounds(ctx context.Context, sessionID string) ([][]conversation.Item, error) {
	visible, err := m.hist.VisibleTx(ctx, m.svc.DB().SQL(), sessionID)
	if err != nil {
		return nil, err
	}
	return Rounds(View(visible)), nil
}

// hasAssistant reports whether a range holds anything the model wrote
// (text, a tool call or reasoning).
func hasAssistant(items []conversation.Item) bool {
	for _, it := range items {
		switch it.Type {
		case conversation.AssistantMessage, conversation.ToolCall, conversation.Reasoning:
			return true
		}
	}
	return false
}

// worthSummarizing reports whether head, the range a compaction would
// summarize, holds something the model wrote. A range without it (a
// lone starting prompt) is still summarized when a new prompt follows
// the last response: the compaction is then made between two turns,
// not in the middle of the work the prompt started.
func worthSummarizing(head []conversation.Item, rounds [][]conversation.Item) bool {
	// A prompt in the kept round changes nothing (Claude Code 2.1.358,
	// live, probe g3 of 2026-12-30: a first turn of one answer and a
	// second prompt, "no assistant messages in summarize set, bailing").
	return hasAssistant(head) || len(rounds) == 0
}

// keepLast plans a compaction of every round but the last keep ones.
func keepLast(rounds [][]conversation.Item, keep int) compactPlan {
	if keep < 1 {
		keep = 1
	}
	if len(rounds)-keep < 1 {
		return compactPlan{}
	}
	head := flatten(rounds[:len(rounds)-keep])
	return compactPlan{from: 1, through: lastSeq(rounds[len(rounds)-keep-1]), items: head}
}

// thresholdPlan is the plan of a compaction at the threshold: the rounds
// before the last are replaced, and the summary request reads them
// only. Claude Code 2.1.358 writes the summary without the round it
// keeps (live, tests/parity/told/auto-compact-auto: the request ends at
// the round before, and the summary says "The summary was written
// without seeing them"); up to 2.1.354 it read the conversation as sent.
//
// Before a turn's first and second model call the first summary request
// reads the whole conversation as it stood when the last answer or tool
// result came, the round it keeps included and the new prompt not: when
// that request brings no summary, the request without the kept round
// follows, and the two are one attempt (live 2.1.358, probes a1 to a8,
// g3, g4, g7 and p1 of 2026-12-30: requests of 7 and 5 messages when a
// prompt is sent, of 9 and 7 after the turn's first tool round, of 9
// alone after its second; with one round only, no request).
func (m *Module) thresholdPlan(ctx context.Context, sessionID string, iteration int) (compactPlan, error) {
	rounds, err := m.viewRounds(ctx, sessionID)
	if err != nil {
		return compactPlan{}, err
	}
	p := keepLast(rounds, 1)
	if iteration <= 2 && hasAssistant(p.items) {
		if all := answered(flatten(rounds)); len(all) > len(p.items) {
			p.first = all
		}
	}
	if !worthSummarizing(p.items, rounds) {
		// Only the starting prompt (a subagent's very large one, say)
		// would be summarized: Claude Code 2.1.351 does not compact
		// then ("no assistant messages in summarize set, bailing";
		// D349-19, docs/cc-parity/captures/cc-2.1.351/
		// subagent-large-prompt), and the prompt goes whole with the
		// next request too.
		return compactPlan{}, nil
	}
	return p, nil
}

// reactiveCompact is the OnPromptTooLong hook: the provider refused the
// request as too long; the oldest rounds are summarized, keeping the
// newest rounds whose size covers the gap and the summary prompt (the
// summary request forks the conversation and must fit), as Claude Code's
// reactive compaction does (bundle W6r, W4o, aNt).
func (m *Module) reactiveCompact(ctx context.Context, cs *agent.CallState, tl providers.TooLong, cause error) bool {
	sess, err := m.svc.SessionGet(ctx, cs.SessionID)
	if err != nil {
		return false
	}
	view := m.tooLongView(ctx, cs.SessionID)
	// The refusal counts against a very long user message, which the
	// later requests then send cut (D352-21).
	m.noteTooLongMessage(ctx, view)
	pol := m.policyFor(ctx, sess, cs.ProviderName, cs.Request.Model)
	if !pol.Enabled {
		return false
	}
	ev := m.svc.Events()
	rounds := Rounds(view)
	var plan compactPlan
	truncate := false
	switch prompts := userPrompts(view); {
	case len(rounds) >= 2:
		plan = m.reactivePlan(cs, rounds, tl)
		if !hasAssistant(plan.items) {
			// One round behind the kept one, the starting prompt alone:
			// the round goes too and only the new prompt, if there is
			// one, stays (Claude Code 2.1.358, live, probes x2, x2h and
			// x1t of 2026-12-30: "round ladder exhausted, last resort";
			// the threshold gives up here instead, thresholdPlan).
			plan, truncate = answeredPlan(rounds), true
		}
	case prompts <= 1:
		// A single exchange cannot be compacted (Claude Code 2.1.353's
		// own error text for it, by how much of the request the
		// conversation is).
		cs.TooLongSingleExchange = view != nil
		cs.ConversationTokens = EstimateMessages(cs.Request.Messages)
		return false
	case prompts == 2:
		// Two prompts and no answer: Claude Code tries to compact and
		// fails with too_few_groups; the turn ends "Prompt is too long"
		// (2.1.353, capture cc-2.1.353/long-message).
		reactiveFailed(ctx, ev, cs, CompactErrorTooFewGroups, true, 0)
		return false
	default:
		// More prompts and no answer: all but the last are summarized.
		plan = lastPromptPlan(view)
	}
	pre := m.takePrecompute(ctx, cs.SessionID)
	if pre != nil && pre.through <= plan.through {
		// A background summary ready now covers the oldest rounds: it is
		// used, what follows it kept.
		plan, truncate = compactPlan{from: pre.from, through: pre.through, items: pre.items}, false
	} else if pre != nil {
		m.recordDropped(cs.SessionID, pre)
		pre = nil
	}
	if !substantive(plan.items) {
		return false
	}
	ev.Ephemeral(ctx, cs.SessionID, event.SessionCompacting, map[string]any{
		"session_id": cs.SessionID, "turn_id": cs.TurnID, "automatic": true, "phase": "started",
		"tokens": tl.Actual, "reactive": true,
	})
	c := Compaction{
		FromSeq: plan.from, ThroughSeq: plan.through, TokensBefore: tl.Actual, TokensEstimated: tl.Actual == 0, PreTokens: m.roughTokens(cs),
		Automatic: true, Scope: ScopeAll, Trigger: TriggerReactive, NoResume: cs.Iteration <= 1, truncateStart: truncate,
	}
	if c.TokensBefore == 0 {
		c.TokensBefore, _ = m.currentTokens(cs)
	}
	if _, err := m.summarizeAndCommit(ctx, cs.SessionID, cs.TurnID, cs.Iteration, cs.Provider, cs.ProviderName, cs.Request.Model, c, plan.items, nil, pre); err != nil {
		if ctx.Err() == nil {
			code := compactErrorText(err)
			p := map[string]any{
				"session_id": cs.SessionID, "turn_id": cs.TurnID, "automatic": true, "phase": "failed", "error": err.Error(),
				"error_code": code, "reactive": true,
			}
			if code != CompactErrorExhausted {
				// The turn's error says why no room was made (Claude Code
				// 2.1.358, live, probes rf2 and rf3 of 2026-12-30); a
				// summary request refused as too long adds nothing (rf4).
				cs.TooLongFailure = PromptTooLongText + CompactionFailedSep + code
			}
			compactionFailed(ctx, ev, cs, p)
			m.svc.Logger().Warn("reactive compaction failed", "session", cs.SessionID, "turn", cs.TurnID, "err", err, "cause", cause)
		}
		return false
	}
	tr := m.trackFor(cs.TurnID)
	tr.compacted, tr.calls, tr.failures = true, 0, 0
	return true
}

// reactiveFailed reports a reactive compaction that could not start:
// the started and failed phases of session.compacting, the failed one
// with Claude Code's error code (code).
func reactiveFailed(ctx context.Context, ev *application.EventService, cs *agent.CallState, code string, reactive bool, failures int) {
	base := func(phase string) map[string]any {
		p := map[string]any{"session_id": cs.SessionID, "turn_id": cs.TurnID, "automatic": true, "phase": phase,
			"after_call_id": lastResult(cs)}
		if reactive {
			p["reactive"] = true
		}
		return p
	}
	ev.Ephemeral(ctx, cs.SessionID, event.SessionCompacting, base("started"))
	failed := base("failed")
	failed["error"], failed["error_code"] = code, code
	if failures > 0 {
		failed["failures"] = failures
	}
	compactionFailed(ctx, ev, cs, failed)
}

// compactionFailed tells that an automatic compaction failed: stored
// (session.compaction_failed), which has its place among the turn's
// items, and live for the clients that show the state of the moment;
// "stored" there says that the first came too.
func compactionFailed(ctx context.Context, ev *application.EventService, cs *agent.CallState, p map[string]any) {
	if ev.Durable(ctx, cs.SessionID, event.SessionCompactionFailed, p) == nil {
		p = maps.Clone(p)
		p["stored"] = true
	}
	ev.Ephemeral(ctx, cs.SessionID, event.SessionCompacting, p)
}

// TriggerReactive is the trigger of a compaction made because the
// provider refused a request as too long.
const TriggerReactive = "reactive"

// reactivePlan sizes a reactive compaction: the rounds' estimates are
// scaled to the provider's count of the refused request; the newest
// rounds whose size covers the gap plus the summary prompt (less the
// last round, kept anyway) stay; the older ones are summarized.
func (m *Module) reactivePlan(cs *agent.CallState, rounds [][]conversation.Item, tl providers.TooLong) compactPlan {
	n := len(rounds)
	sizes := make([]int64, n)
	var sum int64
	for i, r := range rounds {
		sizes[i] = EstimateMessages(m.svc.HistoryMessages(r))
		sum += sizes[i]
	}
	keep := 1
	if gap := tl.Gap(); gap > 0 && n > 3 {
		scale := 1.0
		if sum > 0 {
			sys := EstimateText(cs.Request.System) + EstimateTools(cs.Request.Tools)
			if s := float64(tl.Actual-sys) / float64(sum); s > 1 {
				scale = s
			}
		}
		need := int64(float64(gap)/scale) + EstimateText(summaryGuide("")) - sizes[n-1]
		if need > 0 {
			keep = 1 + keepFor(sizes, n-1, need)
		}
	}
	return keepLast(rounds, keep)
}

// NoticeRapidRefill is the kind of the rapid refill notice.
const NoticeRapidRefill = "rapid_refill"

// rapidRefillNotice gives RefillNotice once after a compaction marked
// Refill (its state is the compaction's id).
func (m *Module) rapidRefillNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	if info.SessionID == "" {
		return "", announced, nil
	}
	comps, err := m.hist.VisibleOfTypesTx(ctx, m.svc.DB().SQL(), info.SessionID, 0, string(ItemCompaction))
	if err != nil || len(comps) == 0 {
		return "", announced, nil
	}
	cview := View(comps)
	if len(cview) == 0 || cview[len(cview)-1].ID == announced {
		return "", announced, nil
	}
	latest := cview[len(cview)-1]
	if c, err := DecodeCompaction(latest); err != nil || !c.Refill {
		return "", latest.ID, nil
	}
	return RefillNotice, latest.ID, nil
}
