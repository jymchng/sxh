package builtin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ccIssue is one issue of Claude Code 2.1.337's input validator, in the
// order it finds them (fields in schema order, then unknown keys).
type ccIssue struct {
	// Code is "missing" (invalid_type, received undefined),
	// "invalid_type", "unrecognized_keys", "too_small" or
	// "invalid_value".
	Code     string
	Path     []any
	Expected string   // invalid_type
	Received string   // invalid_type
	Keys     []string // unrecognized_keys
	Minimum  int      // too_small (origin string)
	Values   []string // invalid_value
	Message  string   // too_small, invalid_value
}

// ccMaxListed is Claude Code's limit of parameters (jJo) and of other
// issues (x) a validation error lists.
const ccMaxListed = 20

// ccValidationError is Claude Code's InputValidationError text for a
// validation failure (bundle bW): when every issue is a value issue the
// validator's own message (its issues as indented JSON) is the text;
// otherwise missing, unexpected and mistyped parameters, then the value
// issues, under "X failed due to the following issue(s):".
func ccValidationError(tool string, issues []ccIssue) string {
	valueOnly := true
	for _, is := range issues {
		if is.Code == "missing" || is.Code == "invalid_type" || is.Code == "unrecognized_keys" {
			valueOnly = false
		}
	}
	if valueOnly {
		if raw := ccIssuesJSON(issues); utf16Len(raw) <= 4000 {
			return "InputValidationError: " + raw
		}
	}
	var missing, unexpected, mistyped, value []ccIssue
	for _, is := range issues {
		switch is.Code {
		case "missing":
			missing = append(missing, is)
		case "unrecognized_keys":
			for _, k := range is.Keys {
				unexpected = append(unexpected, ccIssue{Path: append(append([]any{}, is.Path...), k)})
			}
		case "invalid_type":
			mistyped = append(mistyped, is)
		default:
			value = append(value, is)
		}
	}
	total := len(missing) + len(unexpected) + len(mistyped)
	limit := ccMaxListed
	if total == ccMaxListed+1 {
		limit = total
	}
	f := missing[:min(len(missing), limit)]
	c := mistyped[:min(len(mistyped), limit-len(f))]
	d := unexpected[:min(len(unexpected), limit-len(f)-len(c))]
	var lines []string
	for _, is := range f {
		lines = append(lines, "The required parameter `"+ccPath(is.Path)+"` is missing")
	}
	for _, is := range d {
		lines = append(lines, "An unexpected parameter `"+ccPath(is.Path)+"` was provided")
	}
	for _, is := range c {
		lines = append(lines, "The parameter `"+ccPath(is.Path)+"` type is expected as `"+is.Expected+"` but provided as `"+is.Received+"`")
	}
	if more := total - len(lines); more > 0 {
		lines = append(lines, fmt.Sprintf("(%d more %s not listed)", more, plural(more, "parameter", "parameters")))
	}
	for _, is := range value[:min(len(value), ccMaxListed)] {
		p := ccPath(is.Path)
		who := "The parameter `" + p + "`"
		if p == "" {
			who = "The input"
		}
		msg := strings.TrimPrefix(strings.TrimPrefix(is.Message, "Invalid input: "), "Invalid input")
		if msg != "" {
			lines = append(lines, who+" is invalid: "+msg)
		} else {
			lines = append(lines, who+" is invalid")
		}
	}
	if more := len(value) - ccMaxListed; more > 0 {
		lines = append(lines, fmt.Sprintf("(%d more %s not listed)", more, plural(more, "issue", "issues")))
	}
	word := "issue"
	if len(lines) > 1 {
		word = "issues"
	}
	return fmt.Sprintf("InputValidationError: %s failed due to the following %s:\n%s", tool, word, strings.Join(lines, "\n"))
}

// ccIssuesJSON is the validator's message: its issues as
// JSON.stringify(issues, null, 2), keys in Claude Code's order.
func ccIssuesJSON(issues []ccIssue) string {
	type tooSmall struct {
		Origin    string `json:"origin"`
		Code      string `json:"code"`
		Minimum   int    `json:"minimum"`
		Inclusive bool   `json:"inclusive"`
		Path      []any  `json:"path"`
		Message   string `json:"message"`
	}
	type invalidValue struct {
		Code    string   `json:"code"`
		Values  []string `json:"values"`
		Path    []any    `json:"path"`
		Message string   `json:"message"`
	}
	out := make([]any, 0, len(issues))
	for _, is := range issues {
		path := is.Path
		if path == nil {
			path = []any{}
		}
		switch is.Code {
		case "too_small":
			out = append(out, tooSmall{"string", "too_small", is.Minimum, true, path, is.Message})
		default:
			out = append(out, invalidValue{is.Code, is.Values, path, is.Message})
		}
	}
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	_ = enc.Encode(out)
	return strings.TrimSuffix(b.String(), "\n")
}

// ccPath is Claude Code's path text (bundle E): a.b[0].c, shortened as
// its oln does.
func ccPath(path []any) string {
	var b strings.Builder
	for i, p := range path {
		switch v := p.(type) {
		case int:
			b.WriteString("[" + strconv.Itoa(v) + "]")
		default:
			if i > 0 {
				b.WriteString(".")
			}
			b.WriteString(fmt.Sprint(v))
		}
	}
	return ccShortName(b.String())
}

// ccShortName is Claude Code's oln: a name as shown in a validation
// error, with backticks and angle brackets replaced, control and
// edge-space characters escaped, cut to 64 characters with the last 24
// kept.
func ccShortName(s string) string {
	const maxLen, tail = 64, 24
	lead := len(s) - len(strings.TrimLeftFunc(s, unicode.IsSpace))
	end := len(strings.TrimRightFunc(s, unicode.IsSpace))
	esc := func(r rune, at int) string {
		if at < lead || at >= end || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029' {
			return fmt.Sprintf(`\u{%X}`, r)
		}
		switch r {
		case '`':
			return "'"
		case '<':
			return "\u2039"
		case '>':
			return "\u203A"
		}
		return string(r)
	}
	var full, head strings.Builder
	headEnd := 0
	for at, r := range s {
		full.WriteString(esc(r, at))
		if utf16Len(full.String()) <= maxLen-tail {
			head.Reset()
			head.WriteString(full.String())
			headEnd = at + utf8.RuneLen(r)
		}
		if utf16Len(full.String()) > maxLen {
			break
		}
	}
	if utf16Len(full.String()) <= maxLen {
		return full.String()
	}
	rs := []rune(s)
	suffix, start := "", len(s)
	for i := len(rs) - 1; i >= 0; i-- {
		at := start - utf8.RuneLen(rs[i])
		next := esc(rs[i], at) + suffix
		if utf16Len(next) > tail {
			break
		}
		suffix, start = next, at
	}
	cut := utf16Len(s[headEnd:start])
	return fmt.Sprintf("%s\u2026 [+%d %s] \u2026%s", head.String(), cut, plural(cut, "char", "chars"), suffix)
}

// ccObject decodes a JSON object keeping its key order.
func ccObject(raw json.RawMessage) (keys []string, vals map[string]json.RawMessage, ok bool) {
	if err := json.Unmarshal(raw, &vals); err != nil || vals == nil {
		return nil, nil, false
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if _, err := dec.Token(); err != nil {
		return nil, nil, false
	}
	seen := map[string]bool{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, nil, false
		}
		k, _ := t.(string)
		var skip json.RawMessage
		if err := dec.Decode(&skip); err != nil {
			return nil, nil, false
		}
		if !seen[k] {
			seen[k] = true
			keys = append(keys, k)
		}
	}
	return keys, vals, true
}

// ccTypeIssue is the issue of a value of the wrong JSON type.
func ccTypeIssue(path []any, want string, v json.RawMessage, present bool) ccIssue {
	if !present {
		return ccIssue{Code: "missing", Path: path, Expected: want, Received: "undefined"}
	}
	return ccIssue{Code: "invalid_type", Path: path, Expected: want, Received: jsonType(v)}
}
