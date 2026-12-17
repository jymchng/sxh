package history

import (
	"context"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/events"
)

// The pushed context level (PERF-WIRE-15, docs/protocol/derived-state.md):
// a client that subscribed with {accept: ["context.changed"]} receives
// the session's context level as a context.changed event instead of
// reading session.context after each model call. A model call's usage
// (usage.recorded) or a compaction (session.compacted) marks the level
// stale, and one push follows ContextPushDebounce later, as Claude Code
// refreshes its figures after each model call (owner decision,
// 2026-12-17); marks within the debounce make one push. Nothing is
// worked out while no subscription wants it.

// ContextPushDebounce is how long a stale context level waits before it
// is pushed, so a burst of usage events makes one push. It is the TUI's
// own debounce of the session.context read it replaces.
const ContextPushDebounce = 150 * time.Millisecond

// ContextLevel is the payload of context.changed: the fields of
// session.context (ContextReport) the footer and the context warning
// read, with the same names and values.
type ContextLevel struct {
	SessionID       string `json:"session_id"`
	Provider        string `json:"provider"`
	Model           string `json:"model"`
	ContextWindow   int64  `json:"context_window"`
	EffectiveWindow int64  `json:"effective_window"`
	Threshold       int64  `json:"threshold"`
	AutoCompact     bool   `json:"auto_compact"`
	Enforced        bool   `json:"enforced"`
	CompactDisabled bool   `json:"compact_disabled,omitempty"`
	Level           string `json:"level"`
	PercentLeft     int    `json:"percent_left"`
	WarnAt          int64  `json:"warn_at"`
	BlockingLimit   int64  `json:"blocking_limit"`
	ContextTokens   int64  `json:"context_tokens"`
	LastInputTokens *int64 `json:"last_input_tokens,omitempty"`
}

// LevelOf is the context.changed payload of a context report.
func LevelOf(r *ContextReport) ContextLevel {
	return ContextLevel{
		SessionID: r.SessionID, Provider: r.Provider, Model: r.Model,
		ContextWindow: r.ContextWindow, EffectiveWindow: r.EffectiveWindow, Threshold: r.Threshold,
		AutoCompact: r.AutoCompact, Enforced: r.Enforced, CompactDisabled: r.CompactDisabled,
		Level: r.Level, PercentLeft: r.PercentLeft, WarnAt: r.WarnAt, BlockingLimit: r.BlockingLimit,
		ContextTokens: r.ContextTokens, LastInputTokens: r.LastInputTokens,
	}
}

// contextPusher holds the armed pushes per session.
type contextPusher struct {
	mu     sync.Mutex
	armed  map[string]*time.Timer
	ctx    context.Context
	cancel context.CancelFunc
	closed bool
}

func (m *Module) initContextPush() {
	ctx, cancel := context.WithCancel(context.Background())
	m.push = &contextPusher{armed: map[string]*time.Timer{}, ctx: ctx, cancel: cancel}
	m.svc.OnEvent(event.UsageRecorded, m.contextStale)
	m.svc.OnEvent(event.SessionCompacted, m.contextStale)
}

// contextStale arms the session's push when a subscription wants it.
func (m *Module) contextStale(_ context.Context, env events.Envelope) {
	sid := env.SessionID
	if sid == "" || !m.svc.Events().Wants(sid, event.ContextChanged) {
		return
	}
	p := m.push
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.armed[sid] != nil {
		return
	}
	p.armed[sid] = time.AfterFunc(ContextPushDebounce, func() { m.pushContext(sid) })
}

// pushContext sends the session's context level to the subscriptions
// that want it.
func (m *Module) pushContext(sid string) {
	p := m.push
	p.mu.Lock()
	delete(p.armed, sid)
	closed := p.closed
	p.mu.Unlock()
	ev := m.svc.Events()
	if closed || !ev.Wants(sid, event.ContextChanged) {
		return
	}
	rep, err := m.Context(p.ctx, sid)
	if err != nil {
		return
	}
	ev.Optional(p.ctx, sid, event.ContextChanged, LevelOf(rep))
}

// closeContextPush stops the armed pushes.
func (m *Module) closeContextPush() {
	p := m.push
	if p == nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.closed = true
	for _, t := range p.armed {
		t.Stop()
	}
	p.cancel()
}
