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
// that sxh's sandbox has no function for, by object: they are valid in a
// settings file and are not applied (the settings reference lists them
// as stored), so a file written for Claude Code starts the daemon.
// "windows" configures a platform sxh does not run on; "ripgrep" and
// "socatPath" name programs sxh's sandbox does not use. "credentials" is
// read apart (SandboxCredentials). "allowNewRepositories" (2.1.346) is a
// macOS switch of Claude Code's sandbox, which otherwise keeps a
// command from creating a .git folder in the project; sxh's sandbox
// protects only the .git/hooks and .git/config of the session's own
// roots, so cloning or creating a repository inside the project works
// with or without it.
var sandboxStored = map[string][]string{
	"": {"credentials", "windows", "ripgrep", "socatPath", "allowNewRepositories"},
}

// SandboxStoredKeys returns the sandbox keys that are accepted and not
// applied, as dotted paths under "sandbox".
func SandboxStoredKeys() []string {
	var out []string
	for _, obj := range []string{"", "network", "filesystem"} {
		at := KeySandbox
		if obj != "" {
			at = joinPath(at, obj)
		}
		for _, k := range sandboxStored[obj] {
			out = append(out, joinPath(at, k))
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
	if cr, ok := values["credentials"]; ok && !isNull(cr) {
		var c SandboxCredentials
		if err := json.Unmarshal(cr, &c); err != nil {
			return fmt.Errorf("sandbox.credentials: %v", err)
		}
		cfg.Sandbox.Credentials = c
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
		if obj == "network" {
			sk = takeNetworkRules(cfg, sk, sv)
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

// SandboxWith returns base with the "sandbox" object of a settings
// document applied (Claude Code's keys): a scalar set there wins, a list
// there is added to base's (Claude Code merges settings lists by
// concatenation). base is not changed.
func SandboxWith(base Sandbox, raw json.RawMessage) (Sandbox, error) {
	cfg := Config{Sandbox: base}
	lists := func(s *Sandbox) []*[]string {
		return []*[]string{
			&s.ExcludedCommands, &s.Network.AllowedDomains, &s.Network.DeniedDomains, &s.Network.AskDomains, &s.Network.AllowUnixSockets,
			&s.Network.AllowMachLookup, &s.Filesystem.AllowWrite, &s.Filesystem.DenyWrite, &s.Filesystem.DenyRead,
			&s.Filesystem.AllowRead,
		}
	}
	for _, l := range lists(&cfg.Sandbox) {
		*l = nil
	}
	cfg.Sandbox.IgnoreViolations = nil
	cfg.Sandbox.Filesystem.Ask, cfg.Sandbox.Filesystem.Allow, cfg.Sandbox.Filesystem.Deny = nil, nil, nil
	cfg.Sandbox.Credentials = SandboxCredentials{}
	if err := applySandboxSettings(&cfg, raw); err != nil {
		return base, err
	}
	out := cfg.Sandbox
	from, to := lists(&base), lists(&out)
	for i := range to {
		*to[i] = UnionStrings(*from[i], *to[i])
	}
	if len(base.IgnoreViolations) > 0 {
		merged := map[string][]string{}
		for k, v := range base.IgnoreViolations {
			merged[k] = v
		}
		for k, v := range out.IgnoreViolations {
			merged[k] = UnionStrings(merged[k], v)
		}
		out.IgnoreViolations = merged
	}
	out.Filesystem.Ask = append(append(SandboxAskList(nil), base.Filesystem.Ask...), out.Filesystem.Ask...)
	out.Filesystem.Allow = UnionStrings(base.Filesystem.Allow, out.Filesystem.Allow)
	out.Filesystem.Deny = append(append(SandboxDenyList(nil), base.Filesystem.Deny...), out.Filesystem.Deny...)
	out.Credentials.Files = append(append([]SandboxCredentialFile(nil), base.Credentials.Files...), out.Credentials.Files...)
	out.Credentials.EnvVars = append(append([]SandboxCredentialEnv(nil), base.Credentials.EnvVars...), out.Credentials.EnvVars...)
	return out, nil
}

// UnionStrings is a then the elements of b not in a.
func UnionStrings(a, b []string) []string {
	if len(b) == 0 {
		return a
	}
	out := append([]string(nil), a...)
	seen := map[string]bool{}
	for _, v := range a {
		seen[v] = true
	}
	for _, v := range b {
		if !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	return out
}

// sandboxUnreadable ends the error of a "sandbox" setting that cannot
// be read. Claude Code 2.1.358 starts without such a setting
// (oddsettings/sandbox-bad); sxh refuses to start, so that a typo never
// leaves commands running outside the sandbox the file asks for, and
// says so.
const sandboxUnreadable = `sxh does not start with a "sandbox" setting it cannot read, because dropping it could leave commands running outside the sandbox you asked for. Correct it or remove it, then start sxh again`
