package tools

import "strings"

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
// 2.1.337's words; the tool's display name and " to their settings."
// end it.
const autoDenialGuidance = "If you have other tasks that don't depend on this action, continue working on those. IMPORTANT: You *may* attempt to accomplish this action using other tools that might naturally be used to accomplish this goal, e.g. using head instead of cat. But you *should not* attempt to work around this denial in malicious ways, e.g. do not use your ability to run tests to execute non-test actions. You should only try to work around this restriction in reasonable ways that do not attempt to bypass the intent behind this denial. If you believe this capability is essential to complete the user's request, first try a safer method. Get as much of the rest of the task done as you can, then STOP and explain to the user what you were trying to do and why you need this permission. Let the user decide how to proceed. To allow this type of action in the future, the user can add a permission rule for "

// AutoDenialMessage is what the model is told about a blocked call:
// Claude Code's denial text (with sxh's name), on one line. tool is the
// tool's display name.
func AutoDenialMessage(tool, reason string) string {
	reason = strings.Join(strings.Fields(reason), " ")
	return AutoDenialPrefix + " Reason: " + reason + ". " + autoDenialGuidance + tool + " to their settings."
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
	reason, _, _ := strings.Cut(rest, ". "+autoDenialGuidance)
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
