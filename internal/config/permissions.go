package config

import "fmt"

// Permissions configures the policy engine. Owned by the permissions
// workstream after Phase 0 (add fields here, not in config.go).
type Permissions struct {
	DefaultEffect string       `json:"default_effect"` // allow|deny|ask
	Rules         []RuleConfig `json:"rules"`
}

// RuleConfig maps tool-name patterns to an effect.
type RuleConfig struct {
	Tools  []string `json:"tools"`
	Effect string   `json:"effect"` // allow|deny|ask
}

func validatePermissions(c *Config) error {
	if !validEffects[c.Permissions.DefaultEffect] {
		return fmt.Errorf("config: permissions.default_effect must be allow|deny|ask")
	}
	for i, r := range c.Permissions.Rules {
		if len(r.Tools) == 0 {
			return fmt.Errorf("config: permissions rule %d lists no tools", i)
		}
		if !validEffects[r.Effect] {
			return fmt.Errorf("config: permissions rule %d has invalid effect %q", i, r.Effect)
		}
	}
	return nil
}
