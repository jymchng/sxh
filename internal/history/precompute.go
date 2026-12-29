package history

import (
	"context"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Background compaction summary (precomputeCompactionEnabled, Claude
// Code 2.1.337's precomputed compact). Once the context reaches the
// policy's ArmAt (80% of the effective window, or the trigger when that
// is lower), the daemon writes the summary of the conversation so far in
// the background while the turn goes on. When the context later reaches
// the trigger, the compaction uses that summary instead of waiting for a
// new one: it replaces the range the summary covers, and what came after
// stays verbatim. A summary still being written is awaited; one whose
// range changed since (a rewind, another compaction) or that failed is
// dropped and the compaction summarises as usual. At most one summary is
// held per session.

// precomputed is one background summary.
type precomputed struct {
	from, through int64
	// count and lastID identify the covered range of the view, to check
	// that it is unchanged when the summary is used.
	count  int
	lastID string
	items  []conversation.Item

	turnID       string
	iteration    int
	tokensBefore int64
	estimated    bool
	provider     string
	model        string

	cancel context.CancelFunc
	done   chan struct{}
	// Set before done is closed.
	summary string
	usage   *providers.Usage
	elapsed time.Duration
	err     error
}

// armPrecompute starts the background summary of the session's
// conversation so far, unless one is already held.
func (m *Module) armPrecompute(ctx context.Context, cs *agent.CallState, current int64, calibrated bool) {
	m.mu.Lock()
	if m.closed || !replaceable(m.pre[cs.SessionID]) {
		m.mu.Unlock()
		return
	}
	m.mu.Unlock()
	plan, err := m.thresholdPlan(ctx, cs.SessionID, 3)
	if err != nil || !substantive(plan.items) {
		return
	}
	from, through, items := plan.from, plan.through, plan.items
	if transcriptOmits(m.svc.HistoryMessages(items), 0) {
		// The summary would be written from a transcript that left
		// messages out as too long: it would stand for text it never
		// saw (D349-19). No background summary then.
		return
	}
	bg, cancel := context.WithCancel(context.WithoutCancel(ctx))
	p := &precomputed{
		from: from, through: through, count: len(items), lastID: items[len(items)-1].ID, items: items,
		turnID: cs.TurnID, iteration: cs.Iteration, tokensBefore: current, estimated: !calibrated,
		provider: cs.ProviderName, model: cs.Request.Model, cancel: cancel, done: make(chan struct{}),
	}
	m.mu.Lock()
	old := m.pre[cs.SessionID]
	if m.closed || !replaceable(old) {
		m.mu.Unlock()
		cancel()
		return
	}
	m.pre[cs.SessionID] = p
	m.mu.Unlock()
	if old != nil {
		m.recordDropped(cs.SessionID, old)
	}
	msgs := m.svc.HistoryMessages(items)
	prov := cs.Provider
	go func() {
		defer close(p.done)
		start := time.Now()
		p.summary, p.usage, p.err = Summarize(bg, SummaryRequest{
			Provider: prov, Model: p.model, Messages: msgs, MaxTokens: m.cfg.SummaryMaxTokens,
		})
		p.elapsed = time.Since(start)
	}()
}

// replaceable reports whether a new background summary may start in
// place of the held one: none is held, or the held one failed.
func replaceable(p *precomputed) bool {
	if p == nil {
		return true
	}
	select {
	case <-p.done:
		return p.err != nil || p.summary == ""
	default:
		return false
	}
}

// takePrecompute returns the session's background summary when it is
// ready (awaiting one being written) and still covers an unchanged
// range of the current view; nil otherwise. The summary is no longer
// held either way; one that cannot be used has its usage recorded.
func (m *Module) takePrecompute(ctx context.Context, sessionID string) *precomputed {
	m.mu.Lock()
	p := m.pre[sessionID]
	delete(m.pre, sessionID)
	m.mu.Unlock()
	if p == nil {
		return nil
	}
	select {
	case <-p.done:
	case <-ctx.Done():
		p.cancel()
		<-p.done
		m.recordDropped(sessionID, p)
		return nil
	}
	if p.err != nil || p.summary == "" || !m.rangeUnchanged(ctx, sessionID, p) {
		m.recordDropped(sessionID, p)
		return nil
	}
	return p
}

// dropPrecompute cancels and forgets the session's background summary
// (a compaction or rewind changed what it covers).
func (m *Module) dropPrecompute(sessionID string) {
	m.mu.Lock()
	p := m.pre[sessionID]
	delete(m.pre, sessionID)
	m.mu.Unlock()
	if p == nil {
		return
	}
	p.cancel()
	go func() {
		<-p.done
		m.recordDropped(sessionID, p)
	}()
}

// rangeUnchanged reports whether the view still holds the range a
// background summary covers, item for item.
func (m *Module) rangeUnchanged(ctx context.Context, sessionID string, p *precomputed) bool {
	visible, err := m.hist.VisibleTx(ctx, m.svc.DB().SQL(), sessionID)
	if err != nil {
		return false
	}
	items := Range(View(visible), p.from, p.through)
	if len(items) != p.count || len(items) == 0 || items[len(items)-1].ID != p.lastID {
		return false
	}
	for i := range items {
		if items[i].ID != p.items[i].ID {
			return false
		}
	}
	return true
}

// recordDropped records the usage of a background summary that is not
// used, so that the session's usage counts every call.
func (m *Module) recordDropped(sessionID string, p *precomputed) {
	if p.usage == nil || p.usage.IsZero() || m.svc == nil {
		return
	}
	u := p.usage
	_, _ = m.svc.Events().Commit(context.Background(), sessionID, func(*sqlite.Tx) error { return nil },
		application.NewEvent(event.UsageRecorded, map[string]any{
			"turn_id": p.turnID, "iteration": p.iteration, "provider": p.provider, "model": p.model,
			"input_tokens": u.InputTokens, "output_tokens": u.OutputTokens,
			"cache_read_tokens": u.CacheReadTokens, "cache_write_tokens": u.CacheWriteTokens,
			"duration_ms": p.elapsed.Milliseconds(), "stop_reason": "", "purpose": "compaction",
		}))
}
