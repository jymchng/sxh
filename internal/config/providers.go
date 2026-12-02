package config

import "fmt"

// Providers configures model providers; secrets come from environment
// variables referenced by name (APIKeyEnv), never from config files.
type Providers struct {
	Default  string                    `json:"default"`
	Registry map[string]ProviderConfig `json:"registry"`
}

// ProviderConfig describes one provider adapter instance. Owned by the
// models/usage workstream after Phase 0 (add fields here, not in
// config.go).
type ProviderConfig struct {
	Type      string   `json:"type"` // fake|openai|anthropic
	Model     string   `json:"model"`
	BaseURL   string   `json:"base_url"`
	APIKeyEnv string   `json:"api_key_env"`
	Timeout   Duration `json:"timeout"`
	// ScriptPath (type fake only) loads a JSON fake-provider script; the
	// file is re-read when it changes. The environment variable
	// SXH_FAKE_SCRIPT supplies a path when this is empty.
	ScriptPath string `json:"script_path,omitempty"`
}

func validateProviders(c *Config) error {
	if c.Providers.Default == "" || len(c.Providers.Registry) == 0 {
		return fmt.Errorf("config: providers.default and at least one provider are required")
	}
	if _, ok := c.Providers.Registry[c.Providers.Default]; !ok {
		return fmt.Errorf("config: default provider %q is not defined", c.Providers.Default)
	}
	seen := map[string]bool{}
	for name, p := range c.Providers.Registry {
		switch p.Type {
		case "fake", "openai", "anthropic":
		default:
			return fmt.Errorf("config: provider %q has unsupported type %q", name, p.Type)
		}
		if p.Model == "" {
			return fmt.Errorf("config: provider %q requires a model", name)
		}
		if (p.Type == "openai" || p.Type == "anthropic") && p.APIKeyEnv == "" {
			return fmt.Errorf("config: provider %q of type %s requires api_key_env", name, p.Type)
		}
		if p.ScriptPath != "" && p.Type != "fake" {
			return fmt.Errorf("config: provider %q: script_path is only valid for type fake", name)
		}
		seen[p.Type] = true
	}
	if !seen["fake"] {
		return fmt.Errorf("config: the deterministic fake provider must remain configured")
	}
	return nil
}
