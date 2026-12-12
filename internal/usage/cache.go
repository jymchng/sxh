package usage

import (
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"sort"
	"time"

	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Prompt-cache accounting (SESS-20). A provider's prompt cache serves the
// part of a request that repeats the previous request: a call whose
// prompt starts with the previous call's prompt should read at least
// that much from the cache. A call that does not is a miss, and the
// daemon names the cause it can see: something in the request prefix
// changed, or the cache entry expired.

// Causes of a prompt-cache miss (dto.CacheMiss.Cause).
const (
	CauseSystem   = "system_prompt_changed"
	CauseTools    = "tools_changed"
	CauseModel    = "model_changed"
	CauseEffort   = "effort_changed"
	CauseMessages = "messages_changed"
	CauseTTL      = "ttl_expired"
	CauseUnknown  = "unknown"
)

// A miss re-processes more than missShare of the cacheable prefix and at
// least missFloor tokens.
const (
	missShare = 0.05
	missFloor = 2000
)

// cacheHintKey carries a CacheHint in the usage.recorded payload from
// the module's commit hook to Service.EnrichEvent, which removes it.
const cacheHintKey = "\x00cache_hint"

// CacheHint is a change of the request prefix since the session's
// previous conversation call.
type CacheHint struct {
	Cause  string
	Detail string
}

// judgeCache decides whether a conversation call was a prompt-cache miss
// or an expected rebuild. at is the call's time, ttl the provider's
// cache lifetime (0 = unknown).
func judgeCache(c Call, cc sqlite.CacheContext, at time.Time, ttl time.Duration) (miss *dto.CacheMiss, rebuild bool) {
	if !cc.HasPrev {
		return nil, false
	}
	if !cc.CacheSeen && c.CacheReadTokens+c.CacheWriteTokens == 0 {
		return nil, false // the provider reports no caching at all
	}
	prompt := c.InputTokens + c.CacheReadTokens + c.CacheWriteTokens
	cacheable := cc.PrevPrompt
	if prompt < cacheable {
		cacheable = prompt
	}
	missed := cacheable - c.CacheReadTokens
	if missed < missFloor || float64(missed) <= missShare*float64(cacheable) {
		return nil, false
	}
	if cc.CompactedSince {
		return nil, true
	}
	m := &dto.CacheMiss{At: at.UTC(), Tokens: missed}
	switch {
	case cc.PrevModel != c.Model || cc.PrevProv != c.Provider:
		m.Cause, m.Detail = CauseModel, cc.PrevModel+" -> "+c.Model
	case c.Hint.Cause != "":
		m.Cause, m.Detail = c.Hint.Cause, c.Hint.Detail
	case cc.PrevEffort != c.Effort:
		m.Cause, m.Detail = CauseEffort, orNone(cc.PrevEffort)+" -> "+orNone(c.Effort)
	case ttl > 0 && at.Sub(cc.PrevAt) > ttl:
		m.Cause, m.Detail = CauseTTL, "idle "+at.Sub(cc.PrevAt).Round(time.Second).String()
	default:
		m.Cause = CauseUnknown
	}
	return m, false
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// PromptCache builds the prompt-cache report of a session's own
// conversation calls (nil before the first one).
func (s *Service) PromptCache(ctx context.Context, sessionID string) (*dto.PromptCache, error) {
	st, err := s.repo.CacheStatsTx(ctx, s.db, sessionID)
	if err != nil {
		return nil, err
	}
	if st.Requests == 0 {
		return nil, nil
	}
	prompt := st.InputTokens + st.CacheReadTokens + st.CacheWriteTokens
	out := &dto.PromptCache{
		Requests: st.Requests, Reported: st.CacheReadTokens+st.CacheWriteTokens > 0,
		InputTokens: prompt, CacheReadTokens: st.CacheReadTokens,
		Misses: st.Misses, ExpectedRebuilds: st.Rebuilds,
	}
	if prompt > 0 {
		out.CachedPercent = math.Round(float64(st.CacheReadTokens)/float64(prompt)*1000) / 10
	}
	last := st.LastAt.UTC()
	out.LastActivityAt = &last
	if st.Misses > 0 {
		out.LastMiss = &dto.CacheMiss{
			At: st.LastMissAt.UTC(), Tokens: st.LastMissTokens, Cause: st.LastMissCause, Detail: st.LastMissDetail,
		}
	}
	if ttl := s.cacheTTL(st.LastProvider); ttl > 0 && out.Reported {
		out.TTLMS = ttl.Milliseconds()
		exp := last.Add(ttl)
		out.ExpiresAt = &exp
		if s.now().Before(exp) {
			out.State = "warm"
		} else {
			out.State = "cold"
			out.RecacheTokens = st.LastPrompt
		}
	}
	return out, nil
}

// ---- request fingerprints (the module's side) ----

// fingerprint summarises the cacheable prefix of one request.
type fingerprint struct {
	system      uint64
	systemChars int
	tools       uint64
	toolNames   []string
	messages    []uint64 // one hash per message
}

func hashString(parts ...string) uint64 {
	h := fnv.New64a()
	for _, p := range parts {
		_, _ = h.Write([]byte(p))
		_, _ = h.Write([]byte{0})
	}
	return h.Sum64()
}

// fingerprintOf hashes a request's system prompt, tool definitions and
// messages.
func fingerprintOf(req *providers.Request) fingerprint {
	fp := fingerprint{system: hashString(req.System), systemChars: len(req.System)}
	th := fnv.New64a()
	for _, t := range req.Tools {
		fp.toolNames = append(fp.toolNames, t.Name)
		_, _ = th.Write([]byte(t.Name))
		_, _ = th.Write([]byte{0})
		_, _ = th.Write([]byte(t.Description))
		_, _ = th.Write([]byte{0})
		_, _ = th.Write(t.InputSchema)
		_, _ = th.Write([]byte{0})
	}
	fp.tools = th.Sum64()
	sort.Strings(fp.toolNames)
	fp.messages = make([]uint64, 0, len(req.Messages))
	for _, m := range req.Messages {
		fp.messages = append(fp.messages, hashString(string(m.Role), fmt.Sprintf("%v", m.Blocks)))
	}
	return fp
}

// diff names what changed in the prefix from prev to cur (zero hint when
// cur extends prev).
func (prev fingerprint) diff(cur fingerprint) CacheHint {
	if prev.system != cur.system {
		return CacheHint{Cause: CauseSystem, Detail: fmt.Sprintf("%+d chars", cur.systemChars-prev.systemChars)}
	}
	if prev.tools != cur.tools {
		added, removed := setDiff(prev.toolNames, cur.toolNames)
		return CacheHint{Cause: CauseTools, Detail: fmt.Sprintf("+%d/-%d", added, removed)}
	}
	if len(cur.messages) < len(prev.messages) {
		return CacheHint{Cause: CauseMessages}
	}
	for i, h := range prev.messages {
		if cur.messages[i] != h {
			return CacheHint{Cause: CauseMessages}
		}
	}
	return CacheHint{}
}

// setDiff counts the names only in b (added) and only in a (removed);
// both are sorted.
func setDiff(a, b []string) (added, removed int) {
	in := map[string]int{}
	for _, n := range a {
		in[n] |= 1
	}
	for _, n := range b {
		in[n] |= 2
	}
	for _, v := range in {
		switch v {
		case 1:
			removed++
		case 2:
			added++
		}
	}
	return added, removed
}
