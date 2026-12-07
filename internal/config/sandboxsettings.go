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

// sandboxStored lists the keys of Claude Code's sandbox schema (2.1.337)
// that sxh's sandbox has no function for yet, by object: they are valid
// in a settings file and are not applied (the settings reference lists
// them as stored), so a file written for Claude Code starts the daemon.
var sandboxStored = map[string][]string{
	"": {"credentials", "windows", "ignoreViolations", "enableWeakerNestedSandbox", "allowNestedUserNamespaces",
		"enableWeakerNetworkIsolation", "allowAppleEvents", "allowManagedExcludedCommandsOnly", "ripgrep", "socatPath"},
	"network": {"strictAllowlist", "allowManagedDomainsOnly", "allowUnixSockets", "allowAllUnixSockets",
		"allowLocalBinding", "allowMachLookup", "httpProxyPort", "socksProxyPort", "tlsTerminate"},
	"filesystem": {"denyWrite", "denyRead", "allowRead", "allowManagedReadPathsOnly", "disabled"},
}

// SandboxStoredKeys returns the sandbox keys that are accepted and not
// applied, as dotted paths under "sandbox".
func SandboxStoredKeys() []string {
	var out []string
	for _, obj := range []string{"", "network", "filesystem"} {
		for _, k := range sandboxStored[obj] {
			out = append(out, joinPath(joinPath(KeySandbox, obj), k))
		}
	}
	return out
}

// dropStored removes the stored-only keys of one sandbox object.
func dropStored(keys []string, values map[string]json.RawMessage, obj string) []string {
	kept := keys[:0:0]
	for _, k := range keys {
		stored := false
		for _, name := range sandboxStored[obj] {
			if k == name {
				stored = true
				break
			}
		}
		if stored {
			delete(values, k)
			continue
		}
		kept = append(kept, k)
	}
	return kept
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
	keys = dropStored(keys, values, "")
	for _, obj := range []string{"network", "filesystem"} {
		sub, ok := values[obj]
		if !ok || isNull(sub) {
			continue
		}
		sk, sv, err := orderedObject(sub)
		if err != nil {
			return fmt.Errorf("sandbox.%s: must be an object", obj)
		}
		values[obj] = encodeObject(dropStored(sk, sv, obj), sv)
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
