package plugins

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Plugin monitors (BG-20, Claude Code's monitors/monitors.json): each
// entry is a background watch the daemon starts for a session, without
// a permission prompt (the plugin is enabled), and whose stdout lines
// reach the agent like a Monitor tool's.

// KindMonitor is a plugin monitor component.
const KindMonitor = "monitor"

// Monitor "when" values.
const (
	// WhenAlways (the default) starts the monitor when the session starts
	// and again when the plugins are reloaded.
	WhenAlways = "always"
	// WhenSkillPrefix + "<skill>" starts it the first time the plugin's
	// skill is used in the session.
	WhenSkillPrefix = "on-skill-invoke:"
)

// MonitorDecl is one monitors.json entry.
type MonitorDecl struct {
	// Name is unique within the plugin (re-arming dedupes on it).
	Name string `json:"name"`
	// Command runs in the session's workspace; ${CLAUDE_PLUGIN_ROOT} /
	// ${SXH_PLUGIN_ROOT} are replaced with the plugin directory.
	Command     string `json:"command"`
	Description string `json:"description"`
	// When is "always" (default) or "on-skill-invoke:<skill>".
	When string `json:"when,omitempty"`
}

// Skill returns the skill an on-skill-invoke monitor waits for
// (namespaced "<plugin>:<skill>"), or "".
func (d MonitorDecl) Skill(plugin string) string {
	s, ok := strings.CutPrefix(d.When, WhenSkillPrefix)
	if !ok {
		return ""
	}
	if !strings.Contains(s, ":") {
		s = plugin + ":" + s
	}
	return s
}

// parseMonitors reads a monitors.json document: an array of entries, or
// an object with a "monitors" array.
func parseMonitors(b []byte, dir string) ([]MonitorDecl, []string) {
	var list []MonitorDecl
	if err := json.Unmarshal(b, &list); err != nil {
		var wrapped struct {
			Monitors []MonitorDecl `json:"monitors"`
		}
		if err2 := json.Unmarshal(b, &wrapped); err2 != nil || wrapped.Monitors == nil {
			return nil, []string{"invalid JSON: want an array of {name, command, description, when?}"}
		}
		list = wrapped.Monitors
	}
	var out []MonitorDecl
	var probs []string
	seen := map[string]bool{}
	for i, d := range list {
		d.Name, d.Command, d.Description, d.When = strings.TrimSpace(d.Name), strings.TrimSpace(d.Command), strings.TrimSpace(d.Description), strings.TrimSpace(d.When)
		switch {
		case d.Name == "":
			probs = append(probs, fmt.Sprintf("entry %d: name is required", i+1))
			continue
		case seen[d.Name]:
			probs = append(probs, fmt.Sprintf("%s: duplicate name", d.Name))
			continue
		case d.Command == "":
			probs = append(probs, fmt.Sprintf("%s: command is required", d.Name))
			continue
		case d.Description == "":
			probs = append(probs, fmt.Sprintf("%s: description is required", d.Name))
			continue
		case d.When == "":
			d.When = WhenAlways
		case d.When == WhenAlways:
		case strings.HasPrefix(d.When, WhenSkillPrefix) && len(d.When) > len(WhenSkillPrefix):
		default:
			probs = append(probs, fmt.Sprintf("%s: when must be %q or %q<skill>", d.Name, WhenAlways, WhenSkillPrefix))
			continue
		}
		seen[d.Name] = true
		d.Command = substRoot(d.Command, dir)
		out = append(out, d)
	}
	return out, probs
}
