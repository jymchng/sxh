package app

import (
	"os"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// AgentViewOff says why the agent view (the hub: `sxh agents`, /hub,
// double ←, --bg) is turned off, or "" when it is on. As Claude Code
// 2.1.337: the disableAgentView setting or CLAUDE_CODE_DISABLE_AGENT_VIEW
// (SXH_DISABLE_AGENT_VIEW).
func AgentViewOff(v *prefs.Values, getenv func(string) string) string {
	// Either name of the pair, the SXH_ one first (Claude Code: "is
	// disabled by CLAUDE_CODE_DISABLE_AGENT_VIEW").
	for _, n := range envx.Names("CLAUDE_CODE_DISABLE_AGENT_VIEW") {
		if e := getenv(n); e != "" && e != "0" && e != "false" {
			return "is disabled by " + n
		}
	}
	if v.Bool(prefs.DisableAgentView, false) {
		return "is disabled by the 'disableAgentView' setting"
	}
	return ""
}

func (m *Model) agentViewOff() string { return AgentViewOff(m.prefs, os.Getenv) }

// ApplyCommandSwitches turns off the commands Claude Code's switch
// variables hide: DISABLE_DOCTOR_COMMAND leaves /doctor out ("Unknown
// command: /doctor"). The variable is read from the user settings' env,
// then the process environment.
func ApplyCommandSwitches(v *prefs.Values) {
	m := &Model{prefs: v}
	commands.SetDisabled("doctor", m.ccEnvTrue("DISABLE_DOCTOR_COMMAND"))
}
