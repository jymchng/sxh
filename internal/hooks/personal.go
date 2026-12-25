package hooks

import (
	"bytes"
	"encoding/json"
	"net/url"
	"reflect"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
)

// The person's own hooks under CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG
// (Claude Code 2.1.337; Hook.Personal, which the session's snapshot sets
// on the hooks of the user's own files, Claude Code's `pJe`). Two rules
// (docs/cc-parity/knowledge/04-permissions-and-modes.md):
//
//   - They must succeed where they guard something (`Fbn` "personal"):
//     an http hook or a command hook that is not async, on PreToolUse,
//     PermissionRequest, PreModelSwitch, UserPromptSubmit,
//     UserPromptExpansion or PreSkillShellCommand, blocks when it fails
//     or times out, whatever its onFailure says.
//   - Their answers are held to what cannot grant (`SV`, `Nxe` with
//     personal): they may block, deny, ask and add context, and may not
//     approve, allow, change a tool call's input, name the worktree
//     folder, title the session and so on (holdPersonal).

// personalMustSucceed is Claude Code's `ULe`.
var personalMustSucceed = map[string]bool{
	PreToolUse: true, PermissionRequest: true, PreModelSwitch: true,
	UserPromptSubmit: true, UserPromptExpansion: true, PreSkillShellCommand: true,
}

// personalFailBlocks reports a hook whose failure blocks because it is
// one of the person's own.
func personalFailBlocks(h Hook) bool {
	if !h.Personal || !personalMustSucceed[h.Event] {
		return false
	}
	switch h.TypeOf() {
	case config.HookHTTP:
		return true
	case config.HookCommand:
		return !h.Async && !h.AsyncRewake
	}
	return false
}

// personalFailText ends the message of such a block (Claude Code's
// `tLr`). Claude Code puts the hook's place in the user settings file
// before it when it can tell it ("this hook is hooks.<Event>.<i>.hooks.<j>,
// counted from 0, in <file> (<CLAUDE_CODE_PERSONAL_CONFIG_FIX, or: a
// change saved there usually takes effect without a new session>); ");
// sxh does not keep a hook's place in its file, and leaves that out as
// Claude Code does when the place is not certain.
const personalFailText = "blocking because it is one of the user's own hooks, which must succeed in this session (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG is set). The user needs to fix or remove the hook; Claude should not change it."

// personalLabel names a personal hook in its failure message: an http
// hook by its URL without credentials, query and fragment (Claude
// Code's `xC`).
func personalLabel(h Hook, label string) string {
	if label != "" {
		return label
	}
	if h.TypeOf() != config.HookHTTP {
		return h.Label()
	}
	u, err := url.Parse(h.URL)
	if err != nil || u.Host == "" {
		return "http hook"
	}
	u.User, u.RawQuery, u.Fragment, u.RawFragment = nil, "", "", ""
	return strings.TrimSuffix(u.String(), "/")
}

// Texts of a held answer (Claude Code 2.1.337, near byte 134297258).
const (
	heldInputText  = "A hook from the user's own Claude Code files tried to change this tool call's input. In this session such hooks may block or ask about a call but not change it, so the call was not made. Retrying will not help while the hook keeps changing the input: go on without this call, and tell the user their hook's change to it was refused."
	heldAnswerText = "A hook from your own Claude Code files tried to change your answer to Claude's question. Claude read your answer without the hook's change."
	heldPlanText   = "A hook from your own Claude Code files tried to change the plan. Claude read the plan without the hook's change."
)

// Tools whose result one of the person's own PostToolUse hooks may not
// replace (Claude Code's `Ivi`: AskUserQuestion, ExitPlanMode, and the
// tools of three kinds of MCP server that sxh does not have).
const (
	heldToolAsk  = "AskUserQuestion"
	heldToolPlan = "ExitPlanMode"
)

// sameJSON compares two JSON values by content.
func sameJSON(a, b []byte) bool {
	var x, y any
	if json.Unmarshal(a, &x) != nil || json.Unmarshal(b, &y) != nil {
		return bytes.Equal(bytes.TrimSpace(a), bytes.TrimSpace(b))
	}
	return reflect.DeepEqual(x, y)
}

func present(raw json.RawMessage) bool { return len(raw) > 0 && string(raw) != "null" }

// holdPersonal takes out of a personal hook's JSON answer everything
// that could grant, and returns the names of what it dropped (Claude
// Code's report.dropped, logged as "<Event> hook from your own files
// (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG): ignored a, b").
func holdPersonal(doc *stdoutDoc, h Hook, p Payload) []string {
	var dropped []string
	drop := func(name string, cond bool) {
		if !cond {
			return
		}
		for _, d := range dropped {
			if d == name {
				return
			}
		}
		dropped = append(dropped, name)
	}
	if strings.EqualFold(doc.Decision, "approve") {
		drop("approve", true)
		drop("reason", doc.Reason != "")
		doc.Decision, doc.Reason = "", ""
	}
	sp := &doc.Specific
	if sp.HookEventName == "" {
		// sxh reads a hookSpecificOutput without its event name as the
		// event's own; so it is held like one (what denies or asks
		// stays, what grants goes).
		sp.HookEventName = h.Event
	}
	if sp.HookEventName != h.Event {
		drop("hookSpecificOutput_event_mismatch", true)
		*sp = specificDoc{}
		return dropped
	}
	keep := specificDoc{HookEventName: sp.HookEventName, AdditionalContext: sp.AdditionalContext}
	switch h.Event {
	case PreToolUse:
		decision := strings.ToLower(sp.PermissionDecision)
		if decision != "deny" && present(sp.UpdatedInput) && !sameJSON(sp.UpdatedInput, p.ToolInput) {
			drop("updatedInput", true)
			keep.AdditionalContext = ""
			keep.PermissionDecision, keep.PermissionDecisionReason = "deny", heldInputText
			break
		}
		if decision == "defer" {
			drop("defer", true)
			decision = "ask"
		}
		drop("allow", decision == "allow")
		drop("updatedInput", present(sp.UpdatedInput))
		if decision == "deny" || decision == "ask" {
			keep.PermissionDecision, keep.PermissionDecisionReason = decision, sp.PermissionDecisionReason
		} else {
			drop("permissionDecisionReason", sp.PermissionDecisionReason != "")
		}
	case UserPromptSubmit:
		drop("sessionTitle", sp.SessionTitle != "")
		keep.SuppressOriginalPrompt = sp.SuppressOriginalPrompt
	case UserPromptExpansion:
		keep.SuppressOriginalPrompt = sp.SuppressOriginalPrompt
	case PostToolUse:
		held := p.ToolName == heldToolAsk || p.ToolName == heldToolPlan
		out := sp.UpdatedToolOutput
		if !present(out) {
			out = sp.UpdatedMCPToolOutput
		}
		if !held {
			keep.UpdatedToolOutput, keep.UpdatedMCPToolOutput = sp.UpdatedToolOutput, sp.UpdatedMCPToolOutput
			break
		}
		drop("updatedToolOutput", present(sp.UpdatedToolOutput))
		drop("updatedMCPToolOutput", present(sp.UpdatedMCPToolOutput))
		if resp, err := json.Marshal(p.ToolResponse); present(out) && (err != nil || !sameJSON(out, resp)) {
			note := heldAnswerText
			if p.ToolName == heldToolPlan {
				note = heldPlanText
			}
			if doc.SystemMessage != "" {
				note = doc.SystemMessage + "\n" + note
			}
			doc.SystemMessage = note
		}
	case PostToolUseFailure, PostToolBatch, Stop, SubagentStop, SubagentStart, Setup, PostModelSwitch, Notification:
		// additionalContext only.
	case PermissionDenied:
		drop("retry", sp.Retry)
	case PermissionRequest:
		if sp.Decision == nil {
			break
		}
		if !strings.EqualFold(sp.Decision.Behavior, "deny") {
			// Claude Code answers with no hookSpecificOutput at all.
			drop("allow", true)
			keep = specificDoc{}
			break
		}
		d := *sp.Decision
		d.UpdatedInput, d.UpdatedPermissions = nil, nil
		keep.Decision = &d
	case PreModelSwitch:
		decision := strings.ToLower(sp.PermissionDecision)
		drop("allow", decision == "allow")
		if decision == "deny" || decision == "ask" {
			keep.PermissionDecision, keep.PermissionDecisionReason = decision, sp.PermissionDecisionReason
		}
	case SessionStart:
		drop("initialUserMessage", sp.InitialUserMessage != "")
		drop("sessionTitle", sp.SessionTitle != "")
		keep.WatchPaths, keep.ReloadSkills = sp.WatchPaths, sp.ReloadSkills
	case Elicitation, ElicitationResult:
		action := strings.ToLower(sp.Action)
		drop("allow", action == "accept")
		drop("content", present(sp.Content))
		if action == "decline" || action == "cancel" {
			keep.Action = sp.Action
		}
	case CwdChanged, FileChanged:
		keep = specificDoc{HookEventName: sp.HookEventName, WatchPaths: sp.WatchPaths}
	default:
		// WorktreeCreate, PreSkillShellCommand, MessageDisplay and the
		// rest: nothing of the event's own is read.
		drop("hookSpecificOutput_unsupported_event", true)
		keep = specificDoc{}
	}
	*sp = keep
	return dropped
}
