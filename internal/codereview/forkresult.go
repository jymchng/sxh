package codereview

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode"
)

// FormatReviewResult is FormatForkResult for a review whose filter hid
// every finding (allHidden): Claude Code 2.1.351 says "No important
// findings." in place of "Code review found no issues.".
func FormatReviewResult(text string, allHidden bool) string {
	out := FormatForkResult(text, "")
	if allHidden {
		out = strings.Replace(out, "Code review found no issues.", "No important findings.", 1)
	}
	return out
}

// FormatForkResult is Claude Code 2.1.337's formatForegroundForkResult of
// /code-review (io, XKl): the result of a review run in the foreground in
// a forked subagent is shown to the user, and the JSON array of findings
// the text recipe returns becomes a numbered list. Text that holds no
// such array stays as it is. printFormat is the print mode's output
// format ("text" or "json" leave the result alone).
func FormatForkResult(text, printFormat string) string {
	if printFormat == "text" || printFormat == "json" {
		return text
	}
	if strings.HasPrefix(strings.TrimLeft(text, " \t\r\n\v\f\u00a0\ufeff"), "[") {
		if s, ok := formatFindingsJSON(text); ok {
			return s
		}
	}
	return jsonFence.ReplaceAllStringFunc(text, func(m string) string {
		sub := jsonFence.FindStringSubmatch(m)
		if s, ok := formatFindingsJSON(sub[1]); ok {
			return s
		}
		return m
	})
}

// jsonFence is Claude Code qs: /^```json[ \t]*\r?\n([\s\S]*?)^```[ \t]*$/gim.
var jsonFence = regexp.MustCompile("(?im)^```json[ \\t]*\\r?\\n((?s:.*?))^```[ \\t]*$")

// Severity labels of the formatted list: Claude Code 2.1.351 (live,
// docs/cc-parity/captures/cc-2.1.351/code-review) names no severity for
// an important finding and uses no emoji.
var severityLabels = map[string]string{
	"important":    "",
	"pre_existing": "Pre-existing",
	"nit":          "Nit",
}

var severityOrder = []string{"important", "pre_existing", "nit", ""}

// categoryLabels label a finding's category (2.1.351): it comes before
// the severity.
var categoryLabels = map[string]string{"security": "Security", "review-md": "REVIEW.md"}

type forkFinding struct {
	file, line, summary, failure, severity, category string
	// branch is the finding's branch in a review of a stack (--stack,
	// Claude Code 2.1.352): the list is shown by branch.
	branch string
	// lineZero: the line is the number 0 (falsy, as no line).
	lineZero bool
}

// parseFindings is Claude Code $Zi: an array of objects with a string
// file and summary, a number or string line, a string failure_scenario
// and a severity read loosely ("Pre-existing" is pre_existing; anything
// else is none).
func parseFindings(s string) ([]forkFinding, bool) {
	var raw []map[string]json.RawMessage
	if err := json.Unmarshal([]byte(strings.TrimSpace(s)), &raw); err != nil {
		return nil, false
	}
	out := make([]forkFinding, 0, len(raw))
	for _, o := range raw {
		if o == nil {
			return nil, false
		}
		var f forkFinding
		if json.Unmarshal(o["file"], &f.file) != nil || json.Unmarshal(o["summary"], &f.summary) != nil {
			return nil, false
		}
		if l, ok := o["line"]; ok && string(l) != "null" {
			var n json.Number
			d := json.NewDecoder(strings.NewReader(string(l)))
			d.UseNumber()
			if d.Decode(&n) == nil {
				f.line = jsNumber(n)
				f.lineZero = f.line == "0"
			} else if json.Unmarshal(l, &f.line) != nil {
				return nil, false
			}
		}
		if fs, ok := o["failure_scenario"]; ok && string(fs) != "null" {
			if json.Unmarshal(fs, &f.failure) != nil {
				return nil, false
			}
		}
		if sv, ok := o["severity"]; ok {
			var v string
			if json.Unmarshal(sv, &v) == nil {
				v = strings.ToLower(strings.TrimSpace(v))
				v = regexp.MustCompile(`[-\s]+`).ReplaceAllString(v, "_")
				if _, known := severityLabels[v]; known {
					f.severity = v
				}
			}
		}
		if b, ok := o["branch"]; ok {
			_ = json.Unmarshal(b, &f.branch)
		}
		if c, ok := o["category"]; ok {
			var v string
			if json.Unmarshal(c, &v) == nil {
				if _, known := categoryLabels[v]; known {
					f.category = v
				}
			}
		}
		out = append(out, f)
	}
	return out, true
}

// jsNumber prints a JSON number as JavaScript's String(number) does.
func jsNumber(n json.Number) string {
	f, err := n.Float64()
	if err != nil {
		return n.String()
	}
	if f == float64(int64(f)) && f < 1e21 && f > -1e21 {
		return fmt.Sprintf("%d", int64(f))
	}
	return strings.TrimSuffix(fmt.Sprintf("%g", f), "+00")
}

func formatFindingsJSON(s string) (string, bool) {
	return formatFindings(s, false)
}

// formatFindings formats a list of findings as Claude Code 2.1.351
// does: most severe first, each labelled with its category and its
// severity (none for an important one), counted by category, else by
// severity. filtered is a list whose minor findings were hidden: when
// none is left it says so.
func formatFindings(s string, filtered bool) (string, bool) {
	list, ok := parseFindings(s)
	if !ok {
		return "", false
	}
	if len(list) == 0 {
		if filtered {
			return "No important findings.", true
		}
		return "Code review found no issues.", true
	}
	// Claude Code 2.1.352 (D352-01, live 2.1.353): findings that name a
	// branch are shown by branch, under "### Branch `name`", in the
	// order the branches first appear; those without a branch come
	// first, with no heading. Each group is a list of its own.
	var names []string
	groups := map[string][]forkFinding{}
	for _, f := range list {
		if _, seen := groups[f.branch]; !seen && f.branch != "" {
			names = append(names, f.branch)
		}
		groups[f.branch] = append(groups[f.branch], f)
	}
	if len(names) == 0 {
		return formatFindingList(list), true
	}
	var parts []string
	if g := groups[""]; len(g) > 0 {
		parts = append(parts, formatFindingList(g))
	}
	for _, n := range names {
		parts = append(parts, "### Branch "+codeSpan(sanitize(n))+"\n\n"+formatFindingList(groups[n]))
	}
	return strings.Join(parts, "\n\n"), true
}

// codeSpan writes s as a Markdown code span: the backticks around it
// outnumber any run of them inside.
func codeSpan(s string) string {
	run, longest := 0, 0
	for _, r := range s {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	q := strings.Repeat("`", longest+1)
	return q + s + q
}

// formatFindingList is one list: its count line and its numbered
// findings, most severe first.
func formatFindingList(list []forkFinding) string {
	var ordered []forkFinding
	for _, sev := range severityOrder {
		for _, f := range list {
			if f.severity == sev {
				ordered = append(ordered, f)
			}
		}
	}
	count := map[string]int{}
	for _, f := range ordered {
		switch {
		case f.category != "":
			count[f.category]++
		case f.severity == "":
			count["ungraded"]++
		case f.severity != "important":
			count[f.severity]++
		}
	}
	var counts []string
	for _, k := range []string{"security", "review-md", "pre_existing", "nit", "ungraded"} {
		if n := count[k]; n > 0 {
			counts = append(counts, fmt.Sprintf("%d %s", n, countWords[k]))
		}
	}
	items := make([]string, len(ordered))
	for i, f := range ordered {
		p := f.file
		if f.line != "" && !f.lineZero {
			p = f.file + ":" + f.line
		}
		y := ""
		if f.failure != "" {
			y = "\n\nFailure scenario: " + f.failure
		}
		a := fmt.Sprintf("%d. ", i+1)
		var labels []string
		if c := categoryLabels[f.category]; c != "" {
			labels = append(labels, c)
		}
		switch {
		case f.severity == "":
			labels = append(labels, "Ungraded")
		case severityLabels[f.severity] != "":
			labels = append(labels, severityLabels[f.severity])
		}
		h := ""
		if len(labels) > 0 {
			h = strings.Join(labels, " · ") + " "
		}
		item := sanitize(a + h + "`" + p + "`: " + f.summary + y)
		items[i] = indentLines(item, strings.Repeat(" ", len(a)))
	}
	m := ""
	if len(counts) > 0 && len(ordered) > 1 {
		m = " (" + strings.Join(counts, ", ") + ")"
	}
	return fmt.Sprintf("%d %s%s:\n\n%s", len(ordered), plural(len(ordered), "finding", "findings"), m, strings.Join(items, "\n\n"))
}

var countWords = map[string]string{
	"security": "security", "review-md": "REVIEW.md", "pre_existing": "pre-existing", "nit": "nit", "ungraded": "ungraded",
}

// indentLines indents every line after a newline that is not empty
// (/\n(?=[^\n])/g).
func indentLines(s, pad string) string {
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		b.WriteByte(s[i])
		if s[i] == '\n' && i+1 < len(s) && s[i+1] != '\n' {
			b.WriteString(pad)
		}
	}
	return b.String()
}

// sanitize is Claude Code wF: control and invisible characters are made
// visible (newlines and tabs stay; emoji sequences keep their joiners and
// selectors).
func sanitize(s string) string {
	rs := []rune(s)
	var b strings.Builder
	pictographic := func(r rune) bool { return r >= 0x1F000 || (r >= 0x2600 && r <= 0x27BF) || (r >= 0x2190 && r <= 0x21FF) }
	for i, r := range rs {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case r == 27:
			b.WriteRune('\u241B')
		case r < 32:
			b.WriteRune(0x2400 + r)
		case r == 127:
			b.WriteRune('\u2421')
		case (r == 0xFE0F || r == 0xFE0E || r == 0x200D) && i > 0 && pictographic(rs[i-1]):
			b.WriteRune(r)
		case r == 0x200D && i > 0 && (rs[i-1] == 0xFE0F || (rs[i-1] >= 0x1F3FB && rs[i-1] <= 0x1F3FF)):
			b.WriteRune(r)
		case r >= 0xE0020 && r <= 0xE007F && i > 0 && (rs[i-1] == 0x1F3F4 || (rs[i-1] >= 0xE0020 && rs[i-1] <= 0xE007F)):
			b.WriteRune(r)
		case r == 0x2028 || r == 0x2029 || (r >= 0x80 && r < 0xA0) || unicode.Is(unicode.Cf, r) || defaultIgnorable(r):
			fmt.Fprintf(&b, "\\u{%X}", r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// defaultIgnorable covers Default_Ignorable_Code_Point outside Cf.
func defaultIgnorable(r rune) bool {
	switch {
	case r == 0x034F, r == 0x115F, r == 0x1160, r == 0x17B4, r == 0x17B5, r == 0x3164, r == 0xFFA0:
		return true
	case r >= 0x180B && r <= 0x180F, r >= 0xFE00 && r <= 0xFE0F, r >= 0xFFF0 && r <= 0xFFF8, r >= 0x2065 && r <= 0x2069:
		return true
	case r >= 0xE0000 && r <= 0xE0FFF:
		return true
	}
	return false
}
