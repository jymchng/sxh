package tools

import (
	"strconv"
	"strings"
)

// Auto mode (the "auto" permission mode, docs/protocol/permissions.md):
// how a classifier decision travels from the gate to the model and to
// clients. The gate returns one of the reasons below; the executor then
// records the decision in the result's data ("auto_mode"), and the
// tool_result item carries it for clients.

// AutoAllowReason is the gate's reason for a call the auto mode
// classifier allowed (not for a call a rule or a fast path allowed).
const AutoAllowReason = "auto mode: allowed by the classifier"

// AutoDenialPrefix starts the gate's reason for a call the auto mode
// classifier blocked. The executor gives such a reason to the model as it
// is.
const AutoDenialPrefix = "Permission for this action was denied by the sxh auto mode classifier."

// autoDenialGuidance follows the reason in a denial, Claude Code
// 2.1.346's words (measured live in print mode and in the terminal:
// docs/cc-parity/captures/cc-2.1.346/auto-denial-texts/NOTES.md; the
// 2.1.337 wording, "You *may* attempt to accomplish this action using
// other tools…", is still in the 2.1.346 strings but no longer sent);
// the tool's display name and " to their settings." end it.
//
// 2.1.351 (signed in, captures/cc-2.1.351/signedin) adds "When you ask,
// say plainly that auto mode blocked the action and why, and show
// exactly what it would do and where." and leaves the closing sentence
// about a permission rule out for the Agent tool.
const autoDenialGuidance = autoDenialLead + "You can still ask the user to approve it, and still stop work that they asked you to stop. When you ask, say plainly that auto mode blocked the action and why, and show exactly what it would do and where. If you believe this capability is essential to complete the user's request, first try a safer method. Get as much of the rest of the task done as you can, then STOP and explain to the user what you were trying to do and why you need this permission. Let the user decide how to proceed."

// autoDenialLead starts every denial's guidance.
const autoDenialLead = "If you have other tasks that don't depend on this action, continue working on those. IMPORTANT: If another way does not do what was denied, take it. But do not get the denied action itself done with a different tool, in smaller steps or with a script. "

// autoDenialRuleTail closes the guidance, before the tool's name.
const autoDenialRuleTail = " To allow this type of action in the future, the user can add a permission rule for "

// autoDenialCardGuidance follows the reason in the denial of a call the
// after-turn card will ask the user about (Claude Code 2.1.351, signed
// in: a shell command of the main session in a terminal, not answered
// on a card before): the model is told to end its turn on that call.
const autoDenialCardGuidance = autoDenialLead + "You can still stop work that the user asked you to stop. The user may be away, so first try to get them what they asked for without this action, and get as much of the rest of the task done as you can. If you still need it then, they can allow it: when your turn ends, sxh shows them the last call you made, if it was blocked, and asks them about it. Right now that is this call, so if there's no other way and nothing else is left to do, end your turn here, without repeating it. If you do other work first, repeat this call once after it, as your last, or the user won't be asked. But if that work got them what they asked for, don't repeat this call: say what you did instead. Otherwise, end with one short sentence on what's left to do and what for, as in \"What's left is to …, so that …\", and leave out the block and its reason. Either way, don't ask the user yourself, in words or with a tool or a skill."

// AutoTooLongText is what the model is told about a call that did not
// run because the conversation no longer fits the classifier's model
// and nobody can be asked; AutoSettingsTooLargeText when the rules and
// the autoMode lists are too large to send to it (Claude Code 2.1.346's
// words).
const (
	AutoTooLongText          = "Auto mode can't check this action because the conversation is too long for its safety check, so the action didn't run. If it happens again, remove MCP servers you don't use or use another permission mode. Run /compact."
	AutoSettingsTooLargeText = "The permission rules and auto mode settings are too large to send to the check, so actions that need it are refused."
)

// AutoDenialMessage is what the model is told about a blocked call:
// Claude Code's denial text (with sxh's name), on one line. tool is the
// tool's display name.
func AutoDenialMessage(tool, reason string) string {
	reason = strings.Join(strings.Fields(reason), " ")
	msg := AutoDenialPrefix + " Reason: " + reason + ". " + autoDenialGuidance
	if tool == "Agent" {
		return msg
	}
	return msg + autoDenialRuleTail + tool + " to their settings."
}

// AutoDenialCardMessage is what the model is told about a blocked call
// the after-turn card will ask about (autoDenialCardGuidance).
func AutoDenialCardMessage(reason string) string {
	reason = strings.Join(strings.Fields(reason), " ")
	return AutoDenialPrefix + " Reason: " + reason + ". " + autoDenialCardGuidance
}

// AutoUnavailablePrefix starts the gate's reason for a call that did
// not run because the auto mode classifier gave no usable answer. Like
// Claude Code, sxh blocks such a call ("fails closed").
const AutoUnavailablePrefix = "Auto mode could not evaluate this action and is blocking it for safety"

// AutoUnavailableMessage is what the model is told then: Claude Code's
// text. model is the classifier's model ("the classifier model" when
// unknown).
func AutoUnavailableMessage(model string) string {
	if model == "" {
		model = "the classifier model"
	}
	return "Auto mode could not evaluate this action and is blocking it for safety — see the sxh-daemon log for details. This is not a judgment that the action is unsafe. This may be transient. Wait briefly and try this action again as-is. Don't rewrite it. If it keeps failing, continue with other tasks that don't require this action. If there are none, or it is essential, stop and tell the user that auto mode got no usable answer from " + model + ". Also tell them that whoever runs the gateway or provider account this session uses can check that requests for " + model + " get normal answers. Note: reading files, searching code, and other read-only operations do not require the classifier and can still be used."
}

// AutoNoCheckMessage is what the model is told about a call in auto
// mode when no classifier runs for the session: Claude Code's text.
// tool is the tool's display name.
func AutoNoCheckMessage(tool string) string {
	return "Auto mode is unavailable: its safety check does not run for this session, so " + tool + " was not run. Other actions that need the check will be denied too, and retrying won't help. Finish what you can without them, then tell the user what is blocked and that they can switch to another permission mode."
}

// AutoTemporaryMessage is the text for a classifier whose provider
// failed (a server error, a timeout): Claude Code's words. tool is the
// tool's display name.
func AutoTemporaryMessage(model, tool string) string {
	if model == "" {
		model = "The classifier model"
	}
	return model + " is temporarily unavailable (server error), so auto mode cannot determine the safety of " + tool + " right now. " + "Wait a moment and then try this action again. If it keeps failing, continue with other tasks that don't require this action and come back to it later. Note: reading files, searching code, and other read-only operations do not require the classifier and can still be used."
}

// AutoTemporaryMarker is in every AutoTemporaryMessage.
const AutoTemporaryMarker = " is temporarily unavailable (server error), so auto mode cannot determine the safety of "

// AutoDenialReason returns the classifier's reason from an
// AutoDenialMessage ("" for any other text).
func AutoDenialReason(msg string) string {
	rest, ok := strings.CutPrefix(msg, AutoDenialPrefix+" Reason: ")
	if !ok {
		return ""
	}
	reason, _, _ := strings.Cut(rest, ". "+autoDenialLead)
	return reason
}

// Auto mode decisions recorded in a result's data under DataAutoMode:
// {"decision": "allowed"}, {"decision": "blocked", "reason": "..."}, or
// {"decision": "unavailable"} for a call blocked because the classifier
// gave no usable answer.
const (
	DataAutoMode    = "auto_mode"
	AutoModeAllowed = "allowed"
	AutoModeBlocked = "blocked"
	// AutoModeUnavailable: blocked without a verdict.
	AutoModeUnavailable = "unavailable"
	autoModeDecision    = "decision"
	autoModeReason      = "reason"
)

// RetryGrantText is what the model (and the auto mode classifier) reads
// when the user approved blocked calls for a retry in /permissions
// (Claude Code 2.1.337's text): the grant covers the exact calls only.
func RetryGrantText(calls []string, commands bool) string {
	noun := "call"
	if commands {
		noun = "command"
	}
	quoted := make([]string, len(calls))
	for i, c := range calls {
		quoted[i] = strconv.Quote(c)
	}
	this, whole, one, it := "these exact "+noun+"s", "each as one whole string", "these", "them"
	if len(calls) == 1 {
		this, whole, one, it = "this exact "+noun, "as one whole string", "this one", "it"
	}
	return "Permission granted for " + this + " only, " + whole + ": " + strings.Join(quoted, ", ") +
		". This does not approve any other " + noun + ", any part of " + one + ", or running " + it +
		" with added options such as turning off the sandbox, extra network access, or running in the background. You may now retry " +
		this + " if you would like."
}

// Answers of the after-turn card (Claude Code 2.1.351, signed in,
// captures/cc-2.1.351/signedin): ctrl+x o allows the blocked command
// once; ctrl+x y allows it for the rest of the session (a compound
// command) or always (a rule in the project's local settings, written
// by the client).
const (
	CardOnce    = "once"
	CardSession = "session"
	CardAlways  = "always"
	// CardReview: the card of a blocked call that is not a shell
	// command has no answer: one row naming /permissions.
	CardReview = "review"
)

// CardSubagentSuffix ends the grant for a command a subagent's call was
// blocked on: the main session runs it (Claude Code 2.1.351, D349-40).
const CardSubagentSuffix = " A subagent made this call. Run it yourself, not through a subagent."

// CardGrantText is the grant the model reads after a card answer: the
// /permissions grant with the scope's sentence after it. folder is where
// the command was blocked.
func CardGrantText(command, scope, folder string) string {
	return CardGrantTextIn(command, scope, folder, "")
}

// CardGrantTextIn is CardGrantText when the session's shell was not in
// folder as the card was answered (shell: where it was, "" when it was
// in folder). INFERRED from Claude Code 2.1.351's string table (the
// texts sit next to the captured ones; no run reached them): a one-run
// answer moves the shell back and says so; a lasting one leaves the
// shell and names both folders.
func CardGrantTextIn(command, scope, folder, shell string) string {
	g := RetryGrantText([]string{command}, true)
	if scope == CardOnce {
		g += " This covers one run."
		if shell != "" {
			g += CardShellBack
		}
		return g
	}
	where := strconv.Quote(folder)
	if shell != "" {
		where += ", where it was blocked. The shell is now in " + strconv.Quote(shell)
	}
	return g + " It covers the rest of this session, in this folder (" + where + "), but never another person's pull request or code from one."
}

// Texts of a card answer whose folder is not the shell's (Claude Code
// 2.1.351's string table).
const (
	CardShellBack    = " The shell is back where the call was blocked."
	CardFolderGone   = "The call that auto mode blocked was not run: the folder where it was blocked is gone, or outside this session's worktree."
	CardCannotGoBack = "The call that auto mode blocked was not run: the shell can't go back to the folder where it was blocked."
)

// CardNotice is the transcript row of a card answer that is not a
// one-run retry (Claude Code's informational row).
func CardNotice(scope string) string {
	if scope == CardAlways {
		return "Saved a rule for this project."
	}
	return "Allowed for this session."
}

// RetryNotice is the transcript line of such a grant, in two parts
// around the calls: Claude Code 2.1.337's "Told Claude it may retry
// <calls>. Auto mode checks it again; this adds no rule.", with the
// product's name where Claude Code names its own (as every sxh text).
func RetryNotice(n int, atNextPrompt bool) (lead, tail string) {
	lead = "Told sxh it may retry"
	if atNextPrompt {
		lead = "At your next prompt, sxh will be told it may retry"
	}
	tail = "Auto mode checks them again; this adds no rule."
	if n == 1 {
		tail = "Auto mode checks it again; this adds no rule."
	}
	return lead, tail
}

// AutoModeDecision returns the auto mode decision recorded in a result
// (DataAutoMode) and its reason ("" when there is none).
func AutoModeDecision(r Result) (decision, reason string) {
	m, ok := r.Data[DataAutoMode].(map[string]any)
	if !ok {
		return "", ""
	}
	decision, _ = m[autoModeDecision].(string)
	reason, _ = m[autoModeReason].(string)
	return decision, reason
}
