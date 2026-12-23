package application

import (
	"context"
	"encoding/json"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// unavailableText is what Claude Code 2.1.354 adds to the error of a
// call to a tool the session does not offer (probes
// captures/cc-2.1.354/print/unavailable-tools.txt): a tool no subagent
// gets, one a background subagent does not get, and the tools that ask
// the user in a print run ("" for any other).
func (m *AgentsModule) unavailableText(ctx context.Context, info agent.TurnInfo, name string, _ json.RawMessage) string {
	sess, err := m.s.SessionGet(ctx, info.SessionID)
	if err != nil {
		return ""
	}
	head := "<tool_use_error>Error: No such tool available: " + name + ". " + name
	asks := name == "AskUserQuestion" || name == "EnterPlanMode" || name == "ExitPlanMode"
	switch {
	case sess.Kind == session.KindSubagent:
		switch name {
		case "AskUserQuestion", "EnterPlanMode", "ExitPlanMode", "ScheduleWakeup", "Workflow":
			return head + " is not available inside subagents. Complete the task with the tools provided and return findings to the orchestrator.</tool_use_error>"
		case "Agent", "ListAgents", "ReportFindings", "CronCreate", "CronDelete", "CronList":
			return head + " is not among the tools available here. Continue with the tools you have.</tool_use_error>"
		}
	case asks && (sess.Config[ConfigEntrypoint] == EntrypointHeadless || sess.Config[ConfigNonInteractive] == "true"):
		return head + " is disabled for this session, in subagents as well as here.</tool_use_error>"
	}
	return ""
}
