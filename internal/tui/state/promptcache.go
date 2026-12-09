package state

import "time"

// Prompt-cache state and rate-limit windows (SESS-20, SESS-26): the
// daemon adds prompt_cache and rate_limits to usage.recorded (features
// prompt_cache_state, rate_limits) and to session.usage; the reducer
// keeps the latest of each under ExtPromptCache and ExtRateLimits.

// Extension keys.
const (
	ExtPromptCache = "usage.prompt_cache"
	ExtRateLimits  = "usage.rate_limits"
)

// PromptCache is the daemon's prompt_cache object (Unix seconds).
type PromptCache struct {
	// Model is the model of the response that reported it (the last
	// main-thread response).
	Model               string           `json:"-"`
	Warm                bool             `json:"warm"`
	CachingObserved     bool             `json:"caching_observed"`
	TTL                 string           `json:"ttl"`
	ExpiresAt           *int64           `json:"expires_at"`
	Requests            int64            `json:"requests"`
	Hits                int64            `json:"hits"`
	Misses              int64            `json:"misses"`
	ExpectedRebuilds    int64            `json:"expected_rebuilds"`
	HitRatio            *float64         `json:"hit_ratio"`
	CacheWriteTokens    int64            `json:"cache_write_tokens"`
	MissRecacheTokens   int64            `json:"miss_recache_tokens"`
	LastMissAt          *int64           `json:"last_miss_at"`
	LastMissCause       *MissCause       `json:"last_miss_cause"`
	MissCauses          map[string]int64 `json:"miss_causes"`
	RecacheTokensIfCold *int64           `json:"recache_tokens_if_cold"`
	LastActivityAt      *int64           `json:"last_activity_at"`
}

// MissCause is the diagnosis of the last miss.
type MissCause struct {
	Causes          []string `json:"causes"`
	ToolsAdded      *int64   `json:"tools_added,omitempty"`
	ToolsRemoved    *int64   `json:"tools_removed,omitempty"`
	SystemCharDelta *int64   `json:"system_char_delta,omitempty"`
}

// WarmAt reports whether the cached prefix is still inside its lifetime
// at now (Claude Code's warm, recomputed from expires_at).
//
// Claude Code's Ome: the main thread's cache may still be warm.
func (p *PromptCache) WarmAt(now time.Time) bool {
	return p != nil && p.CachingObserved && p.ExpiresAt != nil && now.Unix() < *p.ExpiresAt
}

// RateLimit is one rate_limits window.
type RateLimit struct {
	Provider       string  `json:"provider"`
	Name           string  `json:"name"`
	Label          string  `json:"label"`
	UsedPercentage float64 `json:"used_percentage"`
	ResetsAt       *int64  `json:"resets_at,omitempty"`
	Limit          int64   `json:"limit,omitempty"`
	Remaining      int64   `json:"remaining,omitempty"`
	Status         string  `json:"status,omitempty"`
	Warning        bool    `json:"warning"`
	ObservedAt     int64   `json:"observed_at"`
}

// SessionPromptCache returns the latest prompt_cache (nil when unknown).
func SessionPromptCache(s *Session) *PromptCache {
	p, _ := s.Ext(ExtPromptCache).(*PromptCache)
	return p
}

// SessionRateLimits returns the windows that have not reset at now.
func SessionRateLimits(s *Session, now time.Time) []RateLimit {
	all, _ := s.Ext(ExtRateLimits).([]RateLimit)
	var out []RateLimit
	for _, l := range all {
		if l.ResetsAt != nil && now.Unix() >= *l.ResetsAt {
			continue
		}
		out = append(out, l)
	}
	return out
}

// ExtCacheAck is the session's output tokens when the user last
// accepted losing the warm cache (Claude Code's
// cacheMissAckedAtOutputTokens; -1 or absent = never).
const ExtCacheAck = "usage.cache_ack"

// OutputTokens is the session's output tokens so far (Claude Code's dT).
func OutputTokens(s *Session) int64 {
	if t := SessionTotals(s); t != nil {
		return t.Output
	}
	return s.Usage().Output
}

// CacheAckedAt returns ExtCacheAck (-1 when never acknowledged).
func CacheAckedAt(s *Session) int64 {
	if v, ok := s.Ext(ExtCacheAck).(int64); ok {
		return v
	}
	return -1
}

// AckCacheMiss records that the user accepted a cache miss now.
func AckCacheMiss(s *Session) { s.SetExt(ExtCacheAck, OutputTokens(s)) }

// CacheMissNeedsConfirm is Claude Code's shared gate of x6s and Uqd: the
// cache may be warm and output was produced since the last
// acknowledgement.
func CacheMissNeedsConfirm(s *Session, now time.Time) bool {
	if !SessionPromptCache(s).WarmAt(now) {
		return false
	}
	out := OutputTokens(s)
	return out != 0 && out != CacheAckedAt(s)
}

func init() {
	Register("usage.recorded", reducePromptCache)
	// A compaction rebuilds the cache anyway: Claude Code acknowledges
	// the miss then.
	Register("session.compacted", func(s *Session, e Event) Change {
		AckCacheMiss(s)
		// The context shrank: what reads the context level (the context
		// warning, the status line) reads it again.
		return Change{Usage: true}
	})
}

func reducePromptCache(s *Session, e Event) Change {
	var p struct {
		Model       string       `json:"model"`
		Purpose     string       `json:"purpose"`
		PromptCache *PromptCache `json:"prompt_cache"`
		RateLimits  []RateLimit  `json:"rate_limits"`
	}
	if err := e.Decode(&p); err != nil {
		return Change{}
	}
	if p.PromptCache != nil {
		p.PromptCache.Model = p.Model
		if p.Purpose != "" {
			// A side call (classifier, compaction): the main thread's
			// last response is still the previous one.
			p.PromptCache.Model = ""
			if old := SessionPromptCache(s); old != nil {
				p.PromptCache.Model = old.Model
			}
		}
		s.SetExt(ExtPromptCache, p.PromptCache)
	}
	if p.RateLimits != nil {
		s.SetExt(ExtRateLimits, p.RateLimits)
	}
	return Change{Usage: true}
}
