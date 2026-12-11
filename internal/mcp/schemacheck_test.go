package mcp

import (
	"encoding/json"
	"testing"
)

// Claude Code 2.1.341's reasons, live (cc-bad-string_property,
// bad_type_name, nested_required, string_items), and schemas it keeps.
func TestAPISchemaIssueAsClaudeCode(t *testing.T) {
	for _, tc := range []struct{ schema, want string }{
		{`{"type":"object","properties":{"x":"string"}}`, "schema/properties/x must be object,boolean"},
		{`{"type":"object","properties":{"x":{"type":"strin"}}}`, "schema/properties/x/type must be equal to one of the allowed values"},
		{`{"type":"object","properties":{"x":{"type":"object","required":null}}}`, "schema/properties/x/required must be array"},
		{`{"type":"object","properties":{"x":{"type":"array","items":"string"}}}`, "schema/properties/x/items must be object,boolean"},
		{`{"type":"object","properties":{"x":{"type":["string","nope"]}}}`, "schema/properties/x/type must be equal to one of the allowed values"},
		{`{"type":"object","required":["a","a"]}`, "schema/required must NOT have duplicate items (items ## 1 and 0 are identical)"},
		{`{"type":"object","properties":{"a/b":{"minLength":-1}}}`, "schema/properties/a~1b/minLength must be >= 0"},
		{`{"type":"object","anyOf":[]}`, "schema/anyOf must NOT have fewer than 1 items"},
		{`{"type":"object","description":3}`, "schema/description must be string"},
		// Kept.
		{`{"type":"object","properties":{"x":{"type":"string"},"y":true},"required":["x"]}`, ""},
		{`{"type":"object","anyOf":[{"properties":{"a":{"type":"string"}}}]}`, ""},
		{`{"type":"object","properties":{"n":{"type":["string","null"],"maxLength":3.0}}}`, ""},
	} {
		if got := APISchemaIssue(json.RawMessage(tc.schema)); got != tc.want {
			t.Errorf("%s:\n got %q\nwant %q", tc.schema, got, tc.want)
		}
	}
}
