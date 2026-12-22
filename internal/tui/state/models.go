package state

import "strings"

// Model catalogue and usage totals (TUI-4, contracts D8/D10, BE-C
// docs/protocol/models.md). The app loads model.list on attach and stores
// it with SetModelCatalog; these reducers keep the extension keys the
// footer reads up to date:
//
//   - "context_window" (int64): the context window of the session's model,
//     read by the footer's ctx N% segment;
//   - "usage_totals" (*UsageTotals): the session_totals carried by the
//     latest usage.recorded (BE-C), including cost when priced.
//
// Nothing is estimated: an unknown window or missing totals leave the keys
// unset and the views omit the figures (plan D19).

// Extension keys.
const (
	ExtContextWindow = "context_window"
	ExtModelCatalog  = "tui4.model_catalog"
	ExtUsageTotals   = "usage_totals"
	ExtSessionModel  = "tui4.session_model"
)

// ModelInfo is one model.list entry (the fields the TUI uses).
type ModelInfo struct {
	Provider       string   `json:"provider"`
	Model          string   `json:"model"`
	Display        string   `json:"display,omitempty"`
	ContextWindow  int64    `json:"context_window,omitempty"`
	MaxOutput      int64    `json:"max_output,omitempty"`
	SupportsEffort bool     `json:"supports_effort"`
	EffortLevels   []string `json:"effort_levels,omitempty"`
	// SupportsThinking: the model can think; RejectsDisabledThinking:
	// it cannot turn thinking off (Alt+T says so).
	SupportsThinking        bool `json:"supports_thinking,omitempty"`
	RejectsDisabledThinking bool `json:"rejects_disabled_thinking,omitempty"`
	// EffortCostIndex: relative cost per effort level; MaxEffort: the
	// maxEffortLevel ceiling for the session.
	EffortCostIndex map[string]float64 `json:"effort_cost_index,omitempty"`
	MaxEffort       string             `json:"max_effort,omitempty"`
	// DefaultEffort is the level the model reasons at when no effort is
	// chosen ("" = unknown; feature model_default_effort).
	DefaultEffort string        `json:"default_effort,omitempty"`
	Aliases       []string      `json:"aliases,omitempty"`
	Priced        bool          `json:"priced"`
	Pricing       *ModelPricing `json:"pricing,omitempty"`
	Source        string        `json:"source,omitempty"`
	Default       bool          `json:"default,omitempty"`
	// Description and BehavesAs come from a modelPicker row (Source
	// "picker").
	Description string `json:"description,omitempty"`
	BehavesAs   string `json:"behaves_as,omitempty"`
	// Resolved is the model id an alias row (Source "alias": one of
	// Claude Code's family aliases, Model being the alias) stands for.
	Resolved string `json:"resolved,omitempty"`
	// DefaultOnly: availableModels does not name the model; it is listed
	// because the default model is exempt, and `/model <name>` refuses it.
	DefaultOnly bool `json:"default_only,omitempty"`
}

// SourceAlias is the Source of a model.list row that stands for one of
// Claude Code's family aliases (feature model_aliases).
const SourceAlias = "alias"

// ModelPricing is a price list in USD per million tokens.
type ModelPricing struct {
	InputPerMTok      float64 `json:"input_per_mtok"`
	OutputPerMTok     float64 `json:"output_per_mtok"`
	CacheReadPerMTok  float64 `json:"cache_read_per_mtok"`
	CacheWritePerMTok float64 `json:"cache_write_per_mtok"`
	// CacheWrite1hPerMTok is the one-hour cache write price (0 = the
	// five-minute price).
	CacheWrite1hPerMTok float64 `json:"cache_write_1h_per_mtok,omitempty"`
}

// UsageTotals is the BE-C usage aggregate (session_totals, session.usage).
// The four token figures are disjoint; CostMicroUSD is present only when
// at least one request was priced.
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

// SetModelCatalog stores the model list and the session's effective
// provider and model as model.list reported them (the session config may
// leave them to the daemon default), and recomputes the context window.
func SetModelCatalog(s *Session, models []ModelInfo, provider, model string) {
	s.SetExt(ExtModelCatalog, models)
	if model != "" {
		s.SetExt(ExtSessionModel, [2]string{provider, model})
	}
	p, m := EffectiveModel(s)
	refreshWindow(s, p, m)
}

// EffectiveModel returns the provider and model the session uses: the
// last one the daemon reported in events or config, else the one
// model.list reported for the session.
func EffectiveModel(s *Session) (provider, model string) {
	if s.Model() != "" {
		return s.Provider(), s.Model()
	}
	if v, ok := s.Ext(ExtSessionModel).([2]string); ok {
		return v[0], v[1]
	}
	return s.Provider(), ""
}

// ModelCatalog returns the stored model list (nil before model.list).
func ModelCatalog(s *Session) []ModelInfo {
	m, _ := s.Ext(ExtModelCatalog).([]ModelInfo)
	return m
}

// FindModel looks a model up by provider (optional) and name or alias.
func FindModel(models []ModelInfo, provider, name string) (ModelInfo, bool) {
	if name == "" {
		return ModelInfo{}, false
	}
	for pass := 0; pass < 2; pass++ {
		for _, m := range models {
			if provider != "" && m.Provider != provider {
				continue
			}
			if pass == 0 && m.Model == name {
				return m, true
			}
			if pass == 1 {
				for _, a := range m.Aliases {
					if strings.EqualFold(a, name) {
						return m, true
					}
				}
			}
		}
	}
	return ModelInfo{}, false
}

// ContextWindow returns the known context window of the session's model.
func ContextWindow(s *Session) int64 {
	w, _ := s.Ext(ExtContextWindow).(int64)
	return w
}

// SessionTotals returns the latest session_totals (nil when unknown).
func SessionTotals(s *Session) *UsageTotals {
	t, _ := s.Ext(ExtUsageTotals).(*UsageTotals)
	return t
}

// Effort returns the session's configured effort ("" = provider default).
func Effort(s *Session) string { return s.Info().Config["effort"] }

func refreshWindow(s *Session, provider, model string) {
	if m, ok := FindModel(ModelCatalog(s), provider, model); ok && m.ContextWindow > 0 {
		s.SetExt(ExtContextWindow, m.ContextWindow)
		return
	}
	if _, ok := s.Ext(ExtContextWindow).(int64); ok {
		s.SetExt(ExtContextWindow, int64(0))
	}
}

func init() {
	Register("usage.recorded", reduceUsageTotals)
	Register("session.config_changed", reduceModelWindow)
}

// reduceUsageTotals keeps session_totals (BE-C enriches usage.recorded
// with them) and the context window of the model that answered.
func reduceUsageTotals(s *Session, e Event) Change {
	var p struct {
		Provider      string       `json:"provider"`
		Model         string       `json:"model"`
		SessionTotals *UsageTotals `json:"session_totals"`
	}
	if err := e.Decode(&p); err != nil {
		return Change{}
	}
	if p.SessionTotals != nil {
		s.SetExt(ExtUsageTotals, p.SessionTotals)
	}
	if p.Model != "" {
		refreshWindow(s, p.Provider, p.Model)
	}
	return Change{Usage: true}
}

// reduceModelWindow follows model switches (session.config_changed).
func reduceModelWindow(s *Session, e Event) Change {
	var p struct {
		Changed map[string]any `json:"changed"`
	}
	if err := e.Decode(&p); err != nil {
		return Change{}
	}
	_, m := p.Changed["model"]
	_, pr := p.Changed["provider"]
	if !m && !pr {
		return Change{}
	}
	// This reducer may run before the core config reducer: read the new
	// values from the event itself.
	provider, model := EffectiveModel(s)
	if v, ok := p.Changed["model"].(string); ok && v != "" {
		model = v
	}
	if v, ok := p.Changed["provider"].(string); ok && v != "" {
		provider = v
	}
	refreshWindow(s, provider, model)
	return Change{Session: true}
}
