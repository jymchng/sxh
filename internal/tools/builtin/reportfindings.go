package builtin

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/tools"
)

// ReportFindings is Claude Code 2.1.337's tool of the same name (bundle
// offset 23762940, schemas at 23640470): the model reports a code
// review's findings as a typed list that the client renders as a table
// (the /code-review skill's output contract when it runs inline, see
// internal/codereview). The call only echoes its input: read-only, no
// permission prompt, a one-line result for the model. A subagent
// started in the background goes without it (application/agents.go
// toolFilterOf).
const ToolReportFindings = "ReportFindings"

// Finding is one reported finding (Claude Code qZi).
type Finding struct {
	File            string `json:"file"`
	Line            *int64 `json:"line,omitempty"`
	Summary         string `json:"summary"`
	ShortSummary    string `json:"short_summary,omitempty"`
	FailureScenario string `json:"failure_scenario"`
	Category        string `json:"category,omitempty"`
	Severity        string `json:"severity,omitempty"`
	// Branch (Claude Code 2.1.352): the branch a finding of a
	// `--stack` review belongs to.
	Branch  string `json:"branch,omitempty"`
	Verdict string `json:"verdict,omitempty"`
	Outcome string `json:"outcome,omitempty"`
}

var (
	reviewLevels   = []string{"low", "medium", "high", "xhigh", "max"}
	findingSev     = []string{"important", "pre_existing", "nit"}
	findingVerdict = []string{"CONFIRMED", "PLAUSIBLE"}
	findingOutcome = []string{"fixed", "skipped", "no_change_needed"}
)

// reportFindingsMax is the most findings a call takes (Claude Code's
// .max(32)).
const reportFindingsMax = 32

type reportFindingsTool struct{}

// NewReportFindingsTool returns the ReportFindings tool.
func NewReportFindingsTool() tools.Tool { return reportFindingsTool{} }

func (reportFindingsTool) Definition() tools.Definition {
	return tools.Definition{
		Name:        ToolReportFindings,
		Description: ClaudeCodeDescription(ToolReportFindings),
		InputSchema: ClaudeCodeSchema(ToolReportFindings),
		Effects:     []tools.Effect{tools.EffectRead},
	}
}

// Summary is Claude Code's toAutoClassifierInput: "N findings".
func (reportFindingsTool) Summary(input json.RawMessage) string {
	var in struct {
		Findings []json.RawMessage `json:"findings"`
	}
	_ = json.Unmarshal(input, &in)
	return fmt.Sprintf("%d findings", len(in.Findings))
}

// Validate refuses an input that does not match the schema with Claude
// Code's InputValidationError text.
func (reportFindingsTool) Validate(_ context.Context, input json.RawMessage) string {
	if _, issues := parseReportFindings(input); len(issues) > 0 {
		return "InputValidationError: " + formatInputIssues(ToolReportFindings, issues)
	}
	return ""
}

func (reportFindingsTool) Execute(_ context.Context, input json.RawMessage) (tools.Result, error) {
	in, issues := parseReportFindings(input)
	if len(issues) > 0 {
		return tools.Result{Output: "InputValidationError: " + formatInputIssues(ToolReportFindings, issues), IsError: true}, nil
	}
	n := len(in.Findings)
	out := "No findings reported."
	if n > 0 {
		out = fmt.Sprintf("%d %s reported.", n, map[bool]string{true: "finding", false: "findings"}[n == 1])
	}
	data := map[string]any{"count": n, "findings": in.Findings}
	if in.Level != "" {
		data["level"] = in.Level
	}
	return tools.Result{Output: out, Data: data}, nil
}

// ReportFindingsInput is a parsed call.
type ReportFindingsInput struct {
	Level    string    `json:"level,omitempty"`
	Findings []Finding `json:"findings"`
}

// ParseReportFindings reads a call's input as the client renders it;
// ok is false when the input does not match the schema.
func ParseReportFindings(input json.RawMessage) (ReportFindingsInput, bool) {
	in, issues := parseReportFindings(input)
	return in, len(issues) == 0
}

// inputIssue is one zod issue (Claude Code validates the input with zod
// 4): its code, path and fields, in zod's order.
type inputIssue struct {
	code     string // invalid_type, unrecognized_keys, invalid_value, too_big
	path     []any  // strings and ints
	expected string // invalid_type
	received string // invalid_type: undefined, null, number, ...
	keys     []string
	values   []string // invalid_value
	origin   string   // too_big: string, array
	maximum  int64    // too_big; too_small: the minimum
}

// marshalPlain is json.Marshal without HTML escaping.
func marshalPlain(v any) []byte {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(v)
	return []byte(strings.TrimSuffix(b.String(), "\n"))
}

// zodJSONString is JSON.stringify of a string (no HTML escaping).
func zodJSONString(s string) string {
	var b strings.Builder
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	_ = e.Encode(s)
	return strings.TrimSuffix(b.String(), "\n")
}

func (i inputIssue) message() string {
	switch i.code {
	case "invalid_type":
		return "Invalid input: expected " + i.expected + ", received " + i.received
	case "unrecognized_keys":
		q := make([]string, len(i.keys))
		for k, s := range i.keys {
			q[k] = strconv.Quote(s)
		}
		w := "key"
		if len(q) > 1 {
			w = "keys"
		}
		return "Unrecognized " + w + ": " + strings.Join(q, ", ")
	case "invalid_value":
		q := make([]string, len(i.values))
		for k, s := range i.values {
			q[k] = strconv.Quote(s)
		}
		return "Invalid option: expected one of " + strings.Join(q, "|")
	case "too_small":
		return fmt.Sprintf("Too small: expected %s to be >=%d", i.origin, i.maximum)
	case "too_big":
		unit := map[string]string{"string": "characters", "array": "items"}[i.origin]
		if unit == "" {
			return fmt.Sprintf("Too big: expected %s to be <=%d", i.origin, i.maximum)
		}
		return fmt.Sprintf("Too big: expected %s to have <=%d %s", i.origin, i.maximum, unit)
	}
	return "Invalid input"
}

// jsonOf is the issue as zod's error message lists it.
func (i inputIssue) jsonOf() string {
	var b strings.Builder
	path := marshalPlain(i.path)
	q := zodJSONString
	b.WriteString("{\n")
	switch {
	case i.origin == "int":
		bound := "maximum"
		if i.code == "too_small" {
			bound = "minimum"
		}
		fmt.Fprintf(&b, "    \"code\": %q,\n    %q: %d,\n    \"note\": \"Integers must be within the safe integer range.\",\n    \"origin\": \"int\",\n    \"inclusive\": true,\n", i.code, bound, i.maximum)
	case i.code == "invalid_value":
		vs := marshalPlain(i.values)
		b.WriteString(`    "code": "invalid_value",` + "\n" + `    "values": ` + indentJSON(vs) + ",\n")
	case i.code == "too_big":
		fmt.Fprintf(&b, "    \"origin\": %s,\n    \"code\": \"too_big\",\n    \"maximum\": %d,\n    \"inclusive\": true,\n", q(i.origin), i.maximum)
	}
	b.WriteString(`    "path": ` + indentJSON(path) + ",\n")
	b.WriteString(`    "message": ` + q(i.message()) + "\n  }")
	return b.String()
}

// indentJSON prints an array of scalars as JSON.stringify(v, null, 2)
// does at the depth of an issue's field.
func indentJSON(raw []byte) string {
	var items []json.RawMessage
	if json.Unmarshal(raw, &items) != nil || len(items) == 0 {
		return "[]"
	}
	parts := make([]string, len(items))
	for k, it := range items {
		parts[k] = "      " + string(it)
	}
	return "[\n" + strings.Join(parts, ",\n") + "\n    ]"
}

func appendPath(p []any, k any) []any {
	out := make([]any, len(p), len(p)+1)
	copy(out, p)
	return append(out, k)
}

// parseReportFindings checks the input as Claude Code's zod schema iVl
// does (a strict object; findings' objects drop unknown keys) and
// returns its issues in zod's order.
func parseReportFindings(input json.RawMessage) (ReportFindingsInput, []inputIssue) {
	var out ReportFindingsInput
	var issues []inputIssue
	keys, raw, ok := orderedObject(input)
	if !ok {
		return out, []inputIssue{{code: "invalid_type", path: []any{}, expected: "object", received: jsonType(input)}}
	}
	if v, ok := raw["level"]; ok {
		if s, isStr := stringOf(v); isStr && contains(reviewLevels, s) {
			out.Level = s
		} else {
			issues = append(issues, inputIssue{code: "invalid_value", path: []any{"level"}, values: reviewLevels})
		}
	}
	f, ok := raw["findings"]
	switch {
	case !ok:
		issues = append(issues, inputIssue{code: "invalid_type", path: []any{"findings"}, expected: "array", received: "undefined"})
	case jsonType(f) != "array":
		issues = append(issues, inputIssue{code: "invalid_type", path: []any{"findings"}, expected: "array", received: jsonType(f)})
	default:
		var items []json.RawMessage
		_ = json.Unmarshal(f, &items)
		before := len(issues)
		out.Findings = make([]Finding, 0, len(items))
		for i, it := range items {
			fd, fi := parseFinding(it, []any{"findings", i})
			issues = append(issues, fi...)
			out.Findings = append(out.Findings, fd)
		}
		if len(issues) == before && len(items) > reportFindingsMax {
			issues = append(issues, inputIssue{code: "too_big", path: []any{"findings"}, origin: "array", maximum: reportFindingsMax})
		}
	}
	var extra []string
	for _, k := range keys {
		if k != "level" && k != "findings" {
			extra = append(extra, k)
		}
	}
	if len(extra) > 0 {
		issues = append(issues, inputIssue{code: "unrecognized_keys", path: []any{}, keys: extra})
	}
	return out, issues
}

func parseFinding(v json.RawMessage, path []any) (Finding, []inputIssue) {
	var f Finding
	var issues []inputIssue
	_, raw, ok := orderedObject(v)
	if !ok {
		return f, []inputIssue{{code: "invalid_type", path: path, expected: "object", received: jsonType(v)}}
	}
	str := func(key string, required bool, maxLen int, dst *string) {
		p := appendPath(path, key)
		v, ok := raw[key]
		if !ok {
			if required {
				issues = append(issues, inputIssue{code: "invalid_type", path: p, expected: "string", received: "undefined"})
			}
			return
		}
		s, isStr := stringOf(v)
		if !isStr {
			issues = append(issues, inputIssue{code: "invalid_type", path: p, expected: "string", received: jsonType(v)})
			return
		}
		if maxLen > 0 && utf16Len(s) > maxLen {
			issues = append(issues, inputIssue{code: "too_big", path: p, origin: "string", maximum: int64(maxLen)})
			return
		}
		*dst = s
	}
	enum := func(key string, values []string, dst *string) {
		v, ok := raw[key]
		if !ok {
			return
		}
		s, isStr := stringOf(v)
		if !isStr || !contains(values, s) {
			issues = append(issues, inputIssue{code: "invalid_value", path: appendPath(path, key), values: values})
			return
		}
		*dst = s
	}
	str("file", true, 0, &f.File)
	if v, ok := raw["line"]; ok {
		p := appendPath(path, "line")
		if jsonType(v) != "number" {
			issues = append(issues, inputIssue{code: "invalid_type", path: p, expected: "number", received: jsonType(v)})
		} else {
			n, _ := strconv.ParseFloat(string(v), 64)
			switch {
			case n != math.Trunc(n) || math.IsInf(n, 0):
				issues = append(issues, inputIssue{code: "invalid_type", path: p, expected: "int", received: "number"})
			case n > 9007199254740991:
				issues = append(issues, inputIssue{code: "too_big", path: p, origin: "int", maximum: 9007199254740991})
			case n < -9007199254740991:
				issues = append(issues, inputIssue{code: "too_small", path: p, origin: "int", maximum: -9007199254740991})
			default:
				l := int64(n)
				f.Line = &l
			}
		}
	}
	str("summary", true, 0, &f.Summary)
	str("short_summary", false, 60, &f.ShortSummary)
	str("failure_scenario", true, 0, &f.FailureScenario)
	str("category", false, 40, &f.Category)
	enum("severity", findingSev, &f.Severity)
	str("branch", false, 0, &f.Branch)
	enum("verdict", findingVerdict, &f.Verdict)
	enum("outcome", findingOutcome, &f.Outcome)
	return f, issues
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func stringOf(v json.RawMessage) (string, bool) {
	var s string
	if jsonType(v) != "string" || json.Unmarshal(v, &s) != nil {
		return "", false
	}
	return s, true
}

// orderedObject decodes a JSON object keeping its keys' order.
func orderedObject(v json.RawMessage) ([]string, map[string]json.RawMessage, bool) {
	if jsonType(v) != "object" {
		return nil, nil, false
	}
	dec := json.NewDecoder(strings.NewReader(string(v)))
	if _, err := dec.Token(); err != nil {
		return nil, nil, false
	}
	var keys []string
	raw := map[string]json.RawMessage{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, nil, false
		}
		k, _ := t.(string)
		var val json.RawMessage
		if err := dec.Decode(&val); err != nil {
			return nil, nil, false
		}
		if _, seen := raw[k]; !seen {
			keys = append(keys, k)
		}
		raw[k] = val
	}
	return keys, raw, true
}

// Limits of Claude Code's formatter (bW): the parameters and the other
// issues it lists, the length of a message and of a zod error message.
const (
	issueListMax  = 20
	issueMsgMax   = 500
	zodMessageMax = 4000
	pathShownMax  = 64
	pathTailMax   = 24
)

// formatInputIssues is Claude Code 2.1.337's bW: the text of an input
// that does not match a tool's schema. When every issue is of another
// kind than a missing, mistyped or unexpected parameter, it is zod's
// own message (the issues as JSON).
func formatInputIssues(tool string, issues []inputIssue) string {
	other := func(i inputIssue) bool { return i.code != "invalid_type" && i.code != "unrecognized_keys" }
	allOther := true
	for _, i := range issues {
		if !other(i) {
			allOther = false
		}
	}
	if allOther {
		parts := make([]string, len(issues))
		for k, i := range issues {
			parts[k] = "  " + i.jsonOf()
		}
		msg := "[\n" + strings.Join(parts, ",\n") + "\n]"
		if utf16Len(msg) <= zodMessageMax && pathsPlain(issues) {
			return msg
		}
	}
	var missing, unexpected [][]any
	var mistyped, others []inputIssue
	for _, i := range issues {
		switch {
		case i.code == "invalid_type" && i.received == "undefined":
			missing = append(missing, i.path)
		case i.code == "unrecognized_keys":
			for _, k := range i.keys {
				unexpected = append(unexpected, appendPath(i.path, k))
			}
		case i.code == "invalid_type":
			mistyped = append(mistyped, i)
		default:
			others = append(others, i)
		}
	}
	total := len(missing) + len(unexpected) + len(mistyped)
	d := issueListMax
	if total == issueListMax+1 {
		d = total
	}
	missing = missing[:min(len(missing), d)]
	mistyped = mistyped[:min(len(mistyped), d-len(missing))]
	unexpected = unexpected[:min(len(unexpected), d-len(missing)-len(mistyped))]
	var u []string
	for _, p := range missing {
		u = append(u, "The required parameter `"+issuePath(p)+"` is missing")
	}
	for _, p := range unexpected {
		u = append(u, "An unexpected parameter `"+issuePath(p)+"` was provided")
	}
	for _, i := range mistyped {
		u = append(u, "The parameter `"+issuePath(i.path)+"` type is expected as `"+i.expected+"` but provided as `"+i.received+"`")
	}
	if y := total - len(u); y > 0 {
		u = append(u, fmt.Sprintf("(%d more %s not listed)", y, map[bool]string{true: "parameter", false: "parameters"}[y == 1]))
	}
	for k, i := range others {
		if k == issueListMax {
			break
		}
		a := issuePath(i.path)
		m := "The input"
		if a != "" {
			m = "The parameter `" + a + "`"
		}
		msg := strings.TrimPrefix(i.message(), "Invalid input: ")
		if msg == "Invalid input" {
			msg = ""
		}
		msg = truncateIssue(msg, issueMsgMax)
		if msg != "" {
			u = append(u, m+" is invalid: "+msg)
		} else {
			u = append(u, m+" is invalid")
		}
	}
	if s := len(others) - issueListMax; s > 0 {
		u = append(u, fmt.Sprintf("(%d more %s not listed)", s, map[bool]string{true: "issue", false: "issues"}[s == 1]))
	}
	word := "issue"
	if len(u) > 1 {
		word = "issues"
	}
	return tool + " failed due to the following " + word + ":\n" + strings.Join(u, "\n")
}

// truncateIssue is Claude Code's Zd: a message cut at n with the count
// of what was cut.
func truncateIssue(s string, n int) string {
	u := utf16.Encode([]rune(s))
	if len(u) <= n {
		return s
	}
	return string(utf16.Decode(u[:n])) + fmt.Sprintf("… [+%d chars]", len(u)-n)
}

// pathsPlain is Claude Code's T: no key of a path needs escaping.
func pathsPlain(issues []inputIssue) bool {
	for _, i := range issues {
		for _, p := range i.path {
			if s, ok := p.(string); ok && pathKey(s) != s {
				return false
			}
		}
	}
	return true
}

// issuePath is Claude Code's E: "findings[0].file".
func issuePath(p []any) string {
	if len(p) == 0 {
		return ""
	}
	var b strings.Builder
	for k, x := range p {
		switch v := x.(type) {
		case int:
			fmt.Fprintf(&b, "[%d]", v)
		default:
			if k > 0 {
				b.WriteByte('.')
			}
			fmt.Fprint(&b, v)
		}
	}
	return pathKey(b.String())
}

func invisible(r rune) bool {
	switch {
	case unicode.IsControl(r), unicode.Is(unicode.Cf, r), unicode.Is(unicode.Cs, r),
		unicode.Is(unicode.Zl, r), unicode.Is(unicode.Zp, r):
		return true
	case r == 0x034F, r == 0x115F, r == 0x1160, r == 0x17B4, r == 0x17B5, r == 0x2065, r == 0x3164, r == 0xFFA0:
		return true
	case r >= 0x180B && r <= 0x180F, r >= 0xFE00 && r <= 0xFE0F, r >= 0xFFF0 && r <= 0xFFF8, r >= 0xE0000 && r <= 0xE0FFF:
		return true
	}
	return false
}

func shownRune(r rune, edge bool) string {
	if edge || invisible(r) {
		return fmt.Sprintf("\\u{%X}", r)
	}
	switch r {
	case '`':
		return "'"
	case '<':
		return "‹"
	case '>':
		return "›"
	}
	return string(r)
}

// pathKey is Claude Code's oln: a key as the message shows it, its
// invisible characters and its leading or trailing spaces escaped, and
// a long one cut in the middle.
func pathKey(t string) string {
	lead := len(t) - len(strings.TrimLeftFunc(t, unicode.IsSpace))
	trail := len(strings.TrimRightFunc(t, unicode.IsSpace))
	var r, o strings.Builder
	h, c := 0, 0
	for _, ch := range t {
		r.WriteString(shownRune(ch, c < lead || c >= trail))
		c += utf8.RuneLen(ch)
		if utf16Len(r.String()) <= pathShownMax-pathTailMax {
			o.Reset()
			o.WriteString(r.String())
			h = c
		}
		if utf16Len(r.String()) > pathShownMax {
			break
		}
	}
	if utf16Len(r.String()) <= pathShownMax {
		return r.String()
	}
	runes := []rune(t)
	l, p := "", len(t)
	for k := len(runes) - 1; k >= 0; k-- {
		d := p - utf8.RuneLen(runes[k])
		f := shownRune(runes[k], d < lead || d >= trail) + l
		if utf16Len(f) > pathTailMax {
			break
		}
		l, p = f, d
	}
	g := utf8.RuneCountInString(t[h:p])
	return fmt.Sprintf("%s… [+%d %s] …%s", o.String(), g, map[bool]string{true: "char", false: "chars"}[g == 1], l)
}
