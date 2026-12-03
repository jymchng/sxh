package tools

import (
	"encoding/json"
	"fmt"
)

// checkRequest is the gate request of call c with input.
func checkRequest(c Call, tool Tool, input json.RawMessage) CheckRequest {
	def := tool.Definition()
	return CheckRequest{
		SessionID: c.SessionID, TurnID: c.TurnID, Tool: def.Name,
		Operation: "execute", Resource: ResourceOf(def, input), RequestedBy: c.RequestedBy,
		CallID: c.CallID, Input: input, Summary: Summarize(tool, input), Effects: def.Effects,
	}
}

// AmendedNote is the line that tells the model the user amended its
// tool input before approving the call (PERM-05).
func AmendedNote(input json.RawMessage) string {
	return "[The user edited this tool call before approving it. It ran with this input instead: " + string(input) + "]"
}

// ValidateInput checks an input against the shape of a tool's input
// schema: a JSON object holding every required property, with no known
// property of the wrong JSON type. An amended input passes it before it
// replaces the model's (PERM-05; Claude Code validates a permission
// handler's updatedInput against the tool's schema: "Permission handler
// updatedInput for <tool> failed schema validation").
func ValidateInput(def Definition, input json.RawMessage) error {
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(input, &obj); err != nil || obj == nil {
		return fmt.Errorf("input for %s must be a JSON object", def.Name)
	}
	key := def.ResourceKey
	if key == "" {
		key = "path"
	}
	var schema struct {
		Required   []string `json:"required"`
		Properties map[string]struct {
			Type any `json:"type"`
		} `json:"properties"`
		AdditionalProperties *bool `json:"additionalProperties"`
	}
	if len(def.InputSchema) == 0 || json.Unmarshal(def.InputSchema, &schema) != nil {
		return nil
	}
	required := schema.Required
	if _, ok := schema.Properties[key]; ok {
		// The field the approval is about (the command, the path) is
		// required even where the schema leaves it to the tool.
		required = append([]string{key}, required...)
	}
	for _, r := range required {
		if _, ok := obj[r]; !ok {
			return fmt.Errorf("input for %s failed schema validation: %q is required", def.Name, r)
		}
	}
	for k, v := range obj {
		prop, ok := schema.Properties[k]
		if !ok {
			if schema.AdditionalProperties != nil && !*schema.AdditionalProperties {
				return fmt.Errorf("input for %s failed schema validation: %q is not allowed", def.Name, k)
			}
			continue
		}
		if want, _ := prop.Type.(string); want != "" && !jsonTypeIs(v, want) {
			return fmt.Errorf("input for %s failed schema validation: %q must be %s", def.Name, k, want)
		}
	}
	return nil
}

func jsonTypeIs(v json.RawMessage, want string) bool {
	var x any
	if json.Unmarshal(v, &x) != nil {
		return false
	}
	switch t := x.(type) {
	case nil:
		return want == "null"
	case string:
		return want == "string"
	case bool:
		return want == "boolean"
	case float64:
		return want == "number" || (want == "integer" && t == float64(int64(t)))
	case []any:
		return want == "array"
	case map[string]any:
		return want == "object"
	}
	return true
}
