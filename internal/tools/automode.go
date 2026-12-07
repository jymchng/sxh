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
const AutoDenialPrefix = "Permission for this action was denied by the auto mode classifier."

// AutoDenialMessage is what the model is told about a blocked call. It
// follows Claude Code's denial text: the reason, what to do next, and
// that working around the block is not acceptable. tool is the tool's
// display name.
func AutoDenialMessage(tool, reason string) string {
	reason = strings.Join(strings.Fields(reason), " ")
	return AutoDenialPrefix + " Reason: " + reason + "\n\n" +
		"If you have other tasks that do not depend on this action, continue with those. " +
		"You may try to reach the goal with another tool that would naturally be used for it, but do not work around this denial in ways that defeat its intent, for example by hiding the same action in a script or a test. " +
		"If this action is essential to the user's request, first try a safer way. Finish as much of the rest of the task as you can, then stop and tell the user what you were trying to do and why you need this permission, and let the user decide. " +
		"To allow this kind of action in the future, the user can add a permission rule for " + tool + "."
}

// AutoDenialReason returns the classifier's reason from an
// AutoDenialMessage ("" for any other text).
func AutoDenialReason(msg string) string {
	rest, ok := strings.CutPrefix(msg, AutoDenialPrefix+" Reason: ")
	if !ok {
		return ""
	}
	reason, _, _ := strings.Cut(rest, "\n\n")
	return reason
}

// Auto mode decisions recorded in a result's data under DataAutoMode:
// {"decision": "allowed"} or {"decision": "blocked", "reason": "..."}.
const (
	DataAutoMode     = "auto_mode"
	AutoModeAllowed  = "allowed"
	AutoModeBlocked  = "blocked"
	autoModeDecision = "decision"
	autoModeReason   = "reason"
)
