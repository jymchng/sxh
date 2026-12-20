package permissions

import (
	"bytes"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// MCP parameter rules (Claude Code 2.1.352):
// "mcp__<server>__<tool>(<param>:<pattern>)" in permissions.deny and
// permissions.ask names one parameter of one MCP tool's input.
//
// The text in parentheses is split at its first ":" ("a:b:c" is the
// parameter a with the pattern "b:c"). The rule matches a call when the
// parameter is present and not null, and
//
//   - a string, trimmed, equals the pattern, letter case ignored; "*"
//     in the pattern is any run of characters, line breaks included,
//     and no other character is special ("?" and "\" are literal);
//   - a number or a boolean matches by its JSON text (5 and 5.0 are
//     "5");
//   - a list has an item that matches;
//   - an object always matches (it cannot be compared).
//
// (Live, 2.1.352: docs/cc-parity/captures/cc-2.1.353/mcp-param-rules.)

// mcpParamReason opens what Claude Code says of an MCP rule whose
// parentheses cannot be used.
const mcpParamReason = "Parentheses in an MCP rule work only in deny and ask rules on one tool, as in mcp__server__tool(param:value). "

// MCPParamRuleProblem says, in Claude Code 2.1.352's words, why a rule
// "mcp__…(…)" cannot be used with the given effect ("" when it can, and
// for a rule that is not an MCP rule with parentheses).
func MCPParamRuleProblem(text string, effect Effect) string {
	text = strings.TrimSpace(text)
	open := strings.IndexByte(text, '(')
	if !strings.HasPrefix(text, "mcp__") || open < 0 || !strings.HasSuffix(text, ")") {
		return ""
	}
	name, spec := text[:open], text[open+1:len(text)-1]
	server, tool, _ := strings.Cut(strings.TrimPrefix(name, "mcp__"), "__")
	if tool == "" || tool == "*" {
		// A whole server or every tool of one.
		return mcpParamReason + `Use "` + name + `" without parentheses, or use "mcp__` + server + `__*" for all tools`
	}
	param, _, hasParam := strings.Cut(spec, ":")
	if (effect == Deny || effect == Ask) && hasParam && param != "" {
		return ""
	}
	return mcpParamReason + `Use "` + name + `" without parentheses. For all tools of a server, use "mcp__` + server +
		`__*" for the server "` + server + `", or "` + name + `__*" for a server named "` + strings.TrimPrefix(name, "mcp__") + `"`
}

// matchParamRule reports whether the "param:pattern" of an MCP
// parameter rule matches the input of a call.
func matchParamRule(spec string, input json.RawMessage) bool {
	param, pattern, ok := strings.Cut(spec, ":")
	if !ok || len(input) == 0 {
		return false
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(input, &obj); err != nil {
		return false
	}
	raw, present := obj[param]
	if !present {
		return false
	}
	return matchParamValue(pattern, raw)
}

func matchParamValue(pattern string, raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return false
	}
	switch raw[0] {
	case 'n': // null
		return false
	case '{':
		return true
	case '[':
		var items []json.RawMessage
		if err := json.Unmarshal(raw, &items); err != nil {
			return false
		}
		for _, it := range items {
			if matchParamValue(pattern, it) {
				return true
			}
		}
		return false
	case '"':
		var s string
		if err := json.Unmarshal(raw, &s); err != nil {
			return false
		}
		return matchParamText(pattern, strings.TrimSpace(s))
	case 't', 'f':
		return matchParamText(pattern, string(raw))
	}
	var f float64
	if err := json.Unmarshal(raw, &f); err != nil {
		return false
	}
	// The number as JavaScript prints it: 5.0 is "5".
	text := strconv.FormatFloat(f, 'f', -1, 64)
	if f >= 1e21 || f <= -1e21 {
		text = strconv.FormatFloat(f, 'g', -1, 64)
	}
	return matchParamText(pattern, text)
}

var paramPatternCache sync.Map // pattern -> *regexp.Regexp

// matchParamText compares a whole value with a pattern, letter case
// ignored; "*" is the only wildcard.
func matchParamText(pattern, value string) bool {
	var re *regexp.Regexp
	if v, ok := paramPatternCache.Load(pattern); ok {
		re, _ = v.(*regexp.Regexp)
	} else {
		parts := strings.Split(pattern, "*")
		for i, p := range parts {
			parts[i] = regexp.QuoteMeta(p)
		}
		re, _ = regexp.Compile(`(?is)^` + strings.Join(parts, `.*`) + `$`)
		paramPatternCache.Store(pattern, re)
	}
	return re != nil && re.MatchString(value)
}
