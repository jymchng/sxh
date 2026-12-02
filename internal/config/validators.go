package config

import (
	"fmt"
	"sort"
	"sync"
)

// Validator checks one configuration area. It runs after the core checks
// in Config.Validate and must not mutate the configuration.
type Validator func(*Config) error

var (
	validatorsMu sync.RWMutex
	validators   = map[string]Validator{}
)

// RegisterValidator installs an area validator under a unique name
// (conventionally the JSON key of the area, e.g. "hooks"). Call it from
// an init() in config/<area>.go. Registering the same name again replaces
// the previous validator.
func RegisterValidator(name string, v Validator) {
	if name == "" || v == nil {
		return
	}
	validatorsMu.Lock()
	defer validatorsMu.Unlock()
	validators[name] = v
}

// runValidators executes the registered validators in name order so the
// first reported problem is deterministic.
func runValidators(c *Config) error {
	validatorsMu.RLock()
	names := make([]string, 0, len(validators))
	for n := range validators {
		names = append(names, n)
	}
	vs := make(map[string]Validator, len(validators))
	for n, v := range validators {
		vs[n] = v
	}
	validatorsMu.RUnlock()
	sort.Strings(names)
	for _, n := range names {
		if err := vs[n](c); err != nil {
			return fmt.Errorf("config: %s: %w", n, err)
		}
	}
	return nil
}
