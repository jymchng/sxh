package settings

import (
	"encoding/json"
	"strings"
)

// The SDK parent tier of Claude Code 2.1.337 (--managed-settings <json>,
// "Policy-tier settings JSON from a spawning parent process"): a
// session's inline managed settings. Claude Code keeps only what can
// restrict ("restrictive-only-filtered") and, governed by the admin
// tier's parentSettingsBehavior, either drops it ("first-wins", the
// default: the managed files are the only policy source) or merges it
// under them ("merge"). Without managed files it is the policy tier
// alone, still filtered.

// ParentPath names the inline managed layer in diagnostics and
// settings.get.
const ParentPath = "session managed settings (--managed-settings)"

// restrictiveLists are lists whose entries can only restrict.
var restrictiveLists = map[string]bool{
	"permissions.deny": true, "permissions.ask": true, "deniedModels": true, "availableModels": true,
	"blockedMarketplaces": true, "strictKnownMarketplaces": true, "autoMode.soft_deny": true, "autoMode.hard_deny": true,
	"sandbox.network.deniedDomains": true, "sandbox.network.deny": true, "sandbox.network.ask": true, "sandbox.filesystem.denyRead": true, "sandbox.filesystem.denyWrite": true, "sandbox.filesystem.deny": true, "sandbox.filesystem.ask": true,
	"allowedMcpServers": true, "deniedMcpServers": true, "allowedChannelPlugins": true,
}

// restrictiveScalar reports whether a scalar value at path can only
// restrict: a lock or a switch that turns something off, a ceiling, an
// exact match.
func restrictiveScalar(path string, v any) bool {
	last := path[strings.LastIndexByte(path, '.')+1:]
	switch path {
	case "maxEffortLevel":
		_, ok := v.(string)
		return ok
	case "availableModelsMatch":
		return v == "exact"
	case "enforceAvailableModels", "permissions.blockReadsOutsideWorkingDirectories", "permissions.blockWritesOutsideWorkingDirectories", "autoMode.classifyAllShell",
		"permissions.denyInsteadOfPrompting", "sandbox.enabled":
		return v == true
	case "useAutoModeDuringPlan", "enableArtifact", "enableWorkflows",
		// The sandbox switches whose false is the restrictive value
		// (Claude Code's sandbox lock family, config.RepairManagedSandbox).
		"sandbox.allowUnsandboxedCommands", "sandbox.autoAllowBashIfSandboxed", "sandbox.enableWeakerNestedSandbox",
		"sandbox.allowNestedUserNamespaces", "sandbox.allowNewRepositories", "sandbox.enableWeakerNetworkIsolation",
		"sandbox.allowAppleEvents", "sandbox.network.allowAllUnixSockets", "sandbox.network.allowLocalBinding":
		return v == false
	}
	switch {
	case strings.HasPrefix(last, "disable"):
		return v == true || v == "disable"
	case strings.HasPrefix(last, "allowManaged") && strings.HasSuffix(last, "Only"):
		return v == true
	case strings.HasPrefix(last, "strict"):
		return v == true
	}
	return false
}

// restrictiveOnly keeps the parts of a settings tree that can only
// restrict.
func restrictiveOnly(tree map[string]any, prefix string) map[string]any {
	out := map[string]any{}
	for k, v := range tree {
		path := k
		if prefix != "" {
			path = prefix + "." + k
		}
		if path == "parentSettingsBehavior" {
			continue
		}
		switch t := v.(type) {
		case map[string]any:
			if sub := restrictiveOnly(t, path); len(sub) > 0 {
				out[k] = sub
			}
		case []any, []string:
			if restrictiveLists[path] {
				out[k] = v
			}
		default:
			if restrictiveScalar(path, v) {
				out[k] = v
			}
		}
	}
	return out
}

// parentFile parses a session's inline managed settings, filtered.
func parentFile(text string) *File {
	f := Parse(ScopeManaged, ParentPath, []byte(text))
	if f.Rejected || f.Tree == nil {
		return f
	}
	data, err := json.Marshal(restrictiveOnly(f.Tree, ""))
	if err != nil {
		return f
	}
	g := Parse(ScopeManaged, ParentPath, data)
	g.Diagnostics = append(f.Diagnostics, g.Diagnostics...)
	return g
}

// parentBehavior is the admin tier's parentSettingsBehavior: the value
// of the highest managed file that sets it, "first-wins" by default.
func parentBehavior(admin []FileInfo) string {
	for _, fi := range admin {
		if !fi.Loaded || fi.File == nil {
			continue
		}
		if v, ok := fi.Values["parentSettingsBehavior"].(string); ok {
			return v
		}
	}
	return "first-wins"
}

// hasAdminTier reports whether a managed file contributes settings.
func hasAdminTier(admin []FileInfo) bool {
	for _, fi := range admin {
		if fi.Loaded && fi.File != nil && len(fi.Values) > 0 {
			return true
		}
	}
	return false
}
