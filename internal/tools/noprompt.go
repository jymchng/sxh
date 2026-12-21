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

// NoPromptMessage is what the model is told about such a call; ask is
// what the prompt would have asked (the gate's reason).
func NoPromptMessage(ask string) string {
	ask = strings.TrimSpace(ask)
	return NoPromptPrefix + " — nobody can answer a permission prompt here — so it was denied automatically. The action was NOT performed; do not claim it succeeded, and do not retry it: this action, and anything else that requires approval, will be denied the same way for the rest of this session. " +
		"Tell the user what was blocked and why you needed it, then continue with the parts of the task that do not require approval. What required approval: " + ask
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
