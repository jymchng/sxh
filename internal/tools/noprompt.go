package tools

import "strings"

// NoPromptPrefix starts the gate's reason for a call that would have
// asked the user while permissions.denyInsteadOfPrompting is on: the
// call is denied at once (Claude Code 2.1.337's text). The executor
// gives such a reason to the model as it is.
const NoPromptPrefix = "Permission for this tool use was denied. It requires approval, and this session has no approval surface"

// NoPromptMessage is what the model is told about such a call; ask is
// what the prompt would have asked (the gate's reason).
func NoPromptMessage(ask string) string {
	ask = strings.TrimSpace(ask)
	return NoPromptPrefix + " — nobody can answer a permission prompt here — so it was denied automatically. The action was NOT performed; do not claim it succeeded, and do not retry it: this action, and anything else that requires approval, will be denied the same way for the rest of this session. " +
		"Tell the user what was blocked and why you needed it, then continue with the parts of the task that do not require approval. What required approval: " + ask
}
