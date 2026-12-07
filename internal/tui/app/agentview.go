package app

import (
	"os"

	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// AgentViewOff says why the agent view (the hub: `sxh agents`, /hub,
// double ←, --bg) is turned off, or "" when it is on. As Claude Code
// 2.1.337: the disableAgentView setting or SXH_DISABLE_AGENT_VIEW.
func AgentViewOff(v *prefs.Values, getenv func(string) string) string {
	if e := getenv("SXH_DISABLE_AGENT_VIEW"); e != "" && e != "0" && e != "false" {
		return "is disabled by SXH_DISABLE_AGENT_VIEW"
	}
	if v.Bool(prefs.DisableAgentView, false) {
		return "is disabled by the 'disableAgentView' setting"
	}
	return ""
}

func (m *Model) agentViewOff() string { return AgentViewOff(m.prefs, os.Getenv) }
