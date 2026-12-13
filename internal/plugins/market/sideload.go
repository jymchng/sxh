package market

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/settings"
)

// KeyDisableSideloadFlags is the managed setting that turns off the
// command-line ways of loading plugins, agents and MCP servers that no
// settings file approved (Claude Code 2.1.337 `PN`): --plugin-dir,
// --plugin-url, --agents and a non-SDK --mcp-config.
const KeyDisableSideloadFlags = "disableSideloadFlags"

// SideloadFlagsDisabled reports whether the managed settings set
// disableSideloadFlags.
func SideloadFlagsDisabled() bool {
	return NewFileSettings("").ManagedBool(KeyDisableSideloadFlags)
}

// ManagedBool returns a boolean key of the managed settings (false when
// unset or not a boolean).
func (f *FileSettings) ManagedBool(key string) bool {
	p := f.path(ScopeManaged)
	if p == "" {
		return false
	}
	raw, ok, err := settings.Member(p, key)
	if err != nil || !ok {
		return false
	}
	var v bool
	_ = json.Unmarshal(raw, &v)
	return v
}

// SideloadFlagsMessage is Claude Code's refusal of the named flags
// (`Y4t`): "--plugin-dir is disabled by your organization's managed
// settings (disableSideloadFlags). …".
func SideloadFlagsMessage(flags ...string) string {
	verb := "is"
	if len(flags) > 1 {
		verb = "are"
	}
	return strings.Join(flags, ", ") + " " + verb + " disabled by your organization's managed settings (disableSideloadFlags). " +
		"Plugins, custom agents, and MCP servers can only be loaded from sources your administrator has approved. " +
		"Ask your administrator to remove disableSideloadFlags from managed settings, or use an approved marketplace / settings file instead."
}
