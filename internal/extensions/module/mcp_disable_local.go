package extmodule

import (
	"encoding/json"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/mcp/mcpsettings"
	"github.com/sxh-io/sxh/internal/settings"
)

// disableLocalMcpServers as Claude Code 2.1.337 reads it: when an
// administrator's managed settings (the managed file and its drop-ins,
// not --managed-settings) set it to true, a stdio server other than a
// managed-mcp.json entry with no ${VAR} reference loads only if the
// allowedMcpServers of the highest administrator source that sets one
// admits it. No such list admits nothing.

const keyDisableLocalMCP = "disableLocalMcpServers"

// localMCPGate returns the check of disableLocalMcpServers, or nil when
// no administrator source turns it on.
func localMCPGate(snap *settings.Snapshot) func(mcp.Resolved) bool {
	if snap == nil {
		return nil
	}
	on, allowSet := false, false
	var allowed []mcp.PolicyEntry
	// Files are highest precedence first.
	for _, f := range snap.Files {
		if f.File == nil || f.Scope != settings.ScopeManaged || !f.Loaded || !f.Exists || f.SyntaxError || f.Path == settings.ParentPath {
			continue
		}
		var doc map[string]json.RawMessage
		if json.Unmarshal(f.Data(), &doc) != nil {
			continue
		}
		var v bool
		if raw, ok := doc[keyDisableLocalMCP]; ok && json.Unmarshal(raw, &v) == nil && v {
			on = true
		}
		if raw, ok := doc[mcpsettings.KeyAllowed]; ok && !allowSet {
			var items []json.RawMessage
			if json.Unmarshal(raw, &items) == nil {
				allowSet = true
				for _, it := range items {
					var e mcp.PolicyEntry
					if json.Unmarshal(it, &e) == nil && e.Valid() {
						allowed = append(allowed, e)
					}
				}
			}
		}
	}
	if !on {
		return nil
	}
	policy := mcp.Policy{Allowed: allowed, AllowedSet: true}
	return func(s mcp.Resolved) bool {
		if s.URL != "" || (s.Scope == mcp.ScopeEnterprise && !s.ExpandedFromEnv) {
			return true
		}
		return policy.Allows(s.Name, s.ServerConfig)
	}
}
