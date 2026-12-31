package tools

import (
	"encoding/json"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"unicode/utf16"

	"github.com/sxh-io/sxh/internal/providers"
)

// Claude Code 2.1.337 checks a call's input against the tool's schema
// before anything else (bundle zZn, bW, Cui; jJo = 20 parameters
// listed): the call is not run and its result is an InputValidationError.

// legacyNames are sxh's older spellings of Claude Code parameters
// (sxh 0.1.34 and before; Skill's name before 0.1.47), which the tools still take.
var legacyNames = map[string]string{"file_path": "path", "notebook_path": "path", "pattern": "query", "skill": "name"}

// olderParams are sxh's older names of optional parameters, which the
// tools still take.
var olderParams = map[string]string{"TaskStop": "process_id", "ScheduleWakeup": "delay_seconds"}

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

// lenientTools take parameters their schema does not list and pass over
// them; every other tool refuses the call (Claude Code 2.1.354, live,
// zextra and zstrict).
var lenientTools = map[string]bool{"Agent": true, "Task": true, "Skill": true, "ToolSearch": true, "SendMessage": true, "Monitor": true}

// hiddenParams are taken, with their type checked, where the schema
// given to the model leaves them out.
var hiddenParams = map[string]string{"run_in_background": "boolean"}

// CoerceInput turns the strings that stand for a boolean or a number
// parameter of the schema into one, as Claude Code does before anything
// else sees the call ("true", "false"; "5000", " 5 ", "-1", "1.5"; not
// "True", "yes" or "1e3"; live, zstrict), and Workflow's args written as
// the text of a JSON object or list into that value (live, zwg). Any other input is returned as
// it is.
func CoerceInput(tool string, schema, input json.RawMessage) json.RawMessage {
	var s struct {
		Properties map[string]struct {
			Type any `json:"type"`
		} `json:"properties"`
	}
	var in map[string]json.RawMessage
	if json.Unmarshal(schema, &s) != nil || json.Unmarshal(input, &in) != nil {
		return input
	}
	changed := false
	for k, v := range in {
		var str string
		want, _ := s.Properties[k].Type.(string)
		if want == "" {
			want = hiddenParams[k]
		}
		if tool == "Workflow" && k == "args" && json.Unmarshal(v, &str) == nil {
			if str = strings.TrimSpace(str); json.Valid([]byte(str)) && strings.ContainsAny(str[:1], "{[") {
				in[k], changed = json.RawMessage(str), true
			}
			continue
		}
		if (want != "boolean" && want != "number" && want != "integer") || json.Unmarshal(v, &str) != nil || jsonKind(v) != "string" || !kindFits(want, "string", v) {
			continue
		}
		in[k], changed = json.RawMessage(strings.TrimSpace(str)), true
	}
	if !changed {
		return input
	}
	out, err := json.Marshal(in)
	if err != nil {
		return input
	}
	return out
}

// ReplayedInput is a call's input as the conversation keeps it: with the
// strings converted (CoerceInput) once the input passed its check, else
// as the model wrote it. A string for Read's limit and for CronCreate's
// recurring stays one (2.1.354, live, zextra and zstrict), and so does
// one for Grep's -i (2.1.358, live, oddsearch step 16).
func ReplayedInput(tool string, schema, input json.RawMessage) json.RawMessage {
	out := CoerceInput(tool, schema, input)
	if string(out) == string(input) || CheckInput(tool, schema, input) != "" {
		return input
	}
	if k := map[string]string{"Read": "limit", "CronCreate": "recurring", "Grep": "-i"}[tool]; k != "" {
		var was, is map[string]json.RawMessage
		if json.Unmarshal(input, &was) == nil && json.Unmarshal(out, &is) == nil && jsonKind(was[k]) == "string" {
			is[k] = was[k]
			if b, err := json.Marshal(is); err == nil {
				return b
			}
		}
	}
	return out
}

var plainNumber = regexp.MustCompile(`^-?(0|[1-9][0-9]*)(\.[0-9]+)?$`)

// CheckInput returns Claude Code's InputValidationError of input against
// a tool's JSON schema, or "" when the input fits: missing required
// parameters, unexpected ones (a schema with additionalProperties
// false) and parameters of the wrong type, in that order, at most 20.
func CheckInput(tool string, schema, input json.RawMessage) string {
	text, _ := checkInput(tool, schema, input)
	return text
}

// CheckInputIssues is CheckInput with the validator's own message
// beside the sentence the model reads: zod's issue list as indented
// JSON behind "InputValidationError: ", which is what Claude Code's
// stream-json writes as the call's tool_use_result (2.1.358, live,
// parity runs oddread, oddbash, oddsearch, oddedit, oddtools, sandbox
// and oddcli2). issues is "" when the input fits, and when sxh cannot
// tell what the validator would list (an input that is no object).
func CheckInputIssues(tool string, schema, input json.RawMessage) (text, issues string) {
	return checkInput(tool, schema, input)
}

// zodIssue is one issue of the validator's list, at its place: the
// parameters in the schema's order, then the keys it does not know.
type zodIssue struct {
	pos    int
	fields any
}

// zodType is an issue of a parameter that is missing (got "undefined")
// or of another type than the schema's.
func zodType(name, expected, got string) any {
	type typeIssue struct {
		Expected string   `json:"expected"`
		Format   string   `json:"format,omitempty"`
		Code     string   `json:"code"`
		Path     []string `json:"path"`
		Message  string   `json:"message"`
	}
	is := typeIssue{Expected: expected, Code: "invalid_type", Path: []string{name}, Message: "Invalid input: expected " + expected + ", received " + got}
	if expected == "int" {
		is.Format = "safeint"
	}
	return is
}

// zodUnrecognized is the issue of the keys a strict schema does not
// list, in the input's order.
func zodUnrecognized(keys []string) any {
	quoted := make([]string, len(keys))
	for i, k := range keys {
		quoted[i] = `"` + k + `"`
	}
	return struct {
		Code    string   `json:"code"`
		Keys    []string `json:"keys"`
		Path    []string `json:"path"`
		Message string   `json:"message"`
	}{"unrecognized_keys", keys, []string{}, "Unrecognized " + plural(len(keys), "key") + ": " + strings.Join(quoted, ", ")}
}

// objectKeys lists the keys of a JSON object in the order written.
func objectKeys(raw json.RawMessage) []string {
	dec := json.NewDecoder(strings.NewReader(string(raw)))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil
	}
	var keys []string
	for dec.More() {
		t, err := dec.Token()
		k, ok := t.(string)
		var skip json.RawMessage
		if err != nil || !ok || dec.Decode(&skip) != nil {
			return keys
		}
		keys = append(keys, k)
	}
	return keys
}

// schemaOrder is the place of each property in the schema.
func schemaOrder(schema json.RawMessage) map[string]int {
	var s struct {
		Properties json.RawMessage `json:"properties"`
	}
	order := map[string]int{}
	if json.Unmarshal(schema, &s) == nil {
		for i, k := range objectKeys(s.Properties) {
			if _, seen := order[k]; !seen {
				order[k] = i
			}
		}
	}
	return order
}

// checkAmended checks an input an approver replaced: a field of its own
// (AskUserQuestion's answers) is no reason to refuse the call.
func checkAmended(tool string, schema, input json.RawMessage) (text, issues string) {
	var s map[string]json.RawMessage
	if json.Unmarshal(schema, &s) == nil {
		delete(s, "additionalProperties")
		schema, _ = json.Marshal(s)
	}
	return checkInput(tool, schema, input)
}

func checkInput(tool string, schema, input json.RawMessage) (text, issueList string) {
	if _, ok := providers.Unparsed(input); ok {
		return UnparsedInputText(tool), ""
	}
	var s struct {
		Properties           map[string]json.RawMessage `json:"properties"`
		Required             []string                   `json:"required"`
		AdditionalProperties *bool                      `json:"additionalProperties"`
	}
	if len(schema) == 0 || json.Unmarshal(schema, &s) != nil {
		return "", ""
	}
	var in map[string]json.RawMessage
	if len(input) == 0 {
		input = json.RawMessage("{}")
	}
	listable := true
	if err := json.Unmarshal(input, &in); err != nil {
		if !json.Valid(input) {
			return UnparsedInputText(tool), ""
		}
		var str string
		if json.Unmarshal(input, &str) != nil {
			return "InputValidationError: " + tool + " failed due to the following issue:\nThe input is invalid: expected object, received " + jsonKind(input), ""
		}
		// A string reads as its characters by number (live, zstrict).
		listable = false
		in = map[string]json.RawMessage{}
		for i := range utf16.Encode([]rune(str)) {
			in[fmt.Sprint(i)] = nil
		}
	}
	var missing, unexpected, wrong []string
	var values []valueIssue
	// The same issues as the validator lists them (CheckInputIssues).
	var listed []zodIssue
	var unknownKeys []string
	order := schemaOrder(schema)
	place := func(name string) int {
		if i, ok := order[name]; ok {
			return i
		}
		return len(order)
	}
	typeOf := func(prop json.RawMessage) string {
		var p struct {
			Type any `json:"type"`
		}
		_ = json.Unmarshal(prop, &p)
		t, _ := p.Type.(string)
		if t == "integer" {
			return "number" // the number is checked before its being whole
		}
		return t
	}
	legacyUsed := map[string]bool{}
	for _, r := range s.Required {
		if _, ok := in[r]; !ok {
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
			if is, ok := enumIssue(r, s.Properties[r], nil); ok {
				values = append(values, is)
				listed = append(listed, zodIssue{place(r), is.fields})
				continue
			}
			missing = append(missing, "The required parameter `"+r+"` is missing")
			if t := typeOf(s.Properties[r]); t != "" {
				listed = append(listed, zodIssue{place(r), zodType(r, t, "undefined")})
			} else {
				listable = false
			}
		}
	}
	keys := make([]string, 0, len(in))
	for k := range in {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	written := objectKeys(input)
	for _, k := range keys {
		prop, known := s.Properties[k]
		if !known && (legacyUsed[k] || olderParams[tool] == k) {
			continue
		}
		if hidden := hiddenParams[k]; !known && hidden != "" {
			prop, known = json.RawMessage(`{"type":"`+hidden+`"}`), true
		}
		if !known {
			// A call in sxh's older spelling may carry its older
			// parameters too.
			if !lenientTools[tool] && s.AdditionalProperties != nil && !*s.AdditionalProperties && len(legacyUsed) == 0 {
				unexpected = append(unexpected, "An unexpected parameter `"+k+"` was provided")
				unknownKeys = append(unknownKeys, k)
			}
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
			if want == "integer" {
				// Claude Code's validator checks the number before
				// its being whole (2.1.341, live: Read offset "x":
				// "expected as `number`"), and names a whole number int
				// (2.1.354: offset 1.5).
				if shown = "int"; got != "number" {
					shown = "number"
				}
			}
			wrong = append(wrong, fmt.Sprintf("The parameter `%s` type is expected as `%s` but provided as `%s`", k, shown, got))
			listed = append(listed, zodIssue{place(k), zodType(k, shown, got)})
			continue
		}
		if is, ok := checkValue(tool, k, prop, in[k]); ok {
			values = append(values, is)
			listed = append(listed, zodIssue{place(k), is.fields})
		}
	}
	if tool == "Monitor" && len(missing)+len(unexpected)+len(wrong)+len(values) == 0 {
		// Claude Code's check over the whole input (live, zextra); with
		// sxh's process_id one of three.
		n := 0
		for _, k := range []string{"command", "ws", "process_id"} {
			if v, ok := in[k]; ok && string(v) != "null" && string(v) != `""` {
				n++
			}
		}
		if n != 1 {
			text = CustomIssueText("exactly one of command or ws")
			return text, text
		}
	}
	issues := append(append(missing, unexpected...), wrong...)
	if len(issues) == 0 {
		if len(values) == 0 {
			return "", ""
		}
		text = "InputValidationError: " + valueIssuesJSON(values)
		return text, text
	}
	if listable {
		sort.SliceStable(listed, func(i, j int) bool { return listed[i].pos < listed[j].pos })
		list := make([]valueIssue, 0, len(listed)+1)
		for _, is := range listed {
			list = append(list, valueIssue{fields: is.fields})
		}
		if len(unknownKeys) > 0 {
			// The keys in the order the input wrote them.
			at := map[string]int{}
			for i, k := range written {
				if _, seen := at[k]; !seen {
					at[k] = i
				}
			}
			sort.SliceStable(unknownKeys, func(i, j int) bool { return at[unknownKeys[i]] < at[unknownKeys[j]] })
			list = append(list, valueIssue{fields: zodUnrecognized(unknownKeys)})
		}
		issueList = "InputValidationError: " + valueIssuesJSON(list)
	}
	if n := len(issues); n > maxListedParams+1 {
		issues = append(issues[:maxListedParams:maxListedParams], fmt.Sprintf("(%d more %s not listed)", n-maxListedParams, plural(n-maxListedParams, "parameter")))
	}
	for _, v := range values {
		issues = append(issues, "The parameter `"+v.path+"` is invalid: "+v.message)
	}
	word := "issue"
	if len(issues) > 1 {
		word = "issues"
	}
	return "InputValidationError: " + tool + " failed due to the following " + word + ":\n" + strings.Join(issues, "\n"), issueList
}

func plural(n int, w string) string {
	if n == 1 {
		return w
	}
	return w + "s"
}

// hasHiddenControl reports a control character a terminal does not show:
// C0 but tab and newline (so a carriage return too, even in a CRLF line
// end), DEL and C1. Claude Code 2.1.358 refuses a Bash command with one,
// in every permission mode (live, oddctl); format characters such as
// U+202E and U+200B pass.
func hasHiddenControl(s string) bool {
	for _, r := range s {
		if r < 0x20 && r != '\t' && r != '\n' || r >= 0x7f && r <= 0x9f {
			return true
		}
	}
	return false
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
			return json.Unmarshal(v, &str) == nil && plainNumber.MatchString(strings.TrimSpace(str)) && json.Unmarshal([]byte(strings.TrimSpace(str)), &f) == nil && f == float64(int64(f))
		}
		if got != "number" {
			return false
		}
		return json.Unmarshal(v, &f) == nil && f == float64(int64(f))
	case "number":
		// Claude Code's semantic numbers take a numeric string.
		if got == "string" {
			var str string
			return json.Unmarshal(v, &str) == nil && plainNumber.MatchString(strings.TrimSpace(str))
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

// valueIssue is a parameter of the right type with a value the tool
// does not take: zod's issue, written as its message lists it.
type valueIssue struct {
	path, message string
	fields        any // the issue as JSON
}

// enumIssue checks a parameter that lists its values; v nil: missing.
func enumIssue(name string, prop, v json.RawMessage) (valueIssue, bool) {
	var p struct {
		Enum []string `json:"enum"`
	}
	if json.Unmarshal(prop, &p) != nil || len(p.Enum) == 0 {
		return valueIssue{}, false
	}
	var got string
	if v != nil && json.Unmarshal(v, &got) == nil {
		for _, e := range p.Enum {
			if e == got {
				return valueIssue{}, false
			}
		}
	}
	msg := `Invalid option: expected one of "` + strings.Join(p.Enum, `"|"`) + `"`
	return valueIssue{name, msg, struct {
		Code    string   `json:"code"`
		Values  []string `json:"values"`
		Path    []string `json:"path"`
		Message string   `json:"message"`
	}{"invalid_value", p.Enum, []string{name}, msg}}, true
}

// checkValue checks a parameter's value against the schema's enum,
// format, minLength and, for Monitor (Claude Code's Read takes an offset
// below its schema's minimum, live), minimum and maximum.
func checkValue(tool, name string, prop, v json.RawMessage) (valueIssue, bool) {
	if is, ok := enumIssue(name, prop, v); ok {
		return is, true
	}
	var p struct {
		Format    string   `json:"format"`
		MinLength int      `json:"minLength"`
		Minimum   *float64 `json:"minimum"`
		Maximum   *float64 `json:"maximum"`
	}
	if json.Unmarshal(prop, &p) != nil {
		return valueIssue{}, false
	}
	var str string
	isString := json.Unmarshal(v, &str) == nil
	if tool == "Bash" && name == "command" && hasHiddenControl(str) {
		msg := "command contains control characters that would be hidden in the approval dialog"
		return valueIssue{name, msg, struct {
			Code    string   `json:"code"`
			Path    []string `json:"path"`
			Message string   `json:"message"`
		}{"custom", []string{name}, msg}}, true
	}
	if p.Format == "uri" && isString {
		if u, err := url.Parse(CleanURL(str)); err != nil || u.Scheme == "" || (u.Host == "" && u.Opaque == "" && u.Path == "") {
			return valueIssue{name, "Invalid URL", struct {
				Code    string   `json:"code"`
				Format  string   `json:"format"`
				Path    []string `json:"path"`
				Message string   `json:"message"`
			}{"invalid_format", "url", []string{name}, "Invalid URL"}}, true
		}
	}
	type bound struct {
		Origin    string   `json:"origin"`
		Code      string   `json:"code"`
		Minimum   *float64 `json:"minimum,omitempty"`
		Maximum   *float64 `json:"maximum,omitempty"`
		Inclusive bool     `json:"inclusive"`
		Path      []string `json:"path"`
		Message   string   `json:"message"`
	}
	if isString && len(utf16.Encode([]rune(str))) < p.MinLength {
		n := float64(p.MinLength)
		msg := fmt.Sprintf("Too small: expected string to have >=%d characters", p.MinLength)
		return valueIssue{name, msg, bound{Origin: "string", Code: "too_small", Minimum: &n, Inclusive: true, Path: []string{name}, Message: msg}}, true
	}
	var f float64
	if tool != "Monitor" || json.Unmarshal(v, &f) != nil {
		return valueIssue{}, false
	}
	if p.Minimum != nil && f < *p.Minimum {
		msg := fmt.Sprintf("Too small: expected number to be >=%v", *p.Minimum)
		return valueIssue{name, msg, bound{Origin: "number", Code: "too_small", Minimum: p.Minimum, Inclusive: true, Path: []string{name}, Message: msg}}, true
	}
	if p.Maximum != nil && f > *p.Maximum {
		msg := fmt.Sprintf("Too big: expected number to be <=%.0f", *p.Maximum)
		return valueIssue{name, msg, bound{Origin: "number", Code: "too_big", Maximum: p.Maximum, Inclusive: true, Path: []string{name}, Message: msg}}, true
	}
	return valueIssue{}, false
}

// valueIssuesJSON is zod's message of a list of issues.
func valueIssuesJSON(issues []valueIssue) string {
	list := make([]any, len(issues))
	for i, is := range issues {
		list[i] = is.fields
	}
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(list)
	return strings.TrimSuffix(b.String(), "\n")
}

// CustomIssueText is Claude Code's InputValidationError of a check over
// the whole input.
func CustomIssueText(message string) string {
	return "InputValidationError: " + valueIssuesJSON([]valueIssue{{fields: struct {
		Code    string   `json:"code"`
		Path    []string `json:"path"`
		Message string   `json:"message"`
	}{"custom", []string{}, message}}})
}
