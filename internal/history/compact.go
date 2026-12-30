package history

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/netx"
	"reflect"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/toolnames"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// Compaction turn metadata keys.
const (
	metaScope        = "compact_scope"
	metaAnchor       = "compact_anchor_turn"
	metaInstructions = "compact_instructions"
)

// Compaction error reasons (-32002 coded errors).
const (
	ReasonNothingToCompact = "nothing_to_compact"
	// ReasonCompactDisabled: DISABLE_COMPACT is set.
	ReasonCompactDisabled = "compact_disabled"
)

const codeConflict = -32002

// CompactOptions is one session.compact request.
type CompactOptions struct {
	SessionID      string
	Instructions   string
	IdempotencyKey string
	// At most one of FromTurnID ("summarize from here") and UpToTurnID
	// ("summarize up to here").
	FromTurnID string
	UpToTurnID string
}

// Compact starts a compaction turn. It never queues: a busy session is
// rejected (application.ErrSessionBusy).
func (m *Module) Compact(ctx context.Context, opts CompactOptions) (*turn.Turn, error) {
	if opts.FromTurnID != "" && opts.UpToTurnID != "" {
		return nil, fmt.Errorf("%w: from_turn_id and up_to_turn_id are exclusive", errInvalid)
	}
	scope, anchor := ScopeAll, ""
	switch {
	case opts.FromTurnID != "":
		scope, anchor = ScopeFrom, opts.FromTurnID
	case opts.UpToTurnID != "":
		scope, anchor = ScopeUpTo, opts.UpToTurnID
	}
	if anchor != "" {
		tr, err := m.svc.TurnLookup(ctx, anchor)
		if err != nil || tr.SessionID != opts.SessionID {
			return nil, fmt.Errorf("%w: turn %s is not a turn of session %s", errInvalid, anchor, opts.SessionID)
		}
	}
	if sess, err := m.svc.SessionGet(ctx, opts.SessionID); err == nil {
		if ms, err := m.svc.ModelSettings(ctx, opts.SessionID); err == nil && m.policyFor(ctx, sess, ms.ProviderName, ms.Model).ManualDisabled {
			// DISABLE_COMPACT turns manual compaction off too, as in
			// Claude Code.
			return nil, application.NewCodedError(codeConflict, ReasonCompactDisabled, nil)
		}
	}
	input := "/compact"
	if ins := strings.TrimSpace(opts.Instructions); ins != "" {
		input += " " + ins
	}
	meta := map[string]string{metaScope: scope}
	if anchor != "" {
		meta[metaAnchor] = anchor
	}
	if opts.Instructions != "" {
		meta[metaInstructions] = opts.Instructions
	}
	tr, err := m.svc.SubmitKindTurn(ctx, application.KindTurnOptions{
		SessionID: opts.SessionID, Kind: KindCompaction, Input: input,
		IdempotencyKey: opts.IdempotencyKey, Meta: meta,
		Check: func(ctx context.Context) error {
			_, _, items, err := m.compactionRange(ctx, opts.SessionID, scope, anchor)
			if err != nil {
				return err
			}
			if !substantive(items) {
				return application.NewCodedError(codeConflict, ReasonNothingToCompact, nil)
			}
			return nil
		},
	})
	if err != nil {
		return nil, err
	}
	return tr, nil
}

// errInvalid marks invalid parameters (mapped to -32602 by the routes).
var errInvalid = errors.New("invalid params")

// ErrInvalid reports whether err is an invalid-parameters error of this
// package.
func ErrInvalid(err error) bool { return errors.Is(err, errInvalid) }

// compactionRange resolves the items a compaction of scope replaces: the
// first and last replaced sequence and the replaced entries of the
// current view.
func (m *Module) compactionRange(ctx context.Context, sessionID, scope, anchor string) (from, through int64, rangeItems []conversation.Item, err error) {
	db := m.svc.DB().SQL()
	visible, err := m.hist.VisibleTx(ctx, db, sessionID)
	if err != nil {
		return 0, 0, nil, err
	}
	if len(visible) == 0 {
		return 0, 0, nil, nil
	}
	latest := visible[len(visible)-1].Seq
	from, through = 1, latest
	if anchor == "" {
		// The whole conversation but its last round: Claude Code
		// 2.1.358's /compact summarizes up to the round before the last
		// response and keeps that one after the summary (live,
		// tests/parity/told/auto-compact; 2.1.339 sent every message
		// and kept none). A conversation of one round is summarized
		// whole.
		view := View(visible)
		// A mod that hooks session.compact decides what the transcript
		// becomes: it is handed every message, so none is kept outside
		// its reach.
		if p := keepLast(Rounds(view), 1); len(p.items) > 0 && substantive(p.items) && hasAssistant(p.items) && !m.svc.CompactRewritten(ctx, sessionID) {
			through = p.through
		}
		return from, through, Range(view, from, through), nil
	}
	first, _, ok, err := m.hist.TurnBoundsTx(ctx, db, sessionID, anchor)
	if err != nil {
		return 0, 0, nil, err
	}
	if !ok {
		return 0, 0, nil, fmt.Errorf("%w: turn %s has no visible conversation items", errInvalid, anchor)
	}
	switch scope {
	case ScopeFrom:
		from = first
	case ScopeUpTo:
		through = first - 1
	}
	if through < from {
		return from, through, nil, nil
	}
	return from, through, Range(View(visible), from, through), nil
}

// substantive reports whether a range holds anything but compaction
// summaries (re-summarising a lone summary gains nothing).
func substantive(items []conversation.Item) bool {
	for _, it := range items {
		if it.Type != ItemCompaction {
			return true
		}
	}
	return false
}

// runCompaction is the TurnRunner of compaction turns.
func (m *Module) runCompaction(ctx context.Context, run application.TurnRun) (string, error) {
	settings, err := m.svc.ModelSettings(ctx, run.SessionID)
	if err != nil {
		return "", err
	}
	from, through, items, err := m.compactionRange(ctx, run.SessionID, run.Meta[metaScope], run.Meta[metaAnchor])
	if err != nil {
		return "", err
	}
	if !substantive(items) {
		return "", errors.New("nothing to compact")
	}
	before, estimated := m.contextSize(ctx, run.SessionID)
	c := Compaction{
		FromSeq: from, ThroughSeq: through, TokensBefore: before, TokensEstimated: estimated,
		Scope: run.Meta[metaScope], AnchorTurnID: run.Meta[metaAnchor], Instructions: run.Meta[metaInstructions],
	}
	if run.Meta[metaTrigger] == TriggerIdle {
		c.Automatic, c.Trigger, c.Notice = true, TriggerIdle, IdleNotice
	}
	var seen []conversation.Item
	if c.Scope == ScopeFrom {
		// "Summarize from here" reads the whole conversation (its prefix
		// is the conversation's cache) with the prompt that summarizes
		// only the recent part, as Claude Code's partial compaction.
		if visible, err := m.hist.VisibleTx(ctx, m.svc.DB().SQL(), run.SessionID); err == nil {
			seen = View(visible)
		}
	}
	item, err := m.summarizeAndCommit(ctx, run.SessionID, run.TurnID, 0, settings.Provider, settings.ProviderName, settings.Model, c, items, seen, nil)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("compacted %d items (seq %d-%d) into %s", len(items), from, through, item.ID), nil
}

// summarizeAndCommit runs the summary model call over items and commits
// the compaction item, message.created, session.compacted and the call's
// usage.recorded (purpose "compaction") in one transaction.
//
// seen, when not nil, is what the summary request reads instead of items
// (items, then the rounds kept after them). pre, when not nil, is a
// background summary of exactly items: its text and usage are used
// instead of a new summary call.
func (m *Module) summarizeAndCommit(ctx context.Context, sessionID, turnID string, iteration int, prov providers.Provider, provName, model string, c Compaction, items, seen []conversation.Item, pre *precomputed) (*conversation.Item, error) {
	// The session.compact hooks of mods, then the PreCompact hooks
	// (EXT-01), run before the summary call and may cancel the
	// compaction; a session.compact hook may also hand up what the
	// transcript becomes (application.CompactRewriter). PostCompact
	// hooks run once it is stored.
	trigger := "manual"
	if c.Automatic {
		trigger = "auto"
	}
	hooks := m.svc.CompactionHooks()
	var (
		summary  string
		usage    *providers.Usage
		elapsed  time.Duration
		coreDone bool
	)
	core := func(ctx context.Context, its []conversation.Item, instr string) (string, error) {
		rewritten := !sameItems(its, items)
		if instr != c.Instructions || rewritten {
			// The hooks' instructions or messages change the summary:
			// one made before them does not follow them.
			c.Instructions = instr
			if pre != nil {
				m.recordDropped(sessionID, pre)
				pre = nil
			}
		}
		// A compaction changes what any other background summary covers.
		m.dropPrecompute(sessionID)
		start := time.Now()
		if pre != nil {
			summary, usage, elapsed = pre.summary, pre.usage, pre.elapsed
			c.Precomputed = true
			provName, model = pre.provider, pre.model
		} else {
			sn := seen
			if rewritten {
				sn = nil
			}
			s, u, covered, cut, err := m.summarizeRange(ctx, sessionID, prov, model, c, its, sn)
			if err != nil {
				// A summary request that was answered and cannot be used
				// (no text) was paid for all the same: its usage counts
				// (Claude Code 2.1.358, live: the result's modelUsage
				// after "summarization produced empty response").
				m.recordDropped(sessionID, &precomputed{usage: u, turnID: turnID, iteration: iteration,
					provider: provName, model: model, elapsed: time.Since(start)})
				return "", err
			}
			if !rewritten && len(covered) < len(items) {
				// The summary request read less (it was too long): the
				// compaction replaces what it read.
				items = covered
				c.ThroughSeq = lastSeq(covered)
			}
			summary, usage, elapsed = s, u, time.Since(start)
			c.Truncated = cut
		}
		coreDone = true
		sc := c
		sc.Summary = summary
		return SummaryText(sc), nil
	}
	var replaced []application.CompactMessage
	if rw, ok := hooks.(application.CompactRewriter); ok {
		out, err := rw.RunCompact(ctx, sessionID, turnID, trigger, c.Instructions, items, core)
		if err != nil {
			return nil, err
		}
		if out.Skip != "" {
			if pre != nil {
				m.recordDropped(sessionID, pre)
			}
			return nil, errors.New(out.Skip) // Claude Code's "Compaction blocked by PreCompact hook: …"
		}
		if out.Replaced {
			replaced = out.Messages
			if replaced == nil {
				replaced = []application.CompactMessage{}
			}
		}
	} else {
		instr := c.Instructions
		if hooks != nil {
			var blocked bool
			var reason string
			instr, blocked, reason = hooks.RunPreCompact(ctx, sessionID, turnID, trigger, c.Instructions)
			if blocked {
				if pre != nil {
					m.recordDropped(sessionID, pre)
				}
				return nil, errors.New(reason)
			}
		}
		if _, err := core(ctx, items, instr); err != nil {
			return nil, err
		}
	}
	if replaced != nil {
		// A hook handed up what the transcript becomes (D347-47): the
		// compaction stores it; the summary stands only where the hook
		// kept it.
		if !coreDone {
			m.dropPrecompute(sessionID)
			if pre != nil {
				m.recordDropped(sessionID, pre)
				pre = nil
			}
		}
		keepSummary := false
		for _, cm := range replaced {
			keepSummary = keepSummary || cm.Summary
		}
		if !keepSummary {
			summary = ""
		}
		c.Replaced, c.Messages = true, replaced
	}
	c.Summary, c.Provider, c.Model = summary, provName, model
	c.ToolsUsed = toolsUsed(items)
	// The tools of the messages kept after the summary are named too,
	// and those an earlier summary named (Claude Code 2.1.358, live:
	// "Bash, Read" with Bash called in the kept round, and again after a
	// second /compact that summarized no call).
	var keptReads map[string]bool
	if visible, err := m.hist.VisibleTx(ctx, m.svc.DB().SQL(), sessionID); err == nil {
		var after []conversation.Item
		for _, it := range visible {
			if it.Seq > c.ThroughSeq {
				after = append(after, it)
			}
		}
		c.ToolsUsed = mergeTools(c.ToolsUsed, toolsUsed(after))
		keptReads = filesRead(after)
	}
	for _, it := range items {
		if it.Type == ItemCompaction {
			if e, err := DecodeCompaction(it); err == nil {
				c.ToolsUsed = mergeTools(c.ToolsUsed, e.ToolsUsed)
			}
		}
	}
	c.MemoriesChanged = memoriesChanged(items)
	// A file the kept messages read has no note: its contents are there
	// (Claude Code 2.1.358, live: auto-compact-auto two, a Read in the
	// kept round).
	c.NoteFiles = slices.DeleteFunc(m.noteFiles(sessionID, builtin.RecentFileUses(sessionID)), func(path string) bool { return keptReads[path] })
	if hs, ok := m.svc.Module("homestore").(interface {
		TranscriptPath(context.Context, string) string
	}); ok {
		c.TranscriptPath = hs.TranscriptPath(ctx, sessionID)
	}
	if after, err := m.svc.ConversationList(ctx, sessionID, c.ThroughSeq, 1); err == nil && len(after) > 0 {
		c.Kept = true
	}
	c.TokensAfter, c.PostTokens = m.estimateAfter(ctx, sessionID, c)
	if c.PreTokens == 0 {
		c.PostTokens = 0 // no coarse count before: none after
	}
	item, err := NewCompactionItem(sessionID, turnID, c)
	if err != nil {
		return nil, err
	}
	compacted := map[string]any{
		"session_id": sessionID, "turn_id": turnID, "item_id": item.ID,
		"from_seq": c.FromSeq, "through_seq": c.ThroughSeq,
		"tokens_before": c.TokensBefore, "tokens_after": c.TokensAfter, "tokens_estimated": c.TokensEstimated,
		"automatic": c.Automatic, "scope": c.Scope,
	}
	if c.PreTokens > 0 {
		// Claude Code's own figures (feature "compacted_coarse_tokens").
		compacted["pre_tokens"], compacted["post_tokens"] = c.PreTokens, c.PostTokens
	}
	if c.AnchorTurnID != "" {
		compacted["anchor_turn_id"] = c.AnchorTurnID
	}
	if c.Precomputed {
		compacted["precomputed"] = true
	}

	if c.Trigger != "" {
		compacted["trigger"] = c.Trigger
	}
	if c.Notice != "" {
		compacted["notice"] = c.Notice
	}
	if len(c.MemoriesChanged) > 0 {
		compacted["memories_changed"] = c.MemoriesChanged
	}
	evs := []application.Event{
		application.NewEvent(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": turnID, "type": string(item.Type)}),
		application.NewEvent(event.SessionCompacted, compacted),
	}
	if usage != nil && coreDone {
		evs = append(evs, application.NewEvent(event.UsageRecorded, map[string]any{
			"turn_id": turnID, "item_id": item.ID, "iteration": iteration, "provider": provName, "model": model,
			"input_tokens": usage.InputTokens, "output_tokens": usage.OutputTokens,
			"cache_read_tokens": usage.CacheReadTokens, "cache_write_tokens": usage.CacheWriteTokens, "cache_write_1h_tokens": usage.CacheWrite1hTokens,
			"duration_ms": elapsed.Milliseconds(), "stop_reason": "", "purpose": "compaction",
		}))
	}
	if _, err := m.svc.Events().Commit(ctx, sessionID, func(tx *sqlite.Tx) error {
		return m.svc.Repos().Items.AppendTx(ctx, tx, item)
	}, evs...); err != nil {
		return nil, err
	}
	// The model no longer sees the files it read: Edit and
	// Write need a new read first, as in Claude Code.
	builtin.ForgetFileReads(sessionID)
	// The provider-reported size no longer describes the context.
	m.mu.Lock()
	delete(m.calib, sessionID)
	delete(m.anchors, sessionID)
	delete(m.loads, sessionID)
	delete(m.raiseTold, sessionID)
	m.mu.Unlock()
	if hooks != nil {
		hooks.RunPostCompact(context.WithoutCancel(ctx), sessionID, turnID, trigger, summary)
	}
	return item, nil
}

// sameItems reports whether two item lists are the same items in order.
func sameItems(a, b []conversation.Item) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID {
			return false
		}
	}
	return true
}

// summarizeRange runs the summary request of a compaction of items: a
// fork of the conversation when the items open it (Claude Code's
// reactive-compact fork: the conversation's system prompt, tools and
// messages, the compaction prompt last, nothing written to the cache),
// else a transcript request. seen, when set, is what the request reads
// (a threshold compaction reads the conversation as sent). A summary
// request that is itself too long reads less: the newer half of the
// rounds it reads leaves it, up to summaryAttempts requests in all.
//
// It returns the summary and the items it stands for: items, or the
// first part of them the last request read, and whether that request
// left the starting prompt out (Compaction.truncateStart).
func (m *Module) summarizeRange(ctx context.Context, sessionID string, prov providers.Provider, model string, c Compaction, items, seen []conversation.Item) (string, *providers.Usage, []conversation.Item, bool, error) {
	read := items
	if len(seen) > 0 {
		read = seen
	}
	var lastErr error
	// The first request of an attempt may read more: the whole
	// conversation (compactPlan.first). It is not one of the
	// summaryAttempts (live 2.1.358, probe g7: requests of 11, 9, 5 and
	// 3 messages when each is refused as too long).
	whole := c.first
	var spent *providers.Usage
	if !sameItems(items, read) || len(whole) <= len(read) {
		whole = nil
	}
	for attempt := 0; attempt < summaryAttempts && len(read) > 0; attempt++ {
		reading := read
		if whole != nil {
			reading, attempt = whole, attempt-1
		}
		cut := false
		sreq := SummaryRequest{
			Provider: prov, Model: model, Messages: m.svc.HistoryMessages(reading),
			Instructions: c.Instructions, MaxTokens: m.cfg.SummaryMaxTokens, Scope: c.Scope,
			Auto: c.Automatic, Whole: whole != nil,
		}
		if c.Scope == ScopeFrom {
			sreq.FromText = firstUserText(items)
		}
		if p, err := m.svc.PreviewRequest(ctx, sessionID); err == nil && p.Model == model && startsWith(p.Messages, sreq.Messages, p.UserContext) {
			fork := sreq
			fork.Messages = p.Messages[:len(sreq.Messages)]
			fork.PromptLast = !providers.DescribesSystemTurns(ctx, prov, model)
			if c.truncateStart {
				fork.Messages, cut = truncatedStart(fork.Messages, p.UserContext)
			}
			r := BuildForkSummaryRequest(fork, p.System, p.SystemBlocks, p.Tools, p.Effort, p.Cache)
			m.shapeFork(ctx, sessionID, p.ProviderName, &r)
			// In auto mode the summary request carries the safeguards
			// and the dangerous-tool-use beta of the conversation's
			// calls, without afk-mode (Claude Code 2.1.358, live,
			// parity run autocompact/failed-tui), and its metadata.
			m.svc.ShapeSideRequest(ctx, sessionID, &r)
			sreq.Request = &r
		}
		summary, usage, err := Summarize(ctx, sreq)
		if err == nil {
			return summary, addUsage(spent, usage), items, cut, nil
		}
		lastErr = err
		_, tooLong := providers.PromptTooLong(err)
		if whole != nil && ctx.Err() == nil && (tooLong || errors.Is(err, ErrEmptySummary)) {
			// It was paid for too (live 2.1.358, parity run
			// autocompact/turns: the result's modelUsage).
			whole, spent = nil, addUsage(spent, usage)
			continue
		}
		if !tooLong || ctx.Err() != nil || c.Scope == ScopeFrom {
			return "", addUsage(spent, usage), nil, false, err
		}
		// Read fewer rounds: the newer half of the model's rounds leaves
		// the request (three of five, one of two), whatever the gap the
		// refusal names; what stands before the first response stays,
		// and one round is not cut (Claude Code 2.1.358, live, probes z1
		// to z4 of 2026-12-29: summary requests of 9, 5 and 3 messages
		// for four rounds, of 11, 5 and 3 for five, one for one round).
		rounds := Rounds(read)
		head := 0
		if len(rounds) > 0 && len(rounds[0]) > 0 {
			if _, isResp := responseOf(rounds[0][0]); !isResp {
				head = 1
			}
		}
		n := len(rounds) - head
		if n < 2 {
			break
		}
		read = flatten(rounds[:len(rounds)-(n+1)/2])
		if len(seen) == 0 || len(read) < len(items) {
			// The summary now covers less than the plan: it stands for
			// what it read (the caller replaces items).
			items = read
		}
	}
	if lastErr == nil {
		lastErr = errors.New("nothing to summarize")
	}
	return "", spent, nil, false, lastErr
}

// truncatedForRetry stands for the starting prompt in the summary
// request of a compaction made because a request was refused as too
// long, when one round only came before it: Claude Code 2.1.358 (live,
// probes x2, x1t and kor of 2026-12-30) leaves the prompt and what was
// told with it out, the date excepted.
const truncatedForRetry = "[earlier conversation truncated for compaction retry]"

// truncatedStart replaces what stands before the model's first message
// with that text; the user context (the instruction files) stays. An
// earlier summary is not left out: msgs is returned as it is, and
// false.
func truncatedStart(msgs []providers.Message, userContext []string) ([]providers.Message, bool) {
	var kept, date []providers.ContentBlock
	for i, m := range msgs {
		if m.Role == providers.RoleAssistant {
			if i == 0 {
				return msgs, false
			}
			out := []providers.Message{{Role: providers.RoleUser, Blocks: append(kept, providers.TextBlock{Text: truncatedForRetry})}}
			if len(date) > 0 {
				out = append(out, providers.Message{Role: providers.RoleSystem, Blocks: date})
			}
			return append(out, msgs[i:]...), true
		}
		for _, b := range m.Blocks {
			tb, ok := b.(providers.TextBlock)
			switch {
			case !ok:
			case strings.HasPrefix(tb.Text, summaryPreamble):
				return msgs, false
			case m.Role == providers.RoleUser && slices.Contains(userContext, tb.Text):
				kept = append(kept, tb)
			case m.Role == providers.RoleSystem && strings.HasPrefix(tb.Text, "Today's date is "):
				date = []providers.ContentBlock{tb}
			}
		}
	}
	return msgs, false
}

// shapeFork gives a summary request that forks the conversation what
// the session's own calls carry: betas, speed, thinking display, the
// interactive switch, and the model's effort and thinking (the usage
// module's selection), as Claude Code sends its compaction with the
// conversation's thinking, output_config and context_management.
func (m *Module) shapeFork(ctx context.Context, sessionID, provider string, r *providers.Request) {
	if ms, err := m.svc.ModelSettings(ctx, sessionID); err == nil {
		r.Betas, r.Speed, r.ThinkingDisplay = ms.Betas, ms.Speed, ms.ThinkingDisplay
		r.Interactive, r.Subagent = !ms.Headless, ms.ChildAgent
	}
	r.Compaction = true
	if u, ok := m.svc.Module("usage").(interface {
		ShapeForkRequest(context.Context, string, string, *providers.Request)
	}); ok {
		u.ShapeForkRequest(ctx, sessionID, provider, r)
	}
}

// estimateAfter estimates the conversation once c is stored: Claude
// Code 2.1.351's postTokens (captured), the messages after the
// compaction (the summary and what is announced again after it),
// without the system prompt and the tools.
//
// coarse is the same in Claude Code's coarse count (coarseTokens),
// without the tokens-left reminder of the first request, which is not
// told again: compact_boundary's post_tokens of 2.1.358 (live, probes
// k1 to k4 of 2026-12-29).
func (m *Module) estimateAfter(ctx context.Context, sessionID string, c Compaction) (estimate, coarse int64) {
	visible, err := m.hist.VisibleTx(ctx, m.svc.DB().SQL(), sessionID)
	if err != nil {
		return 0, 0
	}
	fakeItem, err := NewCompactionItem(sessionID, "", c)
	if err != nil {
		return 0, 0
	}
	last := int64(0)
	if len(visible) > 0 {
		last = visible[len(visible)-1].Seq
	}
	fakeItem.Seq = last + 1
	view := View(append(visible, *fakeItem))
	kept := map[int64]bool{}
	for _, it := range view {
		kept[it.Seq] = true
	}
	// The notices the compaction drops are announced again with the
	// next request (sxh builds them then; Claude Code 2.1.351 stores its
	// attachments right after the summary and counts them: the deferred
	// tools, agent and skill listings, the environment and the model;
	// the date comes with the next prompt).
	notices, bytes := map[string]int64{}, map[string]int64{}
	for _, it := range visible {
		if it.Type != conversation.APISystem || kept[it.Seq] {
			continue
		}
		var n struct {
			Kind string `json:"kind"`
			Text string `json:"text"`
		}
		if json.Unmarshal(it.Content, &n) != nil || n.Text == "" || n.Kind == "" {
			continue
		}
		if n.Kind == "date" {
			continue
		}
		notices[n.Kind] = EstimateText(n.Text) // the latest of each kind
		if n.Kind != application.ContextSourceTokensReminder {
			bytes[n.Kind] = (int64(len(n.Text)) + reminderWrap + 2) / 4
		}
	}
	msgs := m.svc.HistoryMessages(view)
	total := EstimateMessages(msgs)
	for _, n := range notices {
		total += n
	}
	var again int64
	for _, n := range bytes {
		again += n
	}
	return total, coarseTokens(msgs) + again
}

// contextSize returns the best figure for the session's current context:
// the last provider-reported input (plus the estimated growth since) when
// the daemon saw one since the last compaction, else the estimate of the
// next request. estimated is false only for the provider-reported base.
func (m *Module) contextSize(ctx context.Context, sessionID string) (tokens int64, estimated bool) {
	p, err := m.svc.PreviewRequest(ctx, sessionID)
	if err != nil {
		return 0, true
	}
	return m.contextSizeOf(sessionID, p)
}

// contextSizeOf is contextSize for a request preview already built.
func (m *Module) contextSizeOf(sessionID string, p *agent.Preview) (tokens int64, estimated bool) {
	est := EstimateText(p.System) + EstimateTools(p.Tools) + EstimateMessages(p.Messages)
	m.mu.Lock()
	cal, ok := m.calib[sessionID]
	m.mu.Unlock()
	if ok && est == cal.estimate {
		return cal.real, false
	}
	if ok {
		if v := cal.real + (est - cal.estimate); v > 0 {
			return v, true
		}
	}
	return est, true
}

func requestEstimate(req *providers.Request) int64 {
	if req == nil {
		return 0
	}
	return EstimateRequest(req)
}

// recordCalibration keeps the real input size of the session's last
// model call together with the estimate of its request.
func (m *Module) recordCalibration(_ context.Context, cs *agent.CallState, res *agent.ModelResult) {
	if res == nil || res.Usage == nil {
		return
	}
	u := res.Usage
	real := u.InputTokens + u.CacheReadTokens + u.CacheWriteTokens
	if real <= 0 {
		return
	}
	m.trackLoad(cs, real)
	// Claude Code's anchor is the whole usage of the last response, its
	// output included (the response is part of the next request); the
	// estimate then covers what came after the response.
	est := requestEstimate(cs.Request)
	if u.OutputTokens > 0 {
		real += u.OutputTokens
		est += EstimateMessages([]providers.Message{res.Message})
	}
	m.mu.Lock()
	m.calib[cs.SessionID] = calibration{real: real, estimate: est, turnID: cs.TurnID}
	a := m.anchors[cs.SessionID]
	a.prev, a.hasPrev = a.last, a.hasLast
	a.last, a.hasLast = responseAnchor{total: real, messages: len(cs.Request.Messages)}, true
	m.anchors[cs.SessionID] = a
	m.mu.Unlock()
}

// catalogModule is the part of the usage module (BE-C) used here; it is
// looked up by name so the areas stay independent.
type catalogModule interface{ Catalog() *providers.Catalog }

// usageModuleName is the registration name of the usage module.
const usageModuleName = "usage"

func (m *Module) catalog() *providers.Catalog {
	if um, ok := m.svc.Module(usageModuleName).(catalogModule); ok {
		return um.Catalog()
	}
	return nil
}

// contextWindowFor returns the model's context window and where it came
// from (provider, config, default).
func (m *Module) contextWindowFor(ctx context.Context, provider, model string) (int64, string) {
	w, src := m.contextWindowBase(ctx, provider, model)
	lookup := netx.LookupFor(ctx)
	// CLAUDE_CODE_MAX_CONTEXT_TOKENS (SXH_MAX_CONTEXT_TOKENS) states the
	// model's real window; CLAUDE_CODE_DISABLE_1M_CONTEXT
	// (SXH_DISABLE_1M_CONTEXT) holds a larger window to 200K, as Claude
	// Code holds its 1M models.
	if v, ok := lookup("CLAUDE_CODE_MAX_CONTEXT_TOKENS"); ok {
		if n, err := strconv.ParseInt(strings.TrimSpace(v), 10, 64); err == nil && n > 0 {
			w, src = n, "env"
		}
	}
	if v, _ := lookup("CLAUDE_CODE_DISABLE_1M_CONTEXT"); w > standardContextWindow {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			w, src = standardContextWindow, "env"
		}
	}
	return w, src
}

// standardContextWindow is the window CLAUDE_CODE_DISABLE_1M_CONTEXT
// keeps.
const standardContextWindow = 200000

func (m *Module) contextWindowBase(ctx context.Context, provider, model string) (int64, string) {
	if w, ok := lookupWindowSource(provider, model); ok {
		return w, "provider"
	}
	// The model catalog of the usage area (configured models, then
	// provider discovery; cached by the catalog).
	if cat := m.catalog(); cat != nil {
		if info, known, _ := cat.Resolve(ctx, provider, model); known && info.ContextWindow > 0 {
			src := "catalog"
			if info.Source == providers.SourceConfig {
				src = "config"
			}
			return int64(info.ContextWindow), src
		}
	}
	if cfg := m.svc.Config(); cfg != nil {
		if pc, ok := cfg.Providers.Registry[provider]; ok {
			if w := configuredWindow(pc, model); w > 0 {
				return w, "config"
			}
		}
	}
	// A Claude model's window as Claude Code knows it.
	if cw, ok := providers.ClaudeContextWindows(model); ok {
		return cw.Window, "model"
	}
	return m.cfg.EffectiveContextWindow(), "default"
}

// ContextWindow returns the model's context window in tokens, for other
// areas that size a budget from it (the instruction bundle).
func (m *Module) ContextWindow(ctx context.Context, provider, model string) int64 {
	w, _ := m.contextWindowFor(ctx, provider, model)
	return w
}

// lastRealInput returns the input size (input + cache read + cache write)
// the provider reported for the session's last model call, skipping
// compaction calls.
func (m *Module) lastRealInput(ctx context.Context, sessionID string) (tokens int64, turnID string, ok bool) {
	rows, err := m.hist.LatestEventsTx(ctx, m.svc.DB().SQL(), sessionID, event.UsageRecorded, 20)
	if err != nil {
		return 0, "", false
	}
	for _, r := range rows {
		p := decodeMap(r.Payload)
		if purpose, _ := p["purpose"].(string); p == nil || purpose != "" {
			// Helper calls (compaction, the auto mode classifier, side
			// queries, the advisor) say nothing of the context's size.
			continue
		}
		n := num(p["input_tokens"]) + num(p["cache_read_tokens"]) + num(p["cache_write_tokens"])
		tid, _ := p["turn_id"].(string)
		return n, tid, true
	}
	return 0, "", false
}

func num(v any) int64 {
	switch x := v.(type) {
	case float64:
		return int64(x)
	case int64:
		return x
	case int:
		return int64(x)
	case string:
		n, _ := strconv.ParseInt(x, 10, 64)
		return n
	}
	return 0
}

// startsWith reports whether msgs opens with prefix (a non-empty one).
// msgs is the conversation as a request sends it: its user messages also
// hold the user context the agent loop adds (context, text blocks), and
// after a compaction the file notes stand where the request puts them,
// not always beside the summary (agent: afterCompaction). Neither counts.
func startsWith(msgs, prefix []providers.Message, context []string) bool {
	if len(prefix) == 0 || len(prefix) > len(msgs) {
		return false
	}
	return reflect.DeepEqual(withoutContext(msgs[:len(prefix)], context), withoutContext(prefix, nil))
}

// fileNoteHead opens a file note of a compaction (MapCompaction).
const fileNoteHead = "<system-reminder>\nNote: the file \""

// withoutContext is msgs without the text blocks of context and without
// the file notes of a compaction, in its user messages.
func withoutContext(msgs []providers.Message, context []string) []providers.Message {
	out := make([]providers.Message, len(msgs))
	for i, m := range msgs {
		out[i] = m
		if m.Role != providers.RoleUser {
			continue
		}
		kept := make([]providers.ContentBlock, 0, len(m.Blocks))
		for _, b := range m.Blocks {
			if tb, ok := b.(providers.TextBlock); ok && (slices.Contains(context, tb.Text) || strings.HasPrefix(tb.Text, fileNoteHead)) {
				continue
			}
			kept = append(kept, b)
		}
		out[i].Blocks = kept
	}
	return out
}

// filesRead are the files the Read calls among items name.
func filesRead(items []conversation.Item) map[string]bool {
	out := map[string]bool{}
	for _, it := range items {
		if it.Type != conversation.ToolCall {
			continue
		}
		var c struct {
			Name      string `json:"name"`
			Arguments struct {
				FilePath string `json:"file_path"`
			} `json:"arguments"`
		}
		if json.Unmarshal(it.Content, &c) == nil && toolnames.Current(c.Name) == "Read" && c.Arguments.FilePath != "" {
			out[c.Arguments.FilePath] = true
		}
	}
	return out
}

// toolsUsed names the tools the items called, sorted and once each.
func toolsUsed(items []conversation.Item) []string {
	seen := map[string]bool{}
	var out []string
	for _, it := range items {
		if it.Type != conversation.ToolCall {
			continue
		}
		var c struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(it.Content, &c) != nil || c.Name == "" || seen[c.Name] {
			continue
		}
		seen[c.Name] = true
		out = append(out, toolnames.Current(c.Name))
	}
	sort.Strings(out)
	return out
}

// memoriesChanged lists the memory files the items wrote: a Write or
// Edit whose result is marked as memory activity (data.memory "write",
// application.DataMemoryActivity), as "saved <path>" or
// "updated <path>", once each in order.
func memoriesChanged(items []conversation.Item) []string {
	type call struct{ name, path string }
	calls := map[string]call{}
	seen := map[string]bool{}
	var out []string
	for _, it := range items {
		switch it.Type {
		case conversation.ToolCall:
			var c struct {
				CallID    string `json:"call_id"`
				Name      string `json:"name"`
				Arguments struct {
					FilePath string `json:"file_path"`
				} `json:"arguments"`
			}
			if json.Unmarshal(it.Content, &c) == nil && c.CallID != "" {
				calls[c.CallID] = call{toolnames.Current(c.Name), c.Arguments.FilePath}
			}
		case conversation.ToolResult:
			var r struct {
				CallID  string `json:"call_id"`
				IsError bool   `json:"is_error"`
				Output  struct {
					Data struct {
						Memory string `json:"memory"`
					} `json:"data"`
				} `json:"output"`
			}
			if json.Unmarshal(it.Content, &r) != nil || r.IsError || r.Output.Data.Memory != "write" {
				continue
			}
			c, ok := calls[r.CallID]
			if !ok || c.path == "" {
				continue
			}
			line := "updated " + c.path
			if c.name == "Write" {
				line = "saved " + c.path
			}
			if !seen[line] {
				seen[line] = true
				out = append(out, line)
			}
		}
	}
	return out
}

// firstUserText is the text of the first user message of items.
func firstUserText(items []conversation.Item) string {
	for _, it := range items {
		if it.Type != conversation.UserMessage {
			continue
		}
		var c struct {
			Text string `json:"text"`
		}
		if json.Unmarshal(it.Content, &c) == nil && c.Text != "" {
			return c.Text
		}
	}
	return ""
}

// mergeTools is a and b, sorted, each name once.
func mergeTools(a, b []string) []string {
	if len(b) == 0 {
		return a
	}
	out := append([]string(nil), a...)
	for _, n := range b {
		if !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}
