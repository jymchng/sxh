package settings

import "encoding/json"

// Surfaces of strictPluginOnlyCustomization.
const (
	StrictSkills = "skills"
	StrictAgents = "agents"
	StrictHooks  = "hooks"
	StrictMCP    = "mcp"
)

// StrictPluginOnly reports whether the managed settings lock a
// customization surface to plugins and managed sources
// (strictPluginOnlyCustomization, managed settings only): true locks
// every surface, a list the surfaces it names. As in Claude Code, the
// user's, the project's and the local files' own skills, agents or
// hooks then do not load; plugins, the managed folder and the built-in
// ones do.
func (s *Snapshot) StrictPluginOnly(surface string) bool {
	if s == nil {
		return false
	}
	e := s.Entry("strictPluginOnlyCustomization")
	if e == nil || !e.Set {
		return false
	}
	val := e.ByScope[ScopeManaged]
	if raw, ok := val.(json.RawMessage); ok {
		// A value the registry keeps as written (a union).
		var decoded any
		if json.Unmarshal(raw, &decoded) != nil {
			return false
		}
		val = decoded
	}
	switch v := val.(type) {
	case bool:
		return v
	case []string:
		for _, x := range v {
			if x == surface {
				return true
			}
		}
	case []any:
		for _, x := range v {
			if x == surface {
				return true
			}
		}
	}
	return false
}
