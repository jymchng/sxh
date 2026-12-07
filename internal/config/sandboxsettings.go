package config

import (
	"encoding/json"
	"fmt"
)

// The top-level "sandbox" key of a settings file has Claude Code's key
// names. They are the camelCase forms of the Sandbox fields, except the
// ones listed here.
var sandboxNames = map[string]string{
	// settings file -> Sandbox JSON tag
	"autoAllowBashIfSandboxed": "auto_allow",
}

// applySandboxSettings reads the "sandbox" object of a settings
// document into cfg.Sandbox.
func applySandboxSettings(cfg *Config, raw json.RawMessage) error {
	if isNull(raw) {
		return nil
	}
	keys, values, err := orderedObject(raw)
	if err != nil {
		return fmt.Errorf("sandbox: must be an object")
	}
	for i, k := range keys {
		if tag, ok := sandboxNames[k]; ok {
			if _, dup := values[tag]; dup {
				return fmt.Errorf("sandbox.%s: set twice (also as %q)", k, tag)
			}
			values[tag] = values[k]
			delete(values, k)
			keys[i] = tag
		}
	}
	return decodeInto(encodeObject(keys, values), &cfg.Sandbox, KeySandbox)
}
