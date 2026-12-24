package application

import (
	"context"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// The per-turn attachments under CLAUDE_CODE_DISABLE_ATTACHMENTS and in
// simple mode (CLAUDE_CODE_SIMPLE, --bare), as Claude Code 2.1.337
// builds them (oVi with f3r; live in 2.1.341,
// docs/cc-parity/captures/cc-2.1.341/disable-attachments):
//
//   - In simple mode a model call carries the queued and wake messages
//     only ($me): no notice of the per-turn builder is sent. The system
//     prompt is the bare one (the identity line, "CWD: …\nDate: …"), so
//     the environment, model and date notices have nothing to add, and
//     the git status is not in the first user message.
//   - With CLAUDE_CODE_DISABLE_ATTACHMENTS alone a short list follows
//     the queued messages, in this order: the agent types (Xei), the
//     environment, the model, the output style and the language (qei).
//     Claude Code's other entries of that list (connector download
//     notes, sandbox instructions, proactivity, first week) are not
//     notices in sxh. Its auto mode entry is: the auto mode notice
//     (NoticeAutoMode, automode.go) is not gated here, so it is sent
//     under CLAUDE_CODE_DISABLE_ATTACHMENTS, and the auto mode module
//     leaves it out in simple mode; the auto mode rules reminder
//     (automode_rules.go) is part of the prompt's message.
//   - Everything else the per-turn builder makes is skipped: the
//     deferred tools, the MCP instructions and unavailable MCP tools,
//     nested memory, the skill listing, plan mode, the task reminder,
//     the output style reminder, the total tokens reminder and the
//     async hook responses (and "@" mentions, mentions.go).
//   - What other code makes is still sent: hook context, the date and
//     pasted-content announcements, a compaction's own attachments
//     (restored files, plan file, invoked skills, unloaded tools) and
//     its re-announcement of the deferred tools, the agent types and
//     the MCP instructions (2.1.337 @85932903, which leaves out the
//     skill listing under f3r).

// attachMode is how much of the per-turn attachments a session sends.
type attachMode int

const (
	attachAll     attachMode = iota // everything
	attachReduced                   // CLAUDE_CODE_DISABLE_ATTACHMENTS
	attachSimple                    // simple mode
)

// attachmentMode is the session's attachMode.
func (s *Services) attachmentMode(ctx context.Context, sessionID string) attachMode {
	switch {
	case s.simpleMode(ctx, sessionID):
		return attachSimple
	case s.attachmentsDisabled(ctx, sessionID):
		return attachReduced
	}
	return attachAll
}

// Notice kinds of internal/extensions/module (which imports this
// package); its tests check the names.
const (
	noticeKindDeferredTools       = "deferred_tools"
	noticeKindMCPInstructions     = "mcp_instructions"
	noticeKindUnavailableMCPTools = "mcp_unavailable_tools"
	noticeKindSkills              = "skills"
	noticeKindAsyncHookResponse   = "async_hook_response"
)

// attachment classes of the notice kinds the per-turn builder makes.
const (
	// attachShortList: kept by CLAUDE_CODE_DISABLE_ATTACHMENTS, not in
	// simple mode.
	attachShortList = iota + 1
	// attachPerTurn: skipped by both.
	attachPerTurn
	// attachPerTurnOrCompaction: skipped by both, except in the
	// re-announcement after a compaction.
	attachPerTurnOrCompaction
)

var attachmentClass = map[string]int{
	NoticeAgentTypes:  attachShortList,
	NoticeEnvironment: attachShortList,
	NoticeModel:       attachShortList,
	NoticeOutputStyle: attachShortList,
	NoticeLanguage:    attachShortList,

	NoticeNestedMemory:          attachPerTurn,
	NoticeChangedFiles:          attachPerTurn,
	noticeKindSkills:            attachPerTurn,
	NoticePlanMode:              attachPerTurn,
	NoticeTaskReminder:          attachPerTurn,
	NoticeStyleReminder:         attachPerTurn,
	ContextSourceTokensReminder: attachPerTurn,
	noticeKindAsyncHookResponse: attachPerTurn,

	noticeKindDeferredTools:       attachPerTurnOrCompaction,
	noticeKindMCPInstructions:     attachPerTurnOrCompaction,
	noticeKindUnavailableMCPTools: attachPerTurnOrCompaction,
}

// AttachmentGatedKinds are the notice kinds CLAUDE_CODE_DISABLE_ATTACHMENTS
// or simple mode can leave out.
func AttachmentGatedKinds() []string {
	out := make([]string, 0, len(attachmentClass)+1)
	for k := range attachmentClass {
		out = append(out, k)
	}
	return append(out, NoticeDate)
}

// attachmentsGate is the agent.NoticeGate of the two modes.
func (s *Services) attachmentsGate(ctx context.Context, info agent.TurnInfo, afterCompaction bool) func(string, int) (int, bool) {
	mode := s.attachmentMode(ctx, info.SessionID)
	if mode == attachAll {
		return nil
	}
	return func(kind string, order int) (int, bool) {
		return gateNotice(mode, afterCompaction, kind, order)
	}
}

func gateNotice(mode attachMode, afterCompaction bool, kind string, order int) (int, bool) {
	switch attachmentClass[kind] {
	case attachPerTurn:
		return order, false
	case attachPerTurnOrCompaction:
		return order, afterCompaction
	case attachShortList:
		if kind == NoticeAgentTypes {
			if afterCompaction {
				return order, true
			}
			// The short list names the agent types before the
			// environment.
			return agent.NoticeOrderEnvironment - 1, mode == attachReduced
		}
		return order, mode == attachReduced
	}
	if kind == NoticeDate && mode == attachSimple {
		return order, false // the bare prompt carries the date
	}
	return order, true
}

// barePlace is the place lines of Claude Code's bare system prompt.
func barePlace(sess *session.Session) string {
	return "CWD: " + SessionCwd(sess) + "\nDate: " + noticeNow().Format("2006-01-02")
}
