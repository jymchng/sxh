package application

import (
	"context"
	"encoding/json"
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/tools/ccdefs"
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
	disabled := head + " is disabled for this session, in subagents as well as here.</tool_use_error>"
	switch {
	case name == "Monitor" && m.sessionWithout(ctx, sess, "Bash") && !m.toolsLeaveOut(ctx, sess, name):
		// A deny of Bash takes Monitor with it; the answer names neither.
		return head + " is not among the tools available here. Continue with the tools you have.</tool_use_error>"
	case slices.Contains(ccdefs.Names(), name) && m.sessionWithout(ctx, sess, name):
		return disabled
	case name == "MarkChapter" && sess.Kind != session.KindSubagent && !providers.EnvTruthy(m.s.sessionLookup(ctx, sess), EnvEnableChapters):
		// Chapters are off for the session (Claude Code 2.1.358 without
		// CLAUDE_CODE_ENABLE_CHAPTERS, live, parity run
		// oddcli2/chapters-off).
		return disabled
	case name == builtin.ToolEndConversation && sess.Kind != session.KindSubagent:
		// Claude Code 2.1.358 without the server flag, and under -p with
		// it (live, captures/cc-2.1.358/flags/end-conversation.txt).
		return disabled
	case sess.Kind == session.KindSubagent && slices.Contains(ccdefs.Names(), name) && agentLeavesOut(sess.Config, name):
		// The agent's own definition leaves the tool out (its tools or
		// disallowedTools; 2.1.358, live, told/auto-agent-files).
		return head + " is not among the tools available here. Continue with the tools you have.</tool_use_error>"
	case sess.Kind == session.KindSubagent:
		switch name {
		case "AskUserQuestion", "EnterPlanMode", "ExitPlanMode", "ScheduleWakeup", "Workflow":
			return head + " is not available inside subagents. Complete the task with the tools provided and return findings to the orchestrator.</tool_use_error>"
		case "Agent", "ListAgents", "ReportFindings", "CronCreate", "CronDelete", "CronList":
			return head + " is not among the tools available here. Continue with the tools you have.</tool_use_error>"
		}
	case asks && (sess.Config[ConfigEntrypoint] == EntrypointHeadless || sess.Config[ConfigNonInteractive] == "true"):
		return disabled
	}
	return ""
}

// sessionWithout reports that the whole session goes without a tool:
// --tools leaves it out, or --disallowedTools or a deny rule on the whole
// tool takes it (2.1.354, live, zun).
func (m *AgentsModule) sessionWithout(ctx context.Context, sess *session.Session, name string) bool {
	root := m.s.rootSession(ctx, sess)
	if m.toolsLeaveOut(ctx, sess, name) {
		return true
	}
	if toolNameSet(root.Config[ConfigDisallowedTools])[name] {
		return true
	}
	sm := m.s.settingsMod()
	return sm != nil && len(sm.filterDenied(ctx, agent.TurnInfo{SessionID: root.ID, WorkspacePath: root.WorkspacePath}, []tools.Definition{{Name: name}})) == 0
}

// toolsLeaveOut reports that --tools does not name the tool.
func (m *AgentsModule) toolsLeaveOut(ctx context.Context, sess *session.Session, name string) bool {
	switch raw := strings.TrimSpace(m.s.rootSession(ctx, sess).Config[ConfigTools]); raw {
	case "", "default":
		return false
	case ToolsNone:
		return true
	default:
		return !toolNameSet(raw)[name]
	}
}

// agentLeavesOut reports that a subagent's definition does not give it a
// tool: its disallowedTools name it, or its tools list does not.
func agentLeavesOut(cfg map[string]string, name string) bool {
	if toolNameSet(cfg[ConfigAgentDisallowedTools])[name] {
		return true
	}
	names, limited := agentToolLimit(cfg[ConfigAgentTools])
	return limited && !slices.Contains(names, name)
}
