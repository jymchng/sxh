package extmodule

import "encoding/json"

// knownInputFields returns a PreToolUse hook's updatedInput without the
// top-level fields a built-in tool does not have (Claude Code 2.1.352,
// D352-43: "Built-in tool calls were refused when a managed PreToolUse
// hook returned updatedInput with a field the tool doesn't have"; live
// on 2.1.353: the call runs and PostToolUse's tool_input has no such
// field). sxh's built-in tools decode their input strictly, so the
// field made the call fail. An MCP tool's input, and the input of a
// tool whose schema takes other fields, is passed as the hook wrote it.
func knownInputFields(tool string, schema, input json.RawMessage) json.RawMessage {
	if len(tool) >= 5 && tool[:5] == "mcp__" {
		return input
	}
	var s struct {
		Properties           map[string]json.RawMessage `json:"properties"`
		AdditionalProperties *bool                      `json:"additionalProperties"`
	}
	if json.Unmarshal(schema, &s) != nil || s.AdditionalProperties == nil || *s.AdditionalProperties || len(s.Properties) == 0 {
		return input
	}
	var in map[string]json.RawMessage
	if json.Unmarshal(input, &in) != nil {
		return input
	}
	dropped := false
	for k := range in {
		if _, ok := s.Properties[k]; !ok {
			delete(in, k)
			dropped = true
		}
	}
	if !dropped {
		return input
	}
	out, err := json.Marshal(in)
	if err != nil {
		return input
	}
	return out
}
