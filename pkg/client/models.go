package client

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// Models, effort and usage (docs/protocol/models.md).

// Effort levels accepted by SessionConfigure and SubmitOptions.Effort
// (a daemon may register more; model.list reports them).
const (
	EffortLow    = "low"
	EffortMedium = "medium"
	EffortHigh   = "high"
	EffortXHigh  = "xhigh"
	EffortMax    = "max"
)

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
	// Multiplier scales the rates (contracted prices); nil means 1.
	Multiplier *float64 `json:"multiplier,omitempty"`
}

// Model is one entry of model.list. Zero figures are unknown.
type Model struct {
	Provider         string        `json:"provider"`
	Model            string        `json:"model"`
	Display          string        `json:"display,omitempty"`
	ContextWindow    int           `json:"context_window,omitempty"`
	MaxOutput        int           `json:"max_output,omitempty"`
	SupportsEffort   bool          `json:"supports_effort"`
	SupportsThinking bool          `json:"supports_thinking"`
	EffortLevels     []string      `json:"effort_levels,omitempty"`
	Aliases          []string      `json:"aliases,omitempty"`
	Priced           bool          `json:"priced"`
	Pricing          *ModelPricing `json:"pricing,omitempty"`
	// Source is config, discovery, default, picker (a modelPicker row)
	// or alias (a Claude Code family alias, feature model_aliases).
	Source  string `json:"source,omitempty"`
	Default bool   `json:"default,omitempty"`
	// Description is a picker or alias row's text; Resolved the model
	// id an alias row stands for (Model is the alias).
	Description string `json:"description,omitempty"`
	Resolved    string `json:"resolved,omitempty"`
}

// ModelProvider describes one configured provider.
type ModelProvider struct {
	Name         string `json:"name"`
	Type         string `json:"type"`
	DefaultModel string `json:"default_model"`
	// Authoritative: the model list is complete and session.configure
	// rejects unlisted model names.
	Authoritative bool      `json:"authoritative"`
	FallbackModel *ModelRef `json:"fallback_model,omitempty"`
	// BaseURL is the endpoint the provider adapter calls (no credentials).
	BaseURL string `json:"base_url,omitempty"`
	// Discovery is the state of the endpoint's model listing (providers
	// that list their models from GET /v1/models).
	Discovery *ModelDiscovery `json:"discovery,omitempty"`
	// AllowedModels is the provider's allow list, when it has one.
	AllowedModels []string `json:"allowed_models,omitempty"`
	// Auth is where the credentials come from: "env", "helper",
	// "headers", "stored" (`sxh auth set`) or "".
	Auth string `json:"auth,omitempty"`
	// AuthEnv names the variable of an "env" provider.
	AuthEnv string `json:"auth_env,omitempty"`
	// KeyProblem is "missing" (no API key anywhere) or "rejected" (the
	// endpoint refused the key, 401 or 403); KeyHint says what to do.
	KeyProblem string `json:"key_problem,omitempty"`
	KeyHint    string `json:"key_hint,omitempty"`
}

// ModelDiscovery is the state of a provider's endpoint listing: State
// is "ok", "stale", "failed" or "pending".
type ModelDiscovery struct {
	State     string `json:"state"`
	FetchedAt string `json:"fetched_at,omitempty"`
	Error     string `json:"error,omitempty"`
}

// SessionModel is a session's effective model selection.
type SessionModel struct {
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	Configured    string `json:"configured,omitempty"`
	Effort        string `json:"effort,omitempty"`
	EffortApplies bool   `json:"effort_applies"`
	// PerTurnEffort: the session's calls state their effort per turn
	// (feature per_turn_effort; Claude Code's per_turn_effort_active).
	PerTurnEffort bool `json:"per_turn_effort,omitempty"`
	// FastModeState and FastModeDisabledReason: Claude Code's
	// fast_mode_state and fast_mode_disabled_reason (feature
	// session_fast_mode_state).
	FastModeState          string `json:"fast_mode_state,omitempty"`
	FastModeDisabledReason string `json:"fast_mode_disabled_reason,omitempty"`
	ContextWindow          int    `json:"context_window,omitempty"`
	MaxOutput              int    `json:"max_output,omitempty"`
	Priced                 bool   `json:"priced"`
	// AssumedContextWindow is the context window sxh-daemon assumes for
	// a model its provider's list does not describe (0: a known model,
	// or an older daemon).
	AssumedContextWindow int64 `json:"assumed_context_window,omitempty"`
	// KeyFingerprint is a short salted hash of the API key the session's
	// provider sends now; KeyFingerprintAtStart the one the session
	// began with (feature api_key_fingerprint). Never the key.
	KeyFingerprint        string `json:"key_fingerprint,omitempty"`
	KeyFingerprintAtStart string `json:"key_fingerprint_at_start,omitempty"`
}

// ModelList is the result of model.list.
type ModelList struct {
	Default      ModelRef        `json:"default"`
	Models       []Model         `json:"models"`
	Providers    []ModelProvider `json:"providers"`
	EffortLevels []string        `json:"effort_levels"`
	Session      *SessionModel   `json:"session,omitempty"`
}

// Find returns the model a (provider, name) pair designates, matching
// ids and aliases.
func (l *ModelList) Find(provider, name string) (Model, bool) {
	for _, m := range l.Models {
		if m.Provider != provider {
			continue
		}
		if m.Model == name || datedID(m.Model, name) {
			return m, true
		}
		for _, a := range m.Aliases {
			if a == name {
				return m, true
			}
		}
	}
	return Model{}, false
}

// datedID reports whether id is name with a release date appended, as
// the Anthropic API lists a model ("claude-haiku-4-5-20251001" for
// "claude-haiku-4-5").
func datedID(id, name string) bool {
	rest, ok := strings.CutPrefix(id, name+"-")
	if !ok || len(rest) != 8 {
		return false
	}
	for _, c := range rest {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// UsageTotals aggregates model usage. The four token counts are
// disjoint (prompt size = Input + CacheRead + CacheWrite). CostMicroUSD
// is nil when no request was priced; Priced is true when every request
// was.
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
	// the requests (feature usage_web_search; 0 from an older daemon).
	WebSearchRequests int64 `json:"web_search_requests,omitempty"`
	// SafetyStops counts the responses the model's safeguards stopped
	// (feature usage_safety_stops; 0 from an older daemon).
	SafetyStops int64 `json:"safety_stops,omitempty"`
}

// CostUSD returns the priced cost in USD (ok=false when nothing was
// priced).
func (t UsageTotals) CostUSD() (usd float64, ok bool) {
	if t.CostMicroUSD == nil {
		return 0, false
	}
	return float64(*t.CostMicroUSD) / 1e6, true
}

// ModelUsage is one (provider, model) aggregate.
type ModelUsage struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	UsageTotals
	// CostBasis is "configured", "partial" or "unpriced" (SESS-27).
	CostBasis string `json:"cost_basis"`
	// Multiplier is the model's configured price multiplier (nil: 1).
	Multiplier *float64 `json:"multiplier,omitempty"`
	// DefaultMaxTokens is the model's default output limit, the
	// max_tokens its calls send without CLAUDE_CODE_MAX_OUTPUT_TOKENS
	// (feature usage_default_max_tokens; 0 from an older daemon).
	DefaultMaxTokens int `json:"default_max_tokens,omitempty"`
}

// TurnUsage is one turn's aggregate.
type TurnUsage struct {
	TurnID    string    `json:"turn_id"`
	SessionID string    `json:"session_id"`
	At        time.Time `json:"at"`
	UsageTotals
}

// SessionUsage is the result of session.usage.
type SessionUsage struct {
	SessionID       string       `json:"session_id"`
	Totals          UsageTotals  `json:"totals"`
	ByModel         []ModelUsage `json:"by_model"`
	ByTurn          []TurnUsage  `json:"by_turn"`
	WallMS          int64        `json:"wall_ms"`
	APIMS           int64        `json:"api_ms"`
	LinesAdded      *int64       `json:"lines_added,omitempty"`
	LinesRemoved    *int64       `json:"lines_removed,omitempty"`
	LinesPartial    bool         `json:"lines_partial,omitempty"`
	IncludeChildren bool         `json:"include_children"`
	Children        []string     `json:"children,omitempty"`
}

// RuntimeUsage is the result of runtime.usage.
type RuntimeUsage struct {
	Since    *time.Time   `json:"since,omitempty"`
	Totals   UsageTotals  `json:"totals"`
	ByModel  []ModelUsage `json:"by_model"`
	Sessions int64        `json:"sessions"`
	// Stats is set by RuntimeStats (runtime.usage {stats: true}).
	Stats *UsageStats `json:"stats,omitempty"`
	// RateLimits are the provider-reported rate-limit windows (feature
	// rate_limits); Attribution is set by RuntimeAttribution
	// (runtime.usage {attribution: true}; feature usage_attribution).
	// Both are in the wire shape of docs/protocol/models.md.
	RateLimits  json.RawMessage   `json:"rate_limits,omitempty"`
	Attribution *UsageAttribution `json:"attribution,omitempty"`
}

// UsageAttribution is runtime.usage's attribution: Text is the plain
// text report in Claude Code's wording; Day and Week are the windows as
// documented in docs/protocol/models.md.
type UsageAttribution struct {
	Text string          `json:"text,omitempty"`
	Day  json.RawMessage `json:"day"`
	Week json.RawMessage `json:"week"`
}

// RuntimeAttribution is RuntimeUsage plus the usage breakdown of the
// last 24 hours and 7 days. sessionID ("" = none) tunes the
// recommendations to that session.
func (c *Client) RuntimeAttribution(ctx context.Context, sessionID string) (*RuntimeUsage, error) {
	params := map[string]any{"attribution": true}
	if sessionID != "" {
		params["session_id"] = sessionID
	}
	var out RuntimeUsage
	if err := c.Do(ctx, "runtime.usage", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// UsageStats is the Stats tab aggregate (SESS-24); see
// docs/protocol/models.md. Tokens count input, output, cache reads and
// cache writes; days and hours are in Timezone.
type UsageStats struct {
	Timezone       string       `json:"timezone"`
	Days           []UsageDay   `json:"days"`
	Hours          []int64      `json:"hours"`
	TotalTokens    int64        `json:"total_tokens"`
	Sessions       int64        `json:"sessions"`
	ActiveDays     int64        `json:"active_days"`
	RangeDays      int64        `json:"range_days"`
	CurrentStreak  int64        `json:"current_streak"`
	LongestStreak  int64        `json:"longest_streak"`
	FavoriteModel  *ModelTokens `json:"favorite_model,omitempty"`
	MostActiveDay  *DayTokens   `json:"most_active_day,omitempty"`
	PeakHour       *int         `json:"peak_hour,omitempty"`
	LongestSession *SessionSpan `json:"longest_session,omitempty"`
}

// UsageDay is one active day of UsageStats.
type UsageDay struct {
	Date       string        `json:"date"`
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

// SessionSpan is a session's first-to-last model call span.
type SessionSpan struct {
	SessionID  string `json:"session_id"`
	DurationMS int64  `json:"duration_ms"`
}

// UsageRecordedEvent is the payload of usage.recorded.
type UsageRecordedEvent struct {
	TurnID           string      `json:"turn_id"`
	ItemID           string      `json:"item_id"`
	Iteration        int         `json:"iteration"`
	Provider         string      `json:"provider"`
	Model            string      `json:"model"`
	InputTokens      int64       `json:"input_tokens"`
	OutputTokens     int64       `json:"output_tokens"`
	CacheReadTokens  int64       `json:"cache_read_tokens"`
	CacheWriteTokens int64       `json:"cache_write_tokens"`
	DurationMS       int64       `json:"duration_ms"`
	StopReason       string      `json:"stop_reason,omitempty"`
	Priced           bool        `json:"priced"`
	CostMicroUSD     *int64      `json:"cost_micro_usd,omitempty"`
	SessionTotals    UsageTotals `json:"session_totals"`
}

// ModelFallbackEvent is the payload of model.fallback.
type ModelFallbackEvent struct {
	TurnID    string   `json:"turn_id"`
	Iteration int      `json:"iteration"`
	From      ModelRef `json:"from"`
	To        ModelRef `json:"to"`
	Reason    string   `json:"reason"`
	ErrorKind string   `json:"error_kind"`
}

// ModelList lists the daemon's models. With a non-empty sessionID the
// result includes that session's effective selection.
func (c *Client) ModelList(ctx context.Context, sessionID string) (*ModelList, error) {
	return c.ModelListWith(ctx, ModelListOptions{SessionID: sessionID})
}

// ModelListOptions are the parameters of model.list.
type ModelListOptions struct {
	// SessionID adds the session's effective selection to the result.
	SessionID string
	// Refresh fetches the providers' endpoint listings again first
	// (feature "model_refresh"); Provider limits that to one provider.
	Refresh  bool
	Provider string
}

// ModelListWith is ModelList with every parameter of model.list.
func (c *Client) ModelListWith(ctx context.Context, o ModelListOptions) (*ModelList, error) {
	params := map[string]any{}
	if o.SessionID != "" {
		params["session_id"] = o.SessionID
	}
	if o.Refresh {
		params["refresh"] = true
	}
	if o.Provider != "" {
		params["provider"] = o.Provider
	}
	var out ModelList
	if err := c.Do(ctx, "model.list", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SessionUsage reports a session's usage; includeChildren rolls in the
// usage of its subagent sessions.
func (c *Client) SessionUsage(ctx context.Context, sessionID string, includeChildren bool) (*SessionUsage, error) {
	var out SessionUsage
	err := c.Do(ctx, "session.usage", map[string]any{"session_id": sessionID, "include_children": includeChildren}, &out)
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// RuntimeUsage reports daemon-wide usage. since is an RFC 3339
// timestamp or a duration such as "24h" or "7d" ("" = all history).
func (c *Client) RuntimeUsage(ctx context.Context, since string) (*RuntimeUsage, error) {
	params := map[string]any{}
	if since != "" {
		params["since"] = since
	}
	var out RuntimeUsage
	if err := c.Do(ctx, "runtime.usage", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// RuntimeStats is RuntimeUsage plus the Stats tab aggregate (feature
// usage_stats). timezone is an IANA name for days and hours ("" = UTC).
func (c *Client) RuntimeStats(ctx context.Context, since, timezone string) (*RuntimeUsage, error) {
	params := map[string]any{"stats": true}
	if since != "" {
		params["since"] = since
	}
	if timezone != "" {
		params["timezone"] = timezone
	}
	var out RuntimeUsage
	if err := c.Do(ctx, "runtime.usage", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
