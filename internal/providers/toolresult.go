package providers

import "strings"

// EmptyErrorResultText is what the model reads for a failed tool call
// that left no text: Claude Code 2.1.337's fallback of its tool error
// text ("Command failed with no output", for every tool). The Anthropic
// API rejects an empty tool_result with is_error ("content cannot be
// empty if `is_error` is true"), and the rejected message would fail
// every later request of the session.
const EmptyErrorResultText = "Command failed with no output"

// EmptyResultText is what the model reads for a successful tool call
// without output, as Claude Code 2.1.337 sends it:
// "(Bash completed with no output)". tool is the name the model called.
func EmptyResultText(tool string) string {
	if tool == "" {
		tool = "Tool"
	}
	return "(" + tool + " completed with no output)"
}

// ModelText is the text of the result as an adapter sends it. A result
// whose text is empty or only white space, and which carries no image or
// document, is never sent as it is: an error reads EmptyErrorResultText
// and a success EmptyResultText(tool). This holds for results built by
// the agent loop and for results replayed from a stored history. tool is
// the name of the call the result answers (see ToolNames).
func (b ToolResultBlock) ModelText(tool string) string {
	if strings.TrimSpace(b.Content) != "" || b.SendParts() {
		return b.Content
	}
	if b.IsError {
		return EmptyErrorResultText
	}
	return EmptyResultText(tool)
}

// ToolNames maps the call ID of every tool use in msgs to its tool name.
func ToolNames(msgs []Message) map[string]string {
	names := map[string]string{}
	for _, m := range msgs {
		for _, b := range m.Blocks {
			if tu, ok := b.(ToolUseBlock); ok {
				names[tu.CallID] = tu.Name
			}
		}
	}
	return names
}
