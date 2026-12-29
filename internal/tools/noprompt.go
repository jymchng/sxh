package tools

import "strings"

// NoPromptPrefix starts the gate's reason for a call that would have
// asked the user while permissions.denyInsteadOfPrompting is on: the
// call is denied at once (Claude Code 2.1.337's text). The executor
// gives such a reason to the model as it is.
// UserRejected is Claude Code's result of a call the user refused in a
// main conversation: the turn ends after it, with InterruptedForToolUse.
const UserRejected = "The user doesn't want to proceed with this tool use. The tool use was rejected (eg. if it was a file edit, the new_string was NOT written to the file). STOP what you are doing and wait for the user to tell you how to proceed."

// StoppedWhileRunningCorrection follows UserRejected, after one space,
// in the result of a call the user stopped (Esc) while it ran: Claude
// Code 2.1.352 (live, captures cc-2.1.353/tool-call-markers; the sentence
// is in the 2.1.351 bundle, unsent). A call that had not started keeps
// UserRejected alone.
const StoppedWhileRunningCorrection = "Correction to the text above: this call was stopped while running, not refused before it ran. It may have run in part or in full, and its changes may have been written. No permission prompt was involved. Work it started elsewhere (a remote command, a background process) may still be running, so check before starting the same work again. The instruction to stop and wait still stands."

// UserStoppedRunning is the whole result of such a call.
const UserStoppedRunning = UserRejected + " " + StoppedWhileRunningCorrection

// InterruptedForToolUse is the user message Claude Code records when a
// refusal ends the turn.
const InterruptedForToolUse = "[Request interrupted by user for tool use]\n"

// InterruptedByUser is the user message Claude Code records when the
// user stops a turn while the model answers (2.1.351, live): after what
// the model wrote so far, and the next prompt joins it.
const InterruptedByUser = "[Request interrupted by user]\n"

const NoPromptPrefix = "Permission for this tool use was denied. It requires approval, and this session has no approval surface"

// What follows the prefix: noPromptNobody where nobody can answer a
// prompt (a print-mode session), noPromptSetting where somebody could
// and the setting refuses (a terminal session, an SDK host that answers
// prompts). Claude Code 2.1.358, live: knowledge 04, "Ninth round".
const (
	noPromptNobody  = " — nobody can answer a permission prompt here — so it was denied automatically. The action was NOT performed; do not claim it succeeded, and do not retry it: this action, and anything else that requires approval, will be denied the same way for the rest of this session. "
	noPromptSetting = ": the setting permissions.denyInsteadOfPrompting is on, so calls that would ask are denied instead. The action was NOT performed; do not claim it succeeded. Do not retry it unless the user says that they changed the permission mode, a permission rule or that setting. "
	noPromptTell    = "Tell the user what was blocked and why you needed it, then continue with the parts of the task that do not require approval. What required approval: "
)

// SettingDeniesMessage is what the model is told about a call that
// would have asked while permissions.denyInsteadOfPrompting is on, in a
// session where somebody could have answered; ask is what the prompt
// would have asked (the gate's reason).
func SettingDeniesMessage(ask string) string {
	return NoPromptPrefix + noPromptSetting + noPromptTell + strings.TrimSpace(ask)
}

// DeniedSuffix ends ChildDenied.
const DeniedSuffix = " has been denied. IMPORTANT: You *may* attempt to accomplish this action using other tools that might naturally be used to accomplish this goal, e.g. using head instead of cat. But you *should not* attempt to work around this denial in malicious ways, e.g. do not use your ability to run tests to execute non-test actions. You should only try to work around this restriction in reasonable ways that do not attempt to bypass the intent behind this denial. If you believe this capability is essential to complete the user's request, STOP and explain to the user what you were trying to do and why you need this permission. Let the user decide how to proceed."

// ChildDenied is what a subagent or a teammate of a print-mode session
// is told about a call of tool that would have asked (Claude Code
// 2.1.358 -p, live; the main conversation is told the reason alone).
func ChildDenied(tool string) string {
	return "Permission to use " + tool + DeniedSuffix
}

// NoPromptMessage is what the model is told about such a call where
// nobody can answer a prompt (the setting is on in a print-mode
// session); ask is what the prompt would have asked (the gate's
// reason).
func NoPromptMessage(ask string) string {
	ask = strings.TrimSpace(ask)
	return NoPromptPrefix + noPromptNobody + noPromptTell + ask
}

// BarePrefix marks a gate reason the model is told as it is, without
// the executor's "denied by permission policy: " (Claude Code's
// print-mode refusal: the reason alone). Bare adds it; CutBare removes
// it.
const BarePrefix = "\x00"

// Bare marks reason to be told as it is.
func Bare(reason string) string { return BarePrefix + reason }

// CutBare removes the mark of a bare reason.
func CutBare(reason string) (string, bool) { return strings.CutPrefix(reason, BarePrefix) }
