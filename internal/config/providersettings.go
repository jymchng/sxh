package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"strings"
	"time"
)

// Model providers in a settings file.
//
// Claude Code talks to one API, selected by environment variables. sxh
// talks to as many providers as the user names, each with its own
// endpoint, credentials and models (an owner decision, recorded in
// docs/differences-from-cc.md). They live under the top-level key
// "providers" of a settings file, by name:
//
//	"model": "work/gpt-6-luna",
//	"providers": {
//	  "work": {
//	    "type": "openai",
//	    "baseUrl": "https://llm.example.com/v1",
//	    "apiKeyEnv": "WORK_LLM_KEY",
//	    "discoverModels": true,
//	    "models": ["gpt-6-luna", {"id": "gpt-6-terra", "aliases": ["terra"]}]
//	  }
//	}
//
// A provider's models come from its "models" list, from the endpoint's
// GET /v1/models ("discoverModels"), or from both; "allowedModels"
// restricts either to the names (or * patterns) it lists. "model" at the
// top level names the default: "provider/model", "provider/" (that
// provider's own default), an alias, or a model id.

// applyProviderSettings reads the "providers" object of a settings
// document into cfg.Providers.Registry and returns the provider names in
// document order. probe marks the check of a single source, which may
// hold only part of a provider.
func applyProviderSettings(cfg *Config, raw json.RawMessage, probe bool) ([]string, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, nil
	}
	names, entries, err := orderedObject(raw)
	if err != nil {
		return nil, fmt.Errorf("providers: must be an object of providers by name")
	}
	if cfg.Providers.Registry == nil {
		cfg.Providers.Registry = map[string]ProviderConfig{}
	}
	for _, name := range names {
		where := "providers." + name
		if err := validProviderName(name); err != nil {
			return nil, fmt.Errorf("%s: %w", where, err)
		}
		entry, err := expandModelNames(entries[name])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", where, err)
		}
		var pc ProviderConfig
		if err := decodeInto(entry, &pc, where); err != nil {
			return nil, err
		}
		if pc.Type == "" {
			if probe {
				// A higher source may change one key of a provider that a
				// lower one defines.
				continue
			}
			return nil, fmt.Errorf("%s: type is required (openai, anthropic or fake)", where)
		}
		cfg.Providers.Registry[name] = withProviderDefaults(pc)
	}
	return names, nil
}

// validProviderName keeps provider names usable in "provider/model".
func validProviderName(name string) error {
	if name == "" || len(name) > 64 || strings.ContainsAny(name, "/ \t\r\n") {
		return fmt.Errorf("a provider name is 1 to 64 characters without spaces or \"/\"")
	}
	return nil
}

// expandModelNames lets "models" list a model by its id alone:
// ["gpt-6-luna", {"id": "gpt-6-terra"}].
func expandModelNames(entry json.RawMessage) (json.RawMessage, error) {
	keys, values, err := orderedObject(entry)
	if err != nil {
		return nil, fmt.Errorf("must be an object")
	}
	raw, ok := values["models"]
	if !ok {
		return entry, nil
	}
	var items []json.RawMessage
	if err := json.Unmarshal(raw, &items); err != nil {
		return nil, fmt.Errorf("models: must be a list")
	}
	for i, it := range items {
		var id string
		if json.Unmarshal(it, &id) == nil {
			b, _ := json.Marshal(map[string]string{"id": id})
			items[i] = b
		}
	}
	b, err := json.Marshal(items)
	if err != nil {
		return nil, err
	}
	values["models"] = b
	return encodeObject(keys, values), nil
}

// withProviderDefaults fills what a provider entry may leave out.
func withProviderDefaults(pc ProviderConfig) ProviderConfig {
	if pc.Timeout == 0 {
		switch pc.Type {
		case "openai", "anthropic":
			pc.Timeout = Duration(10 * time.Minute)
		default:
			pc.Timeout = Duration(60 * time.Second)
		}
	}
	if pc.Model == "" && len(pc.Models) > 0 {
		pc.Model = pc.Models[0].ID
	}
	if pc.Model == "" && pc.Type == "fake" {
		pc.Model = "sxh-fake-1"
	}
	return pc
}

// settleDefaultModel applies the top-level "model" of the settings to
// the provider configuration: it selects the default provider and that
// provider's model. order lists the providers in document order.
func settleDefaultModel(cfg *Config, model string, order []string) {
	reg := cfg.Providers.Registry
	if len(reg) == 0 {
		return
	}
	set := func(provider, model string) {
		cfg.Providers.Default = provider
		if model != "" {
			pc := reg[provider]
			pc.Model = model
			reg[provider] = pc
		}
	}
	if model != "" {
		if i := strings.Index(model, "/"); i > 0 {
			if _, ok := reg[model[:i]]; ok {
				set(model[:i], model[i+1:])
				return
			}
		}
		// A model id or an alias: the first provider that lists it.
		candidates := order
		if cfg.Providers.Default != "" {
			candidates = append([]string{cfg.Providers.Default}, order...)
		}
		for _, name := range candidates {
			if pc, ok := reg[name]; ok && pc.Lists(model) {
				set(name, model)
				return
			}
		}
	}
	if cfg.Providers.Default == "" && len(order) > 0 {
		cfg.Providers.Default = order[0]
	}
	if model != "" && cfg.Providers.Default != "" {
		if _, ok := reg[cfg.Providers.Default]; ok {
			set(cfg.Providers.Default, model)
		}
	}
}

// Lists reports whether the provider's configuration names the model, by
// id or alias.
func (p ProviderConfig) Lists(model string) bool {
	if model == "" {
		return false
	}
	if p.Model == model {
		return true
	}
	for _, m := range p.Models {
		if m.ID == model {
			return true
		}
		for _, a := range m.Aliases {
			if a == model {
				return true
			}
		}
	}
	return false
}

// ModelAllowed reports whether the provider's allow list admits a model
// id. Without a list every model is allowed. An entry is an id or a
// pattern with * (any run of characters) and ? (one character).
func (p ProviderConfig) ModelAllowed(id string) bool {
	return MatchModelPatterns(p.AllowedModels, id)
}

// MatchModelPatterns reports whether id matches one of patterns (true
// for an empty list).
func MatchModelPatterns(patterns []string, id string) bool {
	if len(patterns) == 0 {
		return true
	}
	for _, pat := range patterns {
		if pat == id {
			return true
		}
		// Model ids may contain "/" (gateway routes), which path.Match
		// does not let * cross: match on a form without it.
		if ok, err := path.Match(strings.ReplaceAll(pat, "/", "\x01"), strings.ReplaceAll(id, "/", "\x01")); err == nil && ok {
			return true
		}
	}
	return false
}
