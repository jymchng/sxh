package history

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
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
	if anchor != "" {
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
	item, err := m.summarizeAndCommit(ctx, run.SessionID, run.TurnID, 0, settings.Provider, settings.ProviderName, settings.Model, c, items, nil)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("compacted %d items (seq %d-%d) into %s", len(items), from, through, item.ID), nil
}

// summarizeAndCommit runs the summary model call over items and commits
// the compaction item, message.created, session.compacted and the call's
// usage.recorded (purpose "compaction") in one transaction.
//
// pre, when not nil, is a background summary of exactly items: its text
// and usage are used instead of a new summary call.
func (m *Module) summarizeAndCommit(ctx context.Context, sessionID, turnID string, iteration int, prov providers.Provider, provName, model string, c Compaction, items []conversation.Item, pre *precomputed) (*conversation.Item, error) {
	// PreCompact hooks (EXT-01) run before the summary call and may
	// cancel the compaction; PostCompact hooks run once it is stored.
	trigger := "manual"
	if c.Automatic {
		trigger = "auto"
	}
	hooks := m.svc.CompactionHooks()
	if hooks != nil {
		if blocked, reason := hooks.RunPreCompact(ctx, sessionID, turnID, trigger, c.Instructions); blocked {
			if pre != nil {
				m.recordDropped(sessionID, pre)
			}
			return nil, fmt.Errorf("compaction blocked: %s", reason)
		}
	}
	// A compaction changes what any other background summary covers.
	m.dropPrecompute(sessionID)
	start := time.Now()
	var (
		summary string
		usage   *providers.Usage
		elapsed time.Duration
	)
	if pre != nil {
		summary, usage, elapsed = pre.summary, pre.usage, pre.elapsed
		c.Precomputed = true
		provName, model = pre.provider, pre.model
	} else {
		sreq := SummaryRequest{
			Provider: prov, Model: model, Messages: m.svc.HistoryMessages(items),
			Instructions: c.Instructions, MaxTokens: m.cfg.SummaryMaxTokens,
		}
		if p, err := m.svc.PreviewRequest(ctx, sessionID); err == nil && p.Model == model && startsWith(p.Messages, sreq.Messages) {
			// The range opens the conversation: fork it, as Claude Code's
			// /compact does, so the call reads the conversation's cache
			// (its messages as sent, the user context included).
			fork := sreq
			fork.Messages = p.Messages[:len(sreq.Messages)]
			r := BuildForkSummaryRequest(fork, p.System, p.SystemBlocks, p.Tools, p.Effort, p.Cache)
			sreq.Request = &r
		}
		var err error
		summary, usage, err = Summarize(ctx, sreq)
		if err != nil {
			return nil, err
		}
		elapsed = time.Since(start)
	}
	c.Summary, c.Provider, c.Model = summary, provName, model
	c.ToolsUsed = toolsUsed(items)
	if hs, ok := m.svc.Module("homestore").(interface {
		TranscriptPath(context.Context, string) string
	}); ok {
		c.TranscriptPath = hs.TranscriptPath(ctx, sessionID)
	}
	if after, err := m.svc.ConversationList(ctx, sessionID, c.ThroughSeq, 1); err == nil && len(after) > 0 {
		c.Kept = true
	}
	c.TokensAfter = m.estimateAfter(ctx, sessionID, c)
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
	evs := []application.Event{
		application.NewEvent(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": turnID, "type": string(item.Type)}),
		application.NewEvent(event.SessionCompacted, compacted),
	}
	if usage != nil {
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
	m.mu.Unlock()
	if hooks != nil {
		hooks.RunPostCompact(context.WithoutCancel(ctx), sessionID, turnID, trigger, summary)
	}
	return item, nil
}

// estimateAfter estimates the next request once c is stored.
func (m *Module) estimateAfter(ctx context.Context, sessionID string, c Compaction) int64 {
	p, err := m.svc.PreviewRequest(ctx, sessionID)
	if err != nil {
		return 0
	}
	visible, err := m.hist.VisibleTx(ctx, m.svc.DB().SQL(), sessionID)
	if err != nil {
		return 0
	}
	fakeItem, err := NewCompactionItem(sessionID, "", c)
	if err != nil {
		return 0
	}
	last := int64(0)
	if len(visible) > 0 {
		last = visible[len(visible)-1].Seq
	}
	fakeItem.Seq = last + 1
	view := View(append(visible, *fakeItem))
	return EstimateText(p.System) + EstimateTools(p.Tools) + EstimateMessages(m.svc.HistoryMessages(view))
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
	return EstimateText(req.System) + EstimateTools(req.Tools) + EstimateMessages(req.Messages)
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
	m.mu.Lock()
	m.calib[cs.SessionID] = calibration{real: real, estimate: requestEstimate(cs.Request), turnID: cs.TurnID}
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
	return m.cfg.EffectiveContextWindow(), "default"
}

// ContextWindow returns the model's context window in tokens, for other
// areas that size a budget from it (the instruction bundle).
func (m *Module) ContextWindow(ctx context.Context, provider, model string) int64 {
	w, _ := m.contextWindowFor(ctx, provider, model)
	return w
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
	if !pol.Enabled {
		return nil
	}
	est := requestEstimate(cs.Request)
	current := est
	m.mu.Lock()
	cal, calibrated := m.calib[cs.SessionID]
	last, done := m.autoAt[cs.TurnID]
	m.mu.Unlock()
	if calibrated {
		if v := cal.real + (est - cal.estimate); v > current {
			current = v
		}
	}
	if current < pol.Threshold || pol.Threshold <= 0 || (done && last == cs.Iteration) {
		if pol.ArmAt > 0 && current >= pol.ArmAt && current < pol.Threshold {
			m.armPrecompute(ctx, cs, current, calibrated)
		}
		return nil
	}
	// The system prompt and tool definitions alone crossing the threshold
	// cannot be fixed by compacting the conversation.
	if overhead := EstimateText(cs.Request.System) + EstimateTools(cs.Request.Tools); overhead >= pol.Threshold {
		m.svc.Logger().Debug("auto-compaction skipped: system prompt and tools exceed the threshold",
			"session", cs.SessionID, "overhead", overhead, "threshold", pol.Threshold)
		return nil
	}
	m.mu.Lock()
	m.autoAt[cs.TurnID] = cs.Iteration
	m.mu.Unlock()

	// A background summary written earlier covers its own range;
	// otherwise everything before the running turn, or when that is
	// empty, everything so far (the turn's completed tool rounds
	// included).
	pre := m.takePrecompute(ctx, cs.SessionID)
	var from, through int64
	var items []conversation.Item
	if pre != nil {
		from, through, items = pre.from, pre.through, pre.items
	} else if from, through, items, err = m.autoRange(ctx, cs.SessionID, cs.TurnID); err != nil || !substantive(items) {
		return nil
	}
	ev := m.svc.Events()
	ev.Ephemeral(ctx, cs.SessionID, event.SessionCompacting, map[string]any{
		"session_id": cs.SessionID, "turn_id": cs.TurnID, "automatic": true, "phase": "started",
		"tokens": current, "threshold": pol.Threshold,
	})
	c := Compaction{
		FromSeq: from, ThroughSeq: through, TokensBefore: current, TokensEstimated: !calibrated,
		Automatic: true, Scope: ScopeAll,
	}
	if _, err := m.summarizeAndCommit(ctx, cs.SessionID, cs.TurnID, cs.Iteration, cs.Provider, cs.ProviderName, cs.Request.Model, c, items, pre); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		ev.Ephemeral(ctx, cs.SessionID, event.SessionCompacting, map[string]any{
			"session_id": cs.SessionID, "turn_id": cs.TurnID, "automatic": true, "phase": "failed", "error": err.Error(),
		})
		m.svc.Logger().Warn("auto-compaction failed", "session", cs.SessionID, "turn", cs.TurnID, "err", err)
		return nil
	}
	cs.ReloadHistory = true
	return nil
}

func (m *Module) autoRange(ctx context.Context, sessionID, turnID string) (int64, int64, []conversation.Item, error) {
	db := m.svc.DB().SQL()
	visible, err := m.hist.VisibleTx(ctx, db, sessionID)
	if err != nil || len(visible) == 0 {
		return 0, 0, nil, err
	}
	view := View(visible)
	if first, _, ok, err := m.hist.TurnBoundsTx(ctx, db, sessionID, turnID); err == nil && ok && first > 1 {
		if items := Range(view, 1, first-1); substantive(items) {
			return 1, first - 1, items, nil
		}
	}
	// Nothing before the running turn: compact the turn itself, but only
	// once it has a completed tool round (its prompt alone is never worth
	// a summary).
	latest := visible[len(visible)-1].Seq
	items := Range(view, 1, latest)
	for _, it := range items {
		if it.Type == conversation.ToolResult && it.TurnID == turnID {
			return 1, latest, items, nil
		}
	}
	return 0, 0, nil, nil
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
		if p == nil || p["purpose"] == "compaction" || p["purpose"] == application.UsagePurposeAutoMode {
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
// The first user message of msgs may carry the user context the agent
// loop puts before the history's own blocks (text blocks).
func startsWith(msgs, prefix []providers.Message) bool {
	if len(prefix) == 0 || len(prefix) > len(msgs) {
		return false
	}
	head := append([]providers.Message(nil), msgs[:len(prefix)]...)
	for i, m := range head {
		if m.Role != providers.RoleUser {
			continue
		}
		if extra := len(m.Blocks) - len(prefix[i].Blocks); extra > 0 {
			for _, b := range m.Blocks[:extra] {
				if _, ok := b.(providers.TextBlock); !ok {
					return false
				}
			}
			m.Blocks = m.Blocks[extra:]
			head[i] = m
		}
		break
	}
	return reflect.DeepEqual(head, prefix)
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
