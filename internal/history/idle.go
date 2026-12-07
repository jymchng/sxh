package history

import (
	"context"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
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
// (AfterModelCall).
func (m *Module) noteRequest(_ context.Context, cs *agent.CallState, _ *agent.ModelResult) {
	m.mu.Lock()
	m.reqAt[cs.SessionID] = idleNow()
	m.mu.Unlock()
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
	ttl, ok := m.mainCacheTTL(ctx, sess, ms.Provider)
	if !ok || ttl < oneHour {
		return 0, false
	}
	m.mu.Lock()
	cal, calibrated := m.calib[sessionID]
	m.mu.Unlock()
	if !calibrated || cal.real < pol.IdleMin {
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
	}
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

// cacheBreakpointer is implemented by adapters that send explicit
// prompt cache breakpoints (the Anthropic Messages API).
type cacheBreakpointer interface{ CacheBreakpoints() bool }

// mainCacheTTL is the prompt cache lifetime of a session's main
// conversation requests, read as Claude Code 2.1.337 reads it: none
// under DISABLE_PROMPT_CACHING or on a provider without cache
// breakpoints; five minutes under FORCE_PROMPT_CACHING_5M; else
// CLAUDE_CODE_PROMPT_CACHE_TTL, the promptCacheTtl setting, one hour
// under ENABLE_PROMPT_CACHING_1H, five minutes.
func (m *Module) mainCacheTTL(ctx context.Context, sess *session.Session, prov providers.Provider) (time.Duration, bool) {
	if cacheTTLOverride != nil {
		return cacheTTLOverride(prov)
	}
	if w, ok := prov.(*providers.WithFallback); ok {
		prov = w.Primary
	}
	if cb, ok := prov.(cacheBreakpointer); !ok || !cb.CacheBreakpoints() {
		return 0, false
	}
	lookup := m.envLookup(ctx, sess)
	if truthy(lookup, "DISABLE_PROMPT_CACHING") {
		return 0, false
	}
	return cacheTTL(lookup, m.sessionSettings(ctx, sess.ID)), true
}

// cacheTTL resolves the main conversation's cache lifetime from the
// environment and settings.
func cacheTTL(lookup netx.Lookup, snap *settings.Snapshot) time.Duration {
	if truthy(lookup, "FORCE_PROMPT_CACHING_5M") {
		return 5 * time.Minute
	}
	v, _ := lookup("CLAUDE_CODE_PROMPT_CACHE_TTL")
	if v != "5m" && v != "1h" {
		v, _ = snap.String("promptCacheTtl")
	}
	switch v {
	case "1h":
		return oneHour
	case "5m":
		return 5 * time.Minute
	}
	if truthy(lookup, "ENABLE_PROMPT_CACHING_1H") {
		return oneHour
	}
	return 5 * time.Minute
}

// truthy reads a boolean variable as Claude Code does: set and not one
// of "", 0, false, no, off.
func truthy(lookup netx.Lookup, name string) bool {
	v, ok := lookup(name)
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "0", "false", "no", "off":
		return false
	}
	return true
}
