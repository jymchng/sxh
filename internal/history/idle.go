package history

import (
	"context"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// Idle compaction (idleCompaction, Claude Code 2.1.337's idle compact
// timer). A conversation whose prompt cache lives one hour is compacted
// while the session is idle, shortly before that cache expires, so that
// the next message does not pay for writing the whole conversation into
// the cache again. When a turn of an interactive main session ends, the
// daemon arms a timer at 90% of the cache lifetime after the session's
// last model request; when it fires, it compacts the conversation if:
//
//   - automatic compaction and idleCompaction are on;
//   - the session's main conversation caches for one hour (promptCacheTtl
//     "1h", CLAUDE_CODE_PROMPT_CACHE_TTL=1h or ENABLE_PROMPT_CACHING_1H)
//     on a provider that sends cache breakpoints;
//   - the last request held at least max(100000,
//     CLAUDE_CODE_IDLE_COMPACT_MIN_TOKENS or 200000) tokens;
//   - a compaction can free a worthwhile part of them (idleWorthwhile):
//     Claude Code 2.1.353 stopped idle compaction from repeating after
//     every pause, while freeing almost nothing, in sessions with many
//     tools or large instruction files (D353-39);
//   - no request was made since, the session is idle (no turn running or
//     queued) and the timer did not fire more than a minute late (a
//     sleeping machine: the cache has expired by then).
//
// The compaction is a compaction turn (input "/compact") whose
// session.compacted event carries trigger "idle" and Claude Code's
// notice. Claude Code's other idle path, the offer to resume a stale
// session from a summary, is tied to a claude.ai subscription's usage
// limits (it never applies on an API key) and has no counterpart here.

const (
	// idleCacheShare is the share of the cache lifetime after the last
	// request at which the timer fires.
	idleCacheShare = 0.9
	// idleMaxLate: a timer that fires later than this does nothing.
	idleMaxLate = time.Minute
	// metaTrigger is the compaction turn metadata key of the trigger.
	metaTrigger = "compact_trigger"
	// TriggerIdle is the trigger of an idle compaction.
	TriggerIdle = "idle"
)

// IdleNotice is the line Claude Code shows after an idle compaction (its
// " " included).
const IdleNotice = "Compacted while idle, before the prompt cache expired · turn off with \"idleCompaction\": false in settings.json"

// oneHour is the one-hour prompt cache lifetime.
const oneHour = time.Hour

// idleNow and idleAfter are the clock and the timer of idle compaction
// (tests replace them).
var (
	idleNow   = time.Now
	idleAfter = time.AfterFunc
	// cacheTTLOverride, when set, replaces the cache lifetime check
	// (tests: the fake provider sends no cache breakpoints).
	cacheTTLOverride func(prov providers.Provider) (time.Duration, bool)
)

// idleTimer is one armed idle compaction.
type idleTimer struct {
	timer *time.Timer
	// req is the time of the request the timer was armed after.
	req time.Time
}

// noteRequest records the time of a session's latest model request
// (AfterModelCall), and what of that request no compaction can free.
func (m *Module) noteRequest(_ context.Context, cs *agent.CallState, res *agent.ModelResult) {
	m.mu.Lock()
	m.reqAt[cs.SessionID] = idleNow()
	m.mu.Unlock()
	if cs.Request == nil {
		return
	}
	// The system prompt, the tool definitions and the user context (the
	// instruction files) are sent again whatever is summarized.
	fixed := EstimateTextModel(cs.Request.Model, cs.Request.System) + EstimateTools(cs.Request.Tools)
	for _, d := range cs.Dynamic {
		fixed += EstimateTextModel(cs.Request.Model, d)
	}
	var real int64
	if res != nil && res.Usage != nil {
		real = res.Usage.InputTokens + res.Usage.CacheReadTokens + res.Usage.CacheWriteTokens
	}
	idleParts.note(m, cs.SessionID, fixed, real)
}

// idleFreeShare is the share of the idle minimum a compaction must be
// able to free: with less, the next request writes nearly the same
// conversation into the cache anyway and the compaction only costs a
// summary call.
const idleFreeShare = 0.5

// idleWorthwhile reports whether an idle compaction of a conversation
// whose last request held real tokens can free a worthwhile part of
// them. What it cannot free is the larger of fixed (the estimate of the
// request's system prompt, tool definitions and instruction files) and
// floor (the size of the first request after the session's last idle
// compaction: what that compaction left; 0 when there was none). The
// rest must reach idleFreeShare of the idle minimum. A session with few
// tools and small instruction files is not affected: its fixed part is
// far below half the minimum.
//
// Claude Code 2.1.353's own numbers could not be read (the bundle is
// bytecode, and idle compaction does not run without a claude.ai
// session: the 54 minutes were waited out on a fast clock, offline, and
// nothing was compacted). The changelog names the fault: the
// compaction "repeated after every pause, while freeing almost
// nothing, in sessions with many tools or large instruction files".
func idleWorthwhile(real, fixed, floor, min int64) bool {
	if floor > fixed {
		fixed = floor
	}
	return float64(real-fixed) >= float64(min)*idleFreeShare
}

// idlePart is what idle compaction remembers of a session's requests.
type idlePart struct {
	// fixed is the estimate of the last request's fixed part.
	fixed int64
	// floor is the size of the first request after the last idle
	// compaction; pending is set between that compaction's start and
	// that request.
	floor   int64
	pending bool
}

type idlePartKey struct {
	m       *Module
	session string
}

// idlePartStore keeps the idleParts of the sessions of each module.
type idlePartStore struct {
	mu sync.Mutex
	by map[idlePartKey]*idlePart
}

var idleParts = &idlePartStore{by: map[idlePartKey]*idlePart{}}

func (s *idlePartStore) entry(m *Module, sessionID string) *idlePart {
	k := idlePartKey{m, sessionID}
	p := s.by[k]
	if p == nil {
		if len(s.by) > 8192 {
			clear(s.by)
		}
		p = &idlePart{}
		s.by[k] = p
	}
	return p
}

// note records a request's fixed part and, for the first request after
// an idle compaction, its real size.
func (s *idlePartStore) note(m *Module, sessionID string, fixed, real int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p := s.entry(m, sessionID)
	p.fixed = fixed
	if p.pending && real > 0 {
		p.floor, p.pending = real, false
	}
}

// compacted records that an idle compaction of the session started.
func (s *idlePartStore) compacted(m *Module, sessionID string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.entry(m, sessionID).pending = true
}

func (s *idlePartStore) get(m *Module, sessionID string) (fixed, floor int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if p := s.by[idlePartKey{m, sessionID}]; p != nil {
		return p.fixed, p.floor
	}
	return 0, 0
}

// armIdle arms the session's idle compaction when its turn ends.
func (m *Module) armIdle(ctx context.Context, e agent.TurnEnd) {
	m.mu.Lock()
	if t := m.idle[e.SessionID]; t != nil {
		t.timer.Stop()
		delete(m.idle, e.SessionID)
	}
	req, seen := m.reqAt[e.SessionID]
	closed := m.closed
	m.mu.Unlock()
	if !seen || closed {
		return
	}
	ttl, ok := m.idleEligible(ctx, e.SessionID)
	if !ok {
		return
	}
	at := req.Add(time.Duration(float64(ttl) * idleCacheShare))
	sessionID := e.SessionID
	t := &idleTimer{req: req}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed || !m.reqAt[sessionID].Equal(req) {
		return
	}
	t.timer = idleAfter(at.Sub(idleNow()), func() { m.fireIdle(sessionID, t, at) })
	m.idle[sessionID] = t
}

// idleEligible reports whether idle compaction applies to the session
// now, with its cache lifetime.
func (m *Module) idleEligible(ctx context.Context, sessionID string) (time.Duration, bool) {
	sess, err := m.svc.SessionGet(ctx, sessionID)
	if err != nil || session.Kind(sess.Kind) == session.KindSubagent || sess.Metadata[application.MetaInteractive] != "true" {
		return 0, false
	}
	ms, err := m.svc.ModelSettings(ctx, sessionID)
	if err != nil {
		return 0, false
	}
	pol := m.policyFor(ctx, sess, ms.ProviderName, ms.Model)
	if !pol.Idle {
		return 0, false
	}
	ttl, ok := m.mainCacheTTL(ms.Provider, ms.Model, ms.Cache)
	if !ok || ttl < oneHour {
		return 0, false
	}
	m.mu.Lock()
	cal, calibrated := m.calib[sessionID]
	m.mu.Unlock()
	if !calibrated || cal.real < pol.IdleMin {
		return 0, false
	}
	if fixed, floor := idleParts.get(m, sessionID); !idleWorthwhile(cal.real, fixed, floor, pol.IdleMin) {
		return 0, false
	}
	return ttl, true
}

// fireIdle runs an armed idle compaction.
func (m *Module) fireIdle(sessionID string, t *idleTimer, at time.Time) {
	m.mu.Lock()
	if m.idle[sessionID] != t || m.closed {
		m.mu.Unlock()
		return
	}
	delete(m.idle, sessionID)
	newer := !m.reqAt[sessionID].Equal(t.req)
	m.mu.Unlock()
	if newer || idleNow().Sub(at) > idleMaxLate {
		return
	}
	ctx := context.Background()
	if _, ok := m.idleEligible(ctx, sessionID); !ok {
		return
	}
	if _, err := m.compactIdle(ctx, sessionID); err != nil {
		m.svc.Logger().Debug("idle compaction not run", "session", sessionID, "err", err)
		return
	}
	idleParts.compacted(m, sessionID)
}

// compactIdle starts the idle compaction turn of a session (refused
// with ErrSessionBusy while a turn runs or waits).
func (m *Module) compactIdle(ctx context.Context, sessionID string) (*turn.Turn, error) {
	return m.svc.SubmitKindTurn(ctx, application.KindTurnOptions{
		SessionID: sessionID, Kind: KindCompaction, Input: "/compact",
		Meta: map[string]string{metaScope: ScopeAll, metaTrigger: TriggerIdle},
		Check: func(ctx context.Context) error {
			_, _, items, err := m.compactionRange(ctx, sessionID, ScopeAll, "")
			if err != nil {
				return err
			}
			if !substantive(items) {
				return application.NewCodedError(codeConflict, ReasonNothingToCompact, nil)
			}
			return nil
		},
	})
}

// mainCacheTTL is the prompt cache lifetime of a session's main
// conversation requests: none on a provider without cache breakpoints
// or when caching is off; else the lifetime of the requests' prompt
// cache use (cache, resolved as Claude Code 2.1.337 resolves it:
// application.PromptCache, providers.CacheEnv.Resolve).
func (m *Module) mainCacheTTL(prov providers.Provider, model string, cache providers.PromptCache) (time.Duration, bool) {
	if cacheTTLOverride != nil {
		return cacheTTLOverride(prov)
	}
	if !providers.SendsCacheBreakpoints(prov, model) || !cache.On {
		return 0, false
	}
	if cache.TTL == providers.CacheTTL1h {
		return oneHour, true
	}
	return 5 * time.Minute, true
}
