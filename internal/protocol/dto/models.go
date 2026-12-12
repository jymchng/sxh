package dto

import "time"

// DTOs of the models/effort/usage area (docs/protocol/models.md).

// ModelRef names a model of a provider.
type ModelRef struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
}

// ModelPricing is a price list in USD per million tokens.
type ModelPricing struct {
	InputPerMTok      float64 `json:"input_per_mtok"`
	OutputPerMTok     float64 `json:"output_per_mtok"`
	CacheReadPerMTok  float64 `json:"cache_read_per_mtok"`
	CacheWritePerMTok float64 `json:"cache_write_per_mtok"`
	// Multiplier scales the cost computed from the rates (a contracted
	// rate). Omitted when it is 1.
	Multiplier float64 `json:"multiplier,omitempty"`
}

// Model is one entry of model.list. Unknown figures are omitted.
type Model struct {
	Provider         string   `json:"provider"`
	Model            string   `json:"model"`
	Display          string   `json:"display,omitempty"`
	ContextWindow    int      `json:"context_window,omitempty"`
	MaxOutput        int      `json:"max_output,omitempty"`
	SupportsEffort   bool     `json:"supports_effort"`
	SupportsThinking bool     `json:"supports_thinking"`
	EffortLevels     []string `json:"effort_levels,omitempty"`
	Aliases          []string `json:"aliases,omitempty"`
	// Priced is true when a price list is configured (cost is reported).
	Priced  bool          `json:"priced"`
	Pricing *ModelPricing `json:"pricing,omitempty"`
	// Source is config, discovery or default.
	Source string `json:"source,omitempty"`
	// Default marks the provider's default model.
	Default bool `json:"default,omitempty"`
}

// ModelProvider describes one configured provider in model.list.
type ModelProvider struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	DefaultModel string `json:"default_model"`
	// Authoritative is true when the provider's model list is complete
	// (configured or discovered): session.configure then rejects names
	// that are not listed. False means any model name is accepted.
	Authoritative bool `json:"authoritative"`
	// FallbackModel is used when the provider stays overloaded.
	FallbackModel *ModelRef `json:"fallback_model,omitempty"`
	// BaseURL is the endpoint the provider's calls go to (credentials
	// and query removed). Omitted for providers without one (fake).
	BaseURL string `json:"base_url,omitempty"`
	// PromptCacheTTLMS is the provider's prompt-cache lifetime when it
	// is known (configured, or the default of the provider type).
	PromptCacheTTLMS int64 `json:"prompt_cache_ttl_ms,omitempty"`
}

// ModelListResult is the result of model.list.
type ModelListResult struct {
	Default      ModelRef        `json:"default"`
	Models       []Model         `json:"models"`
	Providers    []ModelProvider `json:"providers"`
	EffortLevels []string        `json:"effort_levels"`
	// Session is present when session_id was given: the provider, model
	// and effort the session's next model call uses.
	Session *SessionModel `json:"session,omitempty"`
}

// SessionModel is a session's effective model selection.
type SessionModel struct {
	Provider string `json:"provider"`
	// Model is the canonical model id (aliases resolved).
	Model string `json:"model"`
	// Configured is the session's raw model setting when it differs
	// from Model (an alias), else empty.
	Configured string `json:"configured,omitempty"`
	// Effort is the configured effort ("" = provider default).
	Effort string `json:"effort,omitempty"`
	// EffortApplies is false when the model takes no effort setting
	// (the configured effort is then not sent).
	EffortApplies bool `json:"effort_applies"`
	// ContextWindow and MaxOutput describe the selected model when
	// known.
	ContextWindow int `json:"context_window,omitempty"`
	MaxOutput     int `json:"max_output,omitempty"`
	// Priced is true when the selected model has a price list.
	Priced bool `json:"priced"`
}

// UsageTotals aggregates model usage. The four token figures are
// disjoint: the prompt size of a call is input + cache_read +
// cache_write. cost_micro_usd is present only when at least one request
// was priced; priced is true when every request was.
type UsageTotals struct {
	Input            int64  `json:"input"`
	Output           int64  `json:"output"`
	CacheRead        int64  `json:"cache_read"`
	CacheWrite       int64  `json:"cache_write"`
	CostMicroUSD     *int64 `json:"cost_micro_usd,omitempty"`
	Priced           bool   `json:"priced"`
	UnpricedRequests int64  `json:"unpriced_requests,omitempty"`
	APIMS            int64  `json:"api_ms"`
	Requests         int64  `json:"requests"`
}

// ModelUsage is one (provider, model) aggregate.
type ModelUsage struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	// CostBasis says where the row's cost comes from: "configured"
	// (every request priced from the configured price list), "unpriced"
	// (no request priced: cost_micro_usd is absent) or "partial" (the
	// price list was added or removed part-way: cost covers the priced
	// requests only).
	CostBasis string `json:"cost_basis"`
	// Multiplier is the price multiplier configured for the model today
	// when it is not 1 (the recorded cost already includes the
	// multiplier that applied at call time).
	Multiplier float64 `json:"multiplier,omitempty"`
	UsageTotals
}

// Cost bases of a ModelUsage row.
const (
	CostBasisConfigured = "configured"
	CostBasisUnpriced   = "unpriced"
	CostBasisPartial    = "partial"
)

// PromptCache reports how the session's conversation calls used the
// provider's prompt cache (side queries, compaction and title calls and
// child sessions are excluded). Every figure comes from provider usage
// reports.
type PromptCache struct {
	// Requests is the number of conversation calls.
	Requests int64 `json:"requests"`
	// Reported is false when no call reported cache reads or writes
	// ("no prompt caching reported by the provider").
	Reported bool `json:"reported"`
	// InputTokens is the prompt size summed over the calls (uncached +
	// cache read + cache write); CacheReadTokens the part served from
	// the cache. CachedPercent = CacheReadTokens / InputTokens * 100.
	InputTokens     int64   `json:"input_tokens"`
	CacheReadTokens int64   `json:"cache_read_tokens"`
	CachedPercent   float64 `json:"cached_percent"`
	// Misses counts calls that re-processed more than 5% and at least
	// 2,000 prompt tokens an earlier call had cached, not explained by
	// a compaction. LastMiss describes the latest.
	Misses   int64      `json:"misses"`
	LastMiss *CacheMiss `json:"last_miss,omitempty"`
	// ExpectedRebuilds counts calls that rebuilt the cache after a
	// compaction.
	ExpectedRebuilds int64 `json:"expected_rebuilds"`
	// LastActivityAt is the time of the latest conversation call.
	LastActivityAt *time.Time `json:"last_activity_at,omitempty"`
	// TTLMS, State ("warm" or "cold") and ExpiresAt are present only
	// when the provider's cache lifetime is known and caching was
	// reported. RecacheTokens is the prompt size the next call writes
	// again when the cache is cold.
	TTLMS         int64      `json:"ttl_ms,omitempty"`
	State         string     `json:"state,omitempty"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	RecacheTokens int64      `json:"recache_tokens,omitempty"`
}

// CacheMiss is one prompt-cache miss.
type CacheMiss struct {
	At time.Time `json:"at"`
	// Tokens is the number of prompt tokens processed again.
	Tokens int64 `json:"tokens"`
	// Cause is system_prompt_changed, tools_changed, model_changed,
	// effort_changed, messages_changed, ttl_expired or unknown. Detail
	// adds what is known ("+120 chars", "+2/-1").
	Cause  string `json:"cause"`
	Detail string `json:"detail,omitempty"`
}

// ProviderLimit is one rate limit a provider reported in its response
// headers (the latest value). Fields the provider did not report are
// omitted; a limit is dropped once its reset time has passed.
type ProviderLimit struct {
	Provider string `json:"provider"`
	// Limit is requests, tokens, input_tokens or output_tokens.
	Limit          string     `json:"limit"`
	Max            *int64     `json:"max,omitempty"`
	Remaining      *int64     `json:"remaining,omitempty"`
	UsedPercentage *float64   `json:"used_percentage,omitempty"`
	ResetsAt       *time.Time `json:"resets_at,omitempty"`
	ObservedAt     time.Time  `json:"observed_at"`
}

// TurnUsage is one turn's aggregate.
type TurnUsage struct {
	TurnID    string    `json:"turn_id"`
	SessionID string    `json:"session_id"`
	At        time.Time `json:"at"`
	UsageTotals
}

// SessionUsageResult is the result of session.usage.
type SessionUsageResult struct {
	SessionID string       `json:"session_id"`
	Totals    UsageTotals  `json:"totals"`
	ByModel   []ModelUsage `json:"by_model"`
	ByTurn    []TurnUsage  `json:"by_turn"`
	// WallMS is the sum of turn wall times; APIMS the time spent waiting
	// on model calls.
	WallMS int64 `json:"wall_ms"`
	APIMS  int64 `json:"api_ms"`
	// LinesAdded/LinesRemoved are present only when at least one file
	// edit with derivable line counts was recorded. LinesPartial marks
	// that further writes happened whose counts are unknown.
	LinesAdded   *int64 `json:"lines_added,omitempty"`
	LinesRemoved *int64 `json:"lines_removed,omitempty"`
	LinesPartial bool   `json:"lines_partial,omitempty"`
	// IncludeChildren echoes the request; Children lists the child
	// sessions (subagents) whose usage is rolled into the figures.
	IncludeChildren bool     `json:"include_children"`
	Children        []string `json:"children,omitempty"`
	// PromptCache describes the session's own conversation calls;
	// absent before the first one.
	PromptCache *PromptCache `json:"prompt_cache,omitempty"`
	// Limits holds the provider-reported rate limits of the providers
	// this session used; absent when none reported any.
	Limits []ProviderLimit `json:"limits,omitempty"`
}

// RuntimeUsageResult is the result of runtime.usage.
type RuntimeUsageResult struct {
	Since    *time.Time   `json:"since,omitempty"`
	Totals   UsageTotals  `json:"totals"`
	ByModel  []ModelUsage `json:"by_model"`
	Sessions int64        `json:"sessions"`
	// Limits holds the provider-reported rate limits of every provider;
	// absent when none reported any.
	Limits []ProviderLimit `json:"limits,omitempty"`
}

// StatsTokens is a four-way token total.
type StatsTokens struct {
	Input      int64 `json:"input"`
	Output     int64 `json:"output"`
	CacheRead  int64 `json:"cache_read"`
	CacheWrite int64 `json:"cache_write"`
	// Total is the sum of the four.
	Total int64 `json:"total"`
}

// StatsModel is one model's share of a period.
type StatsModel struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	StatsTokens
	Requests int64 `json:"requests"`
	// Share is the model's part of the period's total tokens (0..1).
	Share float64 `json:"share"`
}

// StatsDay is one calendar day with activity (days without any are not
// listed).
type StatsDay struct {
	// Date is YYYY-MM-DD in the requested time zone.
	Date string `json:"date"`
	StatsTokens
	Requests int64 `json:"requests"`
	Sessions int64 `json:"sessions"`
	// ByModel splits the day's tokens per model.
	ByModel []StatsModel `json:"by_model"`
}

// StatsSession names the longest session of the period.
type StatsSession struct {
	SessionID string `json:"session_id"`
	Name      string `json:"name,omitempty"`
	// DurationMS is the summed wall time of the session's turns.
	DurationMS int64 `json:"duration_ms"`
}

// RuntimeStatsResult is the result of runtime.stats: activity across the
// sessions of this daemon, aggregated from the usage ledger.
type RuntimeStatsResult struct {
	// Range echoes the request: all, 7d or 30d. UTCOffsetMinutes is the
	// time zone the days and hours are cut in.
	Range            string `json:"range"`
	UTCOffsetMinutes int    `json:"utc_offset_minutes"`
	// FirstDay and LastDay bound the period (LastDay is today);
	// TotalDays is their count. Empty when there is no usage at all.
	FirstDay  string `json:"first_day,omitempty"`
	LastDay   string `json:"last_day,omitempty"`
	TotalDays int    `json:"total_days"`
	// ActiveDays is the number of days with at least one model call.
	ActiveDays int         `json:"active_days"`
	Totals     StatsTokens `json:"totals"`
	Requests   int64       `json:"requests"`
	// Sessions counts top-level sessions with usage in the period
	// (child sessions are counted in the tokens, not here).
	Sessions int64 `json:"sessions"`
	// FavoriteModel is the model with the most tokens.
	FavoriteModel  *ModelRef     `json:"favorite_model,omitempty"`
	LongestSession *StatsSession `json:"longest_session,omitempty"`
	// Streaks are counted in days over the whole history, whatever the
	// range: CurrentStreak ends today or yesterday.
	CurrentStreak int `json:"current_streak"`
	LongestStreak int `json:"longest_streak"`
	// MostActiveDay is the day with the most tokens; PeakHour the hour
	// of day (0-23) with the most tokens. Absent without usage.
	MostActiveDay *StatsDay    `json:"most_active_day,omitempty"`
	PeakHour      *int         `json:"peak_hour,omitempty"`
	Models        []StatsModel `json:"models"`
	Days          []StatsDay   `json:"days"`
}
