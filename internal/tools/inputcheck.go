package tools

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/providers"
)

// Claude Code 2.1.337 checks a call's input against the tool's schema
// before anything else (bundle zZn, bW, Cui; jJo = 20 parameters
// listed): the call is not run and its result is an InputValidationError.

// legacyNames are sxh's older spellings of Claude Code parameters
// (sxh 0.1.34 and before; Skill's name before 0.1.47), which the tools still take.
var legacyNames = map[string]string{"file_path": "path", "notebook_path": "path", "pattern": "query", "skill": "name"}

// OwnInputCheck marks a tool that checks its input itself, as Claude
// Code's does after repairing it (the task tools coerce aliases and
// prepend their validationErrorSteer; TodoWrite checks its items): the
// executor's schema check is skipped for it.
type OwnInputCheck interface {
	OwnInputCheck()
}

// maxListedParams is Claude Code's jJo.
const maxListedParams = 20

// UnparsedInputText is Claude Code's result of a call whose input is no
// JSON (Cui).
func UnparsedInputText(tool string) string {
	return "InputValidationError: " + tool + " was called with input that could not be parsed as JSON.\n" +
		"Common causes: unescaped backslashes in file paths (use / or \\\\), unescaped control characters, or truncated output. Retry with valid JSON."
}

// CheckInput returns Claude Code's InputValidationError of input against
// a tool's JSON schema, or "" when the input fits: missing required
// parameters, unexpected ones (a schema with additionalProperties
// false) and parameters of the wrong type, in that order, at most 20.
func CheckInput(tool string, schema, input json.RawMessage) string {
	return checkInput(tool, schema, input, false)
}

// CheckInputStrict is CheckInput that also refuses parameters the
// schema does not list (Claude Code's "An unexpected parameter").
func CheckInputStrict(tool string, schema, input json.RawMessage) string {
	return checkInput(tool, schema, input, true)
}

func checkInput(tool string, schema, input json.RawMessage, strict bool) string {
	if _, ok := providers.Unparsed(input); ok {
		return UnparsedInputText(tool)
	}
	var s struct {
		Properties           map[string]json.RawMessage `json:"properties"`
		Required             []string                   `json:"required"`
		AdditionalProperties *bool                      `json:"additionalProperties"`
	}
	if len(schema) == 0 || json.Unmarshal(schema, &s) != nil {
		return ""
	}
	var in map[string]json.RawMessage
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	if err := json.Unmarshal(input, &in); err != nil {
		if !json.Valid(input) {
			return UnparsedInputText(tool)
		}
		return "InputValidationError: " + tool + " failed due to the following issue:\nThe input is invalid: expected object, received " + jsonKind(input)
	}
	var missing, unexpected, wrong []string
	legacyUsed := map[string]bool{}
	for _, r := range s.Required {
		if v, ok := in[r]; !ok || string(v) == "null" {
			// sxh's older spelling of the parameter still counts (old
			// sessions replay calls made with it).
			if old, ok := legacyNames[r]; ok && len(in[old]) > 0 && string(in[old]) != "null" {
				legacyUsed[old] = true
				continue
			}
			// A property with a default is optional (Claude Code's zod
			// .default(): its JSON schema lists it as required, its
			// parser fills it in).
			if hasDefault(s.Properties[r]) {
				continue
			}
			missing = append(missing, "The required parameter `"+r+"` is missing")
		}
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		prop, known := s.Properties[k]
		if !known && legacyUsed[k] {
			continue
		}
		if !known {
			// A call in sxh's older spelling may carry its older
			// parameters too.
			// sxh's tools take parameters their schema does not list
			// (older spellings, run_in_background where the schema
			// leaves it out): an extra parameter is only refused when
			// the tool asks for it (StrictInput).
			if strict && s.AdditionalProperties != nil && !*s.AdditionalProperties && len(legacyUsed) == 0 {
				unexpected = append(unexpected, "An unexpected parameter `"+k+"` was provided")
			}
			continue
		}
		if string(in[k]) == "null" {
			continue
		}
		var p struct {
			Type any `json:"type"`
		}
		if json.Unmarshal(prop, &p) != nil {
			continue
		}
		want, ok := p.Type.(string)
		if !ok {
			continue
		}
		got := jsonKind(in[k])
		if !kindFits(want, got, in[k]) {
			shown := want
			if want == "integer" && got != "number" {
				// Claude Code's validator checks the number before
				// its being whole (2.1.341, live: Read offset "x":
				// "expected as `number`").
				shown = "number"
			}
			wrong = append(wrong, fmt.Sprintf("The parameter `%s` type is expected as `%s` but provided as `%s`", k, shown, got))
		}
	}
	issues := append(append(missing, unexpected...), wrong...)
	if len(issues) == 0 {
		return ""
	}
	if n := len(issues); n > maxListedParams+1 {
		issues = append(issues[:maxListedParams:maxListedParams], fmt.Sprintf("(%d more %s not listed)", n-maxListedParams, plural(n-maxListedParams, "parameter")))
	}
	word := "issue"
	if len(issues) > 1 {
		word = "issues"
	}
	return "InputValidationError: " + tool + " failed due to the following " + word + ":\n" + strings.Join(issues, "\n")
}

func plural(n int, w string) string {
	if n == 1 {
		return w
	}
	return w + "s"
}

// jsonKind names a JSON value's type as zod reports it.
func jsonKind(v json.RawMessage) string {
	t := strings.TrimSpace(string(v))
	switch {
	case t == "null":
		return "null"
	case strings.HasPrefix(t, "\""):
		return "string"
	case strings.HasPrefix(t, "["):
		return "array"
	case strings.HasPrefix(t, "{"):
		return "object"
	case t == "true" || t == "false":
		return "boolean"
	default:
		return "number"
	}
}

func kindFits(want, got string, v json.RawMessage) bool {
	switch want {
	case "integer":
		var f float64
		if got == "string" {
			var str string
			return json.Unmarshal(v, &str) == nil && json.Unmarshal([]byte(strings.TrimSpace(str)), &f) == nil && f == float64(int64(f))
		}
		if got != "number" {
			return false
		}
		return json.Unmarshal(v, &f) == nil && f == float64(int64(f))
	case "number":
		// Claude Code's semantic numbers take a numeric string.
		if got == "string" {
			var str string
			var f float64
			return json.Unmarshal(v, &str) == nil && json.Unmarshal([]byte(strings.TrimSpace(str)), &f) == nil
		}
		return got == "number"
	case "boolean":
		// Claude Code's semantic booleans take "true" and "false".
		if got == "string" {
			var str string
			return json.Unmarshal(v, &str) == nil && (str == "true" || str == "false")
		}
		return got == "boolean"
	case "string", "array", "object":
		return want == got
	}
	return true
}

// hasDefault reports a property schema that states a default.
func hasDefault(prop json.RawMessage) bool {
	var p struct {
		Default json.RawMessage `json:"default"`
	}
	return len(prop) > 0 && json.Unmarshal(prop, &p) == nil && len(p.Default) > 0
}
