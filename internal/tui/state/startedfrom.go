package state

import (
	"encoding/json"
	"strings"
)

// MetaStartedFrom is the session metadata key that says where a session
// was started; StartedFromAgents is the agents view's dispatch input.
const (
	MetaStartedFrom   = "started_from"
	StartedFromAgents = "agents_view"
)

// ownAgent is the built-in agent the agents view starts its tasks as.
// Claude Code names it "claude" and writes that name; sxh writes its own
// (owner decision, OWN-129).
const ownAgent, ownAgentShown = "claude", "sxh"

// SessionAgent is the agent a session runs as, as the terminal names
// it: the agent of `--agent <name>` (the "agent" entry of the session's
// own settings), or
// "sxh" for a session the agents view started and for the built-in
// agent Claude Code calls "claude"; "" for a session without an agent.
//
// Claude Code 2.1.358 (live, captures cc-2.1.358/session-marks): the
// header's third row reads `@<agent> · <folder>` and the prompt's rule
// ends with the agent's name until the session has a name. This holds
// for `claude --agent rev` in the foreground, `claude --bg --agent rev`,
// a task typed in the agents view (the agent "claude") and `@rev task`
// typed there; a `--bg` job without an agent and a session moved with
// /background or ← have neither.
func SessionAgent(s SessionInfo) string {
	// The session's own settings (its flag scope, kept by the daemon as
	// the "settings" entry of its config) hold --agent: whoever attaches
	// reads the same.
	var own struct {
		Agent string `json:"agent"`
	}
	if raw := s.Config["settings"]; raw != "" {
		_ = json.Unmarshal([]byte(raw), &own)
	}
	switch a := strings.TrimSpace(own.Agent); {
	case a == ownAgent:
		return ownAgentShown
	case a != "":
		return a
	case s.Metadata[MetaStartedFrom] == StartedFromAgents:
		return ownAgentShown
	}
	return ""
}

// HeaderMark is what the header names before the folder: "@" and the
// session's agent ("@sxh" for a session the agents view started), ""
// for a session without an agent.
func HeaderMark(s SessionInfo) string {
	if a := SessionAgent(s); a != "" {
		return "@" + a
	}
	return ""
}
