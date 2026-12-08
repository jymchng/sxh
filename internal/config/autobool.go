package config

import (
	"bytes"
	"encoding/json"
	"fmt"
)

// AutoBool is a setting that is "auto" (the default, also when absent),
// true or false: providers.<name>.cacheControl and promptCacheKey. In a
// settings file it is written as the JSON string "auto" or the JSON
// booleans true and false.
type AutoBool string

// AutoBool values. The empty value is AutoBoolAuto.
const (
	AutoBoolAuto  AutoBool = "auto"
	AutoBoolTrue  AutoBool = "true"
	AutoBoolFalse AutoBool = "false"
)

// IsAuto reports whether the setting leaves the decision to sxh.
func (a AutoBool) IsAuto() bool { return a == "" || a == AutoBoolAuto }

// Forced returns the forced value and true for true or false; false,
// false for auto.
func (a AutoBool) Forced() (on, forced bool) {
	switch a {
	case AutoBoolTrue:
		return true, true
	case AutoBoolFalse:
		return false, true
	}
	return false, false
}

// UnmarshalJSON reads "auto", true or false. Any other value is kept
// as it is written, for Valid to report with the key's name.
func (a *AutoBool) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	switch string(b) {
	case "null", `"auto"`:
		*a = AutoBoolAuto
	case "true":
		*a = AutoBoolTrue
	case "false":
		*a = AutoBoolFalse
	default:
		*a = AutoBool(truncateJSON(b))
	}
	return nil
}

// Valid reports whether the value is "auto", true or false.
func (a AutoBool) Valid() bool {
	switch a {
	case "", AutoBoolAuto, AutoBoolTrue, AutoBoolFalse:
		return true
	}
	return false
}

// check returns the error of an invalid value of key.
func (a AutoBool) check(key string) error {
	if a.Valid() {
		return nil
	}
	return fmt.Errorf("%s must be \"auto\", true or false, not %s", key, string(a))
}

// MarshalJSON writes "auto", true or false.
func (a AutoBool) MarshalJSON() ([]byte, error) {
	switch a {
	case AutoBoolTrue:
		return []byte("true"), nil
	case AutoBoolFalse:
		return []byte("false"), nil
	case "", AutoBoolAuto:
		return json.Marshal(string(AutoBoolAuto))
	}
	return json.Marshal(string(a))
}

func truncateJSON(b []byte) string {
	if len(b) > 40 {
		return string(b[:40]) + "…"
	}
	return string(b)
}

// Values of providers.<name>.promptCacheRetention (OpenAI's
// prompt_cache_retention).
var promptCacheRetentions = []string{"in_memory", "24h"}

// validatePromptCache checks the prompt caching keys of provider name.
func validatePromptCache(name string, p ProviderConfig) error {
	if err := p.CacheControl.check("cacheControl"); err != nil {
		return fmt.Errorf("config: provider %q: %w", name, err)
	}
	if err := p.PromptCacheKey.check("promptCacheKey"); err != nil {
		return fmt.Errorf("config: provider %q: %w", name, err)
	}
	for _, m := range p.Models {
		if err := m.CacheControl.check("cacheControl"); err != nil {
			return fmt.Errorf("config: provider %q: model %q: %w", name, m.ID, err)
		}
	}
	if r := p.PromptCacheRetention; r != "" {
		ok := false
		for _, v := range promptCacheRetentions {
			ok = ok || r == v
		}
		if !ok {
			return fmt.Errorf("config: provider %q: promptCacheRetention must be \"in_memory\" or \"24h\", not %q", name, r)
		}
	}
	switch p.MaxTokensField {
	case "", "auto", "max_tokens", "max_completion_tokens":
	default:
		return fmt.Errorf("config: provider %q: maxTokensField must be \"auto\", \"max_tokens\" or \"max_completion_tokens\", not %q", name, p.MaxTokensField)
	}
	if p.Type != "openai" && p.Type != "" {
		for _, k := range []struct {
			key string
			set bool
		}{
			{"cacheControl", !p.CacheControl.IsAuto()},
			{"promptCacheKey", !p.PromptCacheKey.IsAuto()},
			{"promptCacheRetention", p.PromptCacheRetention != ""},
			{"maxTokensField", p.MaxTokensField != "" && p.MaxTokensField != "auto"},
		} {
			if k.set {
				return fmt.Errorf("config: provider %q: %s needs an openai provider", name, k.key)
			}
		}
		for _, m := range p.Models {
			if !m.CacheControl.IsAuto() {
				return fmt.Errorf("config: provider %q: model %q: cacheControl needs an openai provider", name, m.ID)
			}
		}
	}
	return nil
}

// Ptr is nil for "auto", else a pointer to the forced value.
func (a AutoBool) Ptr() *bool {
	if on, forced := a.Forced(); forced {
		return &on
	}
	return nil
}

// ModelCacheControl maps the models (ids and aliases) that set their own
// cacheControl to its value.
func (p ProviderConfig) ModelCacheControl() map[string]bool {
	var out map[string]bool
	for _, m := range p.Models {
		on, forced := m.CacheControl.Forced()
		if !forced {
			continue
		}
		if out == nil {
			out = map[string]bool{}
		}
		out[m.ID] = on
		for _, a := range m.Aliases {
			out[a] = on
		}
	}
	return out
}
