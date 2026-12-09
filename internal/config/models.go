package config

import (
	"fmt"
	"strings"
)

// ModelConfig describes one model of a provider
// (providers.registry.<name>.models[]). Only id is required; unset
// figures are completed from model discovery when it is enabled, and
// unset capabilities fall back to a heuristic on the model id.
type ModelConfig struct {
	ID      string `json:"id"`
	Display string `json:"display,omitempty"`
	// ContextWindow is the model's input context size in tokens.
	ContextWindow int `json:"context_window,omitempty"`
	// MaxOutput is the model's output cap in tokens.
	MaxOutput int `json:"max_output,omitempty"`
	// SupportsEffort states whether the effort setting is forwarded.
	SupportsEffort *bool `json:"supports_effort,omitempty"`
	// SupportsThinking states whether the model streams reasoning.
	SupportsThinking *bool `json:"supports_thinking,omitempty"`
	// ThinkingMode is "adaptive" or "budget" (Anthropic only): how
	// reasoning is requested. Empty = decided from the model id.
	ThinkingMode string `json:"thinking_mode,omitempty"`
	// RejectsDisabledThinking states that the model cannot turn
	// thinking off (Claude Code's rejects_disabled_thinking).
	RejectsDisabledThinking bool `json:"rejects_disabled_thinking,omitempty"`
	// EffortCostIndex is the relative cost of each effort level (Claude
	// Code's effort_cost_index): the /effort slider shows "~2x the
	// estimated cost of <default> (the default)" from it.
	EffortCostIndex map[string]float64 `json:"effort_cost_index,omitempty"`
	// Pricing enables cost reporting; without it usage is "unpriced".
	Pricing *ModelPricing `json:"pricing,omitempty"`
	// Aliases are alternative names accepted wherever a model is named.
	Aliases []string `json:"aliases,omitempty"`
	// CacheControl overrides the provider's cacheControl for this model
	// (openai providers): "auto", true or false.
	CacheControl AutoBool `json:"cache_control,omitempty"`
}

// ModelPricing is a price list in USD per million tokens. Omitted cache
// prices default, on an anthropic provider, to the Anthropic API's
// factors of the input price (read 0.1, five-minute write 1.25, one-hour
// write 2) and, on any other provider, to the input price (the one-hour
// write to the five-minute write).
type ModelPricing struct {
	InputPerMTok      float64  `json:"input_per_mtok"`
	OutputPerMTok     float64  `json:"output_per_mtok"`
	CacheReadPerMTok  *float64 `json:"cache_read_per_mtok,omitempty"`
	CacheWritePerMTok *float64 `json:"cache_write_per_mtok,omitempty"`
	// CacheWrite1hPerMTok prices cache writes with the one-hour lifetime.
	CacheWrite1hPerMTok *float64 `json:"cache_write_1h_per_mtok,omitempty"`
	// Multiplier scales every rate (contracted or discounted prices,
	// SESS-27); unset means 1. It must be positive.
	Multiplier *float64 `json:"multiplier,omitempty"`
}

// ValidateModels checks one provider's model list and fallback model.
// providerNames are the configured provider names (for "provider/model"
// fallback references).
func ValidateModels(provider, defaultModel string, models []ModelConfig, fallback string, providerNames map[string]bool) error {
	names := map[string]string{} // id or alias -> owning id
	for i, m := range models {
		if strings.TrimSpace(m.ID) == "" {
			return fmt.Errorf("provider %q: models[%d]: id is required", provider, i)
		}
		if err := validModelName(m.ID); err != nil {
			return fmt.Errorf("provider %q: models[%d]: %w", provider, i, err)
		}
		if prev, dup := names[m.ID]; dup {
			return fmt.Errorf("provider %q: model name %q is used twice (by %q)", provider, m.ID, prev)
		}
		names[m.ID] = m.ID
		if m.ContextWindow < 0 || m.MaxOutput < 0 {
			return fmt.Errorf("provider %q: model %q: context_window and max_output must not be negative", provider, m.ID)
		}
		switch m.ThinkingMode {
		case "", "adaptive", "budget":
		default:
			return fmt.Errorf("provider %q: model %q: thinking_mode must be adaptive or budget", provider, m.ID)
		}
		if p := m.Pricing; p != nil {
			for label, v := range map[string]*float64{
				"input_per_mtok": &p.InputPerMTok, "output_per_mtok": &p.OutputPerMTok,
				"cache_read_per_mtok": p.CacheReadPerMTok, "cache_write_per_mtok": p.CacheWritePerMTok,
				"cache_write_1h_per_mtok": p.CacheWrite1hPerMTok,
			} {
				if v != nil && *v < 0 {
					return fmt.Errorf("provider %q: model %q: pricing.%s must not be negative", provider, m.ID, label)
				}
			}
			if p.Multiplier != nil && !(*p.Multiplier > 0) {
				return fmt.Errorf("provider %q: model %q: pricing.multiplier must be positive", provider, m.ID)
			}
		}
	}
	for _, m := range models {
		for _, a := range m.Aliases {
			if err := validModelName(a); err != nil {
				return fmt.Errorf("provider %q: model %q: alias: %w", provider, m.ID, err)
			}
			if prev, dup := names[a]; dup {
				return fmt.Errorf("provider %q: alias %q of model %q collides with model %q", provider, a, m.ID, prev)
			}
			names[a] = m.ID
		}
	}
	if fallback != "" {
		if err := validModelName(fallback); err != nil {
			return fmt.Errorf("provider %q: fallback_model: %w", provider, err)
		}
		target, name := provider, fallback
		if i := strings.Index(fallback, "/"); i > 0 && providerNames[fallback[:i]] {
			target, name = fallback[:i], fallback[i+1:]
		}
		if name == "" {
			return fmt.Errorf("provider %q: fallback_model %q names no model", provider, fallback)
		}
		if target == provider {
			owner := name
			if id, ok := names[name]; ok {
				owner = id
			}
			def := defaultModel
			if id, ok := names[defaultModel]; ok {
				def = id
			}
			if owner == def {
				return fmt.Errorf("provider %q: fallback_model must differ from the default model", provider)
			}
		}
	}
	return nil
}

func validModelName(s string) error {
	if s == "" || len(s) > 256 || strings.ContainsAny(s, " \n\r\t") {
		return fmt.Errorf("invalid model name %q", s)
	}
	return nil
}
