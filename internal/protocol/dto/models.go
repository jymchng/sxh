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
	// CacheWrite1hPerMTok prices cache writes with the one-hour lifetime;
	// omitted when it is the five-minute price.
	CacheWrite1hPerMTok float64 `json:"cache_write_1h_per_mtok,omitempty"`
	// Multiplier scales the rates above (contracted prices); omitted when 1.
	Multiplier *float64 `json:"multiplier,omitempty"`
}

// Model is one entry of model.list. Unknown figures are omitted.
type Model struct {
	Provider         string `json:"provider"`
	Model            string `json:"model"`
	Display          string `json:"display,omitempty"`
	ContextWindow    int    `json:"context_window,omitempty"`
	MaxOutput        int    `json:"max_output,omitempty"`
	SupportsEffort   bool   `json:"supports_effort"`
	SupportsThinking bool   `json:"supports_thinking"`
	// RejectsDisabledThinking: the model cannot turn thinking off
	// (feature thinking_toggle): Alt+T says so instead of asking.
	RejectsDisabledThinking bool `json:"rejects_disabled_thinking,omitempty"`
	// EffortCostIndex is the relative cost of each effort level, when
	// configured; MaxEffort is the session's maxEffortLevel ceiling for
	// the model (session-scoped model.list only).
	EffortCostIndex map[string]float64 `json:"effort_cost_index,omitempty"`
	MaxEffort       string             `json:"max_effort,omitempty"`
	EffortLevels    []string           `json:"effort_levels,omitempty"`
	// DefaultEffort is the level a call to the model reasons at when
	// no effort is chosen (feature model_default_effort): Claude Code's
	// "(default)" mark in the /model effort row. Empty when unknown.
	DefaultEffort string   `json:"default_effort,omitempty"`
	Aliases       []string `json:"aliases,omitempty"`
	// Priced is true when a price list is configured (cost is reported).
	Priced  bool          `json:"priced"`
	Pricing *ModelPricing `json:"pricing,omitempty"`
	// Source is config, discovery or default.
	Source string `json:"source,omitempty"`
	// Default marks the provider's default model.
	Default bool `json:"default,omitempty"`
	// Description and BehavesAs come from a modelPicker row (Source
	// "picker"): the row's own text and the model whose behaviour the
	// row stands for.
	Description string `json:"description,omitempty"`
	BehavesAs   string `json:"behaves_as,omitempty"`
	// Resolved is the model id an alias row (Source "alias", feature
	// model_aliases) stands for now: Model is the alias ("opus").
	Resolved string `json:"resolved,omitempty"`
}

// ModelPicker is the session's modelPicker setting with its rows resolved
// (Claude Code's curated /model picker): the rows in order, and whether
// they replace the built-in list (only the default row stays).
type ModelPicker struct {
	Options        []ModelPickerOption `json:"options"`
	ReplaceBuiltIn bool                `json:"replace_built_in"`
}

// ModelPickerOption is one row of a modelPicker.
type ModelPickerOption struct {
	// Model is the row's model as written; Provider and Resolved the
	// model it names.
	Model       string `json:"model"`
	Provider    string `json:"provider"`
	Resolved    string `json:"resolved"`
	Label       string `json:"label,omitempty"`
	Description string `json:"description,omitempty"`
	BehavesAs   string `json:"behaves_as,omitempty"`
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
	// BaseURL is the endpoint the adapter calls (the configured base_url,
	// else the adapter's default), without credentials or query; omitted
	// for the fake provider.
	BaseURL string `json:"base_url,omitempty"`
	// Discovery is the state of the endpoint's model listing, for a
	// provider that lists its models from GET /v1/models.
	Discovery *ModelDiscovery `json:"discovery,omitempty"`
	// AllowedModels is the provider's allow list (ids and patterns),
	// when it has one.
	AllowedModels []string `json:"allowed_models,omitempty"`
	// Auth says where the provider's credentials come from: "env"
	// (apiKeyEnv), "helper" (apiKeyHelper), "headers" (an authorization
	// header) or "" (none). Never the credentials themselves.
	Auth string `json:"auth,omitempty"`
	// AuthEnv names the environment variable of an "env" provider
	// (apiKeyEnv, e.g. ANTHROPIC_API_KEY): Claude Code's apiKeySource.
	// Auth is "stored" when the key comes from `sxh auth set` (the
	// variable, if any, being unset).
	AuthEnv string `json:"auth_env,omitempty"`
	// KeyProblem says why the provider's models may not be listed or
	// used: "missing" (no key in the session's env, the daemon's
	// environment, a helper or the store) or "rejected" (the endpoint
	// refused the key: 401 or 403). KeyHint says what to do.
	KeyProblem string `json:"key_problem,omitempty"`
	KeyHint    string `json:"key_hint,omitempty"`
}

// ModelDiscovery is the state of a provider's endpoint listing
// (GET /v1/models).
type ModelDiscovery struct {
	// State is "ok" (a fresh listing), "stale" (a listing older than its
	// time to live; a refresh is under way), "failed" (no listing; Error
	// says why) or "pending" (not fetched yet).
	State string `json:"state"`
	// FetchedAt is when the listing in use was fetched (RFC 3339).
	FetchedAt string `json:"fetched_at,omitempty"`
	// Error is the last fetch error, when there is one.
	Error string `json:"error,omitempty"`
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
	// Picker is the session's modelPicker (session_id given and the
	// setting set); Models then already lists its rows (feature
	// model_picker).
	Picker *ModelPicker `json:"picker,omitempty"`
}

// SessionModel is a session's effective model selection.
type SessionModel struct {
	Provider string `json:"provider"`
	// Model is the canonical model id (aliases resolved).
	Model string `json:"model"`
	// Configured is the session's raw model setting when it differs
	// from Model (an alias), else empty.
	Configured string `json:"configured,omitempty"`
	// FastModel is the display name of the model fast mode uses (the
	// session's, or the one /fast switches to; feature fast_mode), and
	// FastPreview marks it as a research preview (Claude Code's /fast
	// panel title).
	FastModel   string `json:"fast_model,omitempty"`
	FastPreview bool   `json:"fast_preview,omitempty"`
	// FastPrice is what fast mode costs on that model, as the /fast
	// panel and its confirmation say it (feature fast_mode_price):
	// "$8/$40 per Mtok" on an anthropic provider, "priority service
	// tier" on an openai one, else "faster output".
	FastPrice string `json:"fast_price,omitempty"`
	// FastModeState is "on" when the session's calls ask for fast
	// output, else "off"; FastModeDisabledReason why fast mode is not
	// available to it: "disabled_by_env" or "sdk_opt_in_required"
	// (feature session_fast_mode_state).
	FastModeState          string `json:"fast_mode_state,omitempty"`
	FastModeDisabledReason string `json:"fast_mode_disabled_reason,omitempty"`
	// Effort is the configured effort ("" = provider default).
	Effort string `json:"effort,omitempty"`
	// EffortEnv is the value of CLAUDE_CODE_EFFORT_LEVEL (SXH_EFFORT_LEVEL)
	// when it sets the session's effort, over Effort; EffortEnvLevel is
	// the level it means ("auto" for the model's default).
	EffortEnv      string `json:"effort_env,omitempty"`
	EffortEnvLevel string `json:"effort_env_level,omitempty"`
	// EffortLevel is the level the session's calls use after every
	// source and the cap ("" = the model's default), and EffortSource
	// where it comes from: "env" (CLAUDE_CODE_EFFORT_LEVEL), "session"
	// (the session's pick), "model_setting"
	// (modelSettings.<model>.effortLevel), "setting" (effortLevel), "cap"
	// (clamped by maxEffortLevel), or "" for the model's default.
	EffortLevel  string `json:"effort_level,omitempty"`
	EffortSource string `json:"effort_source,omitempty"`
	// EffortApplies is false when the model takes no effort setting
	// (the configured effort is then not sent).
	EffortApplies bool `json:"effort_applies"`
	// PerTurnEffort: the session's model calls state their effort per
	// turn (Claude Code's per-turn-control; its system/init
	// per_turn_effort_active). Feature per_turn_effort.
	PerTurnEffort bool `json:"per_turn_effort,omitempty"`
	// ContextWindow and MaxOutput describe the selected model when
	// known.
	ContextWindow int `json:"context_window,omitempty"`
	MaxOutput     int `json:"max_output,omitempty"`
	// AssumedContextWindow is the context window the daemon assumes for
	// a model whose window it does not know (history.default_context_window).
	AssumedContextWindow int64 `json:"assumed_context_window,omitempty"`
	// Priced is true when the selected model has a price list.
	Priced bool `json:"priced"`
	// KeyFingerprint is a short salted hash of the API key the session's
	// provider sends now, and KeyFingerprintAtStart the one recorded by
	// the session's first turn (feature api_key_fingerprint). Both are
	// empty when the key does not come from an environment variable.
	// Never the key itself.
	KeyFingerprint        string `json:"key_fingerprint,omitempty"`
	KeyFingerprintAtStart string `json:"key_fingerprint_at_start,omitempty"`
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
	// WebSearchRequests counts the web searches the providers ran for
	// the requests (Claude Code's modelUsage.webSearchRequests; feature
	// "usage_web_search").
	WebSearchRequests int64 `json:"web_search_requests,omitempty"`
	// SafetyStops counts the responses the model's safeguards stopped
	// (stop reason "refusal"; feature "usage_safety_stops").
	SafetyStops int64 `json:"safety_stops,omitempty"`
}

// ModelUsage is one (provider, model) aggregate.
type ModelUsage struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	UsageTotals
	// CostBasis says how the row's cost was computed (SESS-27):
	// "configured" (every request priced from the config price table),
	// "partial" (some requests were recorded while the model had no
	// price) or "unpriced" (none; cost_micro_usd is then omitted).
	CostBasis string `json:"cost_basis"`
	// Multiplier is the configured price multiplier of the model now,
	// omitted when none applies (1).
	Multiplier *float64 `json:"multiplier,omitempty"`
	// DefaultMaxTokens is the model's default output limit, the
	// max_tokens its calls send when CLAUDE_CODE_MAX_OUTPUT_TOKENS is
	// unset (Claude Code's modelUsage maxOutputTokens; feature
	// usage_default_max_tokens).
	DefaultMaxTokens int `json:"default_max_tokens,omitempty"`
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
	// PromptCache is the session's own conversation cache state
	// (feature prompt_cache_state); omitted before its first request
	// since the daemon started.
	PromptCache *PromptCacheState `json:"prompt_cache,omitempty"`
	// RateLimits are the windows of the session's provider (feature
	// rate_limits).
	RateLimits []RateLimitWindow `json:"rate_limits,omitempty"`
}

// RuntimeUsageResult is the result of runtime.usage.
type RuntimeUsageResult struct {
	Since    *time.Time   `json:"since,omitempty"`
	Totals   UsageTotals  `json:"totals"`
	ByModel  []ModelUsage `json:"by_model"`
	Sessions int64        `json:"sessions"`
	// Stats is present when the request asked for it (stats: true).
	Stats *UsageStats `json:"stats,omitempty"`
	// RateLimits are every provider's windows (feature rate_limits).
	RateLimits []RateLimitWindow `json:"rate_limits,omitempty"`
	// Attribution is present when the request asked for it
	// (attribution: true; feature usage_attribution).
	Attribution *UsageAttribution `json:"attribution,omitempty"`
}

// UsageStats is the activity aggregate of the Stats tab (SESS-24). Tokens
// count input, output, cache reads and cache writes. Days and hours are
// in Timezone.
type UsageStats struct {
	Timezone string `json:"timezone"`
	// Days lists the active days, oldest first.
	Days []UsageDay `json:"days"`
	// Hours[h] is the number of requests made in hour h of the day.
	Hours       []int64 `json:"hours"`
	TotalTokens int64   `json:"total_tokens"`
	Sessions    int64   `json:"sessions"`
	ActiveDays  int64   `json:"active_days"`
	// RangeDays is the number of days the range covers, today included
	// (from since, else from the first active day).
	RangeDays      int64        `json:"range_days"`
	CurrentStreak  int64        `json:"current_streak"`
	LongestStreak  int64        `json:"longest_streak"`
	FavoriteModel  *ModelTokens `json:"favorite_model,omitempty"`
	MostActiveDay  *DayTokens   `json:"most_active_day,omitempty"`
	PeakHour       *int         `json:"peak_hour,omitempty"`
	LongestSession *SessionSpan `json:"longest_session,omitempty"`
}

// UsageDay is one active day.
type UsageDay struct {
	Date       string        `json:"date"` // YYYY-MM-DD
	Input      int64         `json:"input"`
	Output     int64         `json:"output"`
	CacheRead  int64         `json:"cache_read"`
	CacheWrite int64         `json:"cache_write"`
	Tokens     int64         `json:"tokens"`
	Requests   int64         `json:"requests"`
	Sessions   int64         `json:"sessions"`
	ByModel    []ModelTokens `json:"by_model"`
}

// ModelTokens is a model's token count.
type ModelTokens struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Tokens   int64  `json:"tokens"`
}

// DayTokens is a day's token count.
type DayTokens struct {
	Date   string `json:"date"`
	Tokens int64  `json:"tokens"`
}

// SessionSpan is a session's activity span (first to last model call in
// the range).
type SessionSpan struct {
	SessionID  string `json:"session_id"`
	DurationMS int64  `json:"duration_ms"`
}

// PromptCacheState is the prompt-cache health of a session's
// conversation (SESS-20; feature prompt_cache_state), in the shape of
// Claude Code 2.1.337's status line prompt_cache object. Times are Unix
// epoch seconds.
type PromptCacheState struct {
	// Warm: the cached prefix is still inside its lifetime now (false
	// when the last response reported no cache tokens).
	Warm bool `json:"warm"`
	// CachingObserved: some response reported cache tokens (false when
	// caching is off or the provider reports none).
	CachingObserved bool `json:"caching_observed"`
	// TTL is the lifetime the last request wrote ("5m" or "1h").
	TTL string `json:"ttl"`
	// ExpiresAt is when the prefix goes cold; null when the last
	// response reported no cache tokens.
	ExpiresAt *int64 `json:"expires_at"`
	// Requests counts the conversation's requests since the daemon
	// started following the session.
	Requests int64 `json:"requests"`
	Hits     int64 `json:"hits"`
	// Misses counts requests whose cached prefix shrank materially
	// without a compaction explaining it; ExpectedRebuilds those a
	// compaction announced; ColdStarts the first cached requests.
	Misses           int64 `json:"misses"`
	ExpectedRebuilds int64 `json:"expected_rebuilds"`
	ColdStarts       int64 `json:"cold_starts"`
	// HitRatio is cache_read / (cache_read + cache_write + uncached
	// input), 0-1; null before any input.
	HitRatio          *float64 `json:"hit_ratio"`
	CacheWriteTokens  int64    `json:"cache_write_tokens"`
	MissRecacheTokens int64    `json:"miss_recache_tokens"`
	LastMissAt        *int64   `json:"last_miss_at"`
	// LastMissCause is the likely cause of the most recent miss; null
	// when none was diagnosed.
	LastMissCause *PromptCacheMissCause `json:"last_miss_cause"`
	// MissCauses counts the misses per diagnosed cause.
	MissCauses map[string]int64 `json:"miss_causes"`
	// RecacheTokensIfCold is what the next request re-caches if the
	// cache is cold by then; null right after a compaction.
	RecacheTokensIfCold *int64 `json:"recache_tokens_if_cold"`
	// LastActivityAt is the time of the last request (sxh: Claude Code
	// keeps it in memory for its /usage line).
	LastActivityAt *int64 `json:"last_activity_at"`
}

// PromptCacheMissCause is the diagnosis of a cache miss. Causes come from
// Claude Code's closed set: system_prompt_changed, tools_changed,
// model_changed, fast_mode_changed, cache_scope_or_ttl_changed,
// betas_changed, auto_mode_changed, effort_changed,
// thinking_mode_changed, thinking_display_changed, extra_body_changed,
// defer_loading_changed, messages_rewritten,
// ttl_expired_5m, ttl_expired_1h, likely_server_side, unknown.
type PromptCacheMissCause struct {
	Causes          []string `json:"causes"`
	ToolsAdded      *int64   `json:"tools_added,omitempty"`
	ToolsRemoved    *int64   `json:"tools_removed,omitempty"`
	SystemCharDelta *int64   `json:"system_char_delta,omitempty"`
}

// RateLimitWindow is one provider-reported rate-limit window (SESS-26;
// feature rate_limits).
type RateLimitWindow struct {
	Provider string `json:"provider"`
	// Name is five_hour, seven_day, seven_day_overage_included, overage
	// (Anthropic's unified windows) or requests, tokens, input_tokens,
	// output_tokens (per-key limits).
	Name           string  `json:"name"`
	Label          string  `json:"label"`
	UsedPercentage float64 `json:"used_percentage"`
	// ResetsAt is in Unix epoch seconds (omitted when not reported).
	ResetsAt  *int64 `json:"resets_at,omitempty"`
	Limit     int64  `json:"limit,omitempty"`
	Remaining int64  `json:"remaining,omitempty"`
	Status    string `json:"status,omitempty"`
	// Warning: the window passed a warning threshold (75% or 95%) or
	// the provider said so.
	Warning    bool  `json:"warning"`
	ObservedAt int64 `json:"observed_at"`
}

// UsageAttribution is runtime.usage's attribution (SESS-25; feature
// usage_attribution): what contributed to the usage of every session on
// the daemon over the last 24 hours and 7 days, approximately (shares
// overlap), as Claude Code's "What's contributing to your usage?".
type UsageAttribution struct {
	Day  UsageBehaviors `json:"day"`
	Week UsageBehaviors `json:"week"`
	// Text is the breakdown as plain text, in Claude Code's wording
	// ("What's contributing to your usage?" / "Approximate · sessions on
	// this machine only · shares overlap", then the "Last 24h" and "Last
	// 7d" blocks with their Top skills, subagents, plugins and MCP
	// servers lists); "" when there is nothing to show.
	Text string `json:"text,omitempty"`
}

// UsageBehaviors is one window of the attribution. Shares are of the
// window's weighted usage (Claude Code's cost proxy: cache reads, 10 ×
// uncached input, 12.5 × cache writes and 50 × output, times a model
// tier).
type UsageBehaviors struct {
	TotalWeight  float64 `json:"total_weight"`
	Requests     int64   `json:"requests"`
	Sessions     int64   `json:"sessions"`
	PeakParallel int64   `json:"peak_parallel"`
	// Behaviors are Claude Code's behaviour buckets (cache_miss,
	// long_context, subagent_heavy, high_parallel, cron, max_effort,
	// workflow, always_on_context, large_tool_results), largest first.
	Behaviors       []UsageBehavior       `json:"behaviors"`
	Agents          []UsageShare          `json:"agents"`
	Skills          []UsageShare          `json:"skills"`
	Plugins         []UsageShare          `json:"plugins"`
	MCPServers      []UsageShare          `json:"mcp_servers"`
	Loops           []UsageLoop           `json:"loops"`
	Recommendations []UsageRecommendation `json:"recommendations"`
}

// UsageBehavior is one behaviour bucket.
type UsageBehavior struct {
	Key    string  `json:"key"`
	Pct    int64   `json:"pct"`
	Count  int64   `json:"count"`
	Weight float64 `json:"weight"`
}

// UsageShare is one name's share of a window, in percent.
type UsageShare struct {
	Name string `json:"name"`
	Pct  int64  `json:"pct"`
}

// UsageLoop is one scheduled prompt's usage in a window.
type UsageLoop struct {
	Prompt    string `json:"prompt"`
	Cron      string `json:"cron,omitempty"`
	IntervalS int64  `json:"interval_s,omitempty"`
	// Dynamic: a wake-up the model sets each time (ScheduleWakeup).
	Dynamic   bool  `json:"dynamic,omitempty"`
	Runs      int64 `json:"runs"`
	Tokens    int64 `json:"tokens"`
	LastRunAt int64 `json:"last_run_at,omitempty"`
}

// UsageRecommendation is one of at most five suggestions. Command is a
// slash command that applies it (Switch: it changes a setting at once;
// otherwise "run <command>" is shown); Prompt is a request to the model
// that applies it.
type UsageRecommendation struct {
	Key     string `json:"key"`
	Pct     int64  `json:"pct"`
	Title   string `json:"title"`
	Detail  string `json:"detail,omitempty"`
	Command string `json:"command,omitempty"`
	Switch  bool   `json:"switch,omitempty"`
	Prompt  string `json:"prompt,omitempty"`
}
