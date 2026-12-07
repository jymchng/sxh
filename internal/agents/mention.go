package agents

import (
	"strings"
)

// Agent mentions (COMP-18). A user prompt that names an agent definition
// with "@agent-<name>" (the form the TUI's "@" completion inserts) or
// `@"<name> (agent)"` asks for that agent explicitly. The daemon turns
// such a mention into a system-prompt section telling the model to
// delegate with the task tool; it never spawns a child by itself.

// MentionedAgents returns the names of the definitions the input
// mentions, in order of first mention, each once. Names that no
// definition in defs carries are ignored, as are scoped names
// ("@agent-plugin:name": no plugin source exists). A mention must start
// the input or follow whitespace, an opening bracket or a quote, so
// e-mail addresses and paths do not count.
func MentionedAgents(input string, defs []Definition) []string {
	if !HasMentionSyntax(input) {
		return nil
	}
	known := make(map[string]bool, len(defs))
	for _, d := range defs {
		known[d.Name] = true
	}
	var out []string
	seen := map[string]bool{}
	add := func(name string) {
		if name != "" && known[name] && !seen[name] {
			seen[name] = true
			out = append(out, name)
		}
	}
	for i := 0; i < len(input); i++ {
		if input[i] != '@' || (i > 0 && !mentionBoundary(input[i-1])) {
			continue
		}
		rest := input[i+1:]
		switch {
		case strings.HasPrefix(rest, "agent-"):
			name := rest[len("agent-"):]
			j := 0
			for j < len(name) && nameByte(name[j]) {
				j++
			}
			if j < len(name) && name[j] == ':' {
				continue
			}
			add(name[:j])
		case strings.HasPrefix(rest, `"`):
			end := strings.IndexByte(rest[1:], '"')
			if end < 0 {
				continue
			}
			if name, ok := strings.CutSuffix(rest[1:1+end], " (agent)"); ok {
				add(strings.TrimSpace(name))
			}
		}
	}
	return out
}

// HasMentionSyntax is a cheap pre-check: whether the input could hold an
// agent mention at all (callers skip discovery otherwise).
func HasMentionSyntax(input string) bool {
	return strings.Contains(input, "@agent-") || strings.Contains(input, ` (agent)"`)
}

// MentionSection is the system-prompt section for agents the user
// mentioned in the turn's input ("" for none).
func MentionSection(names []string) string {
	if len(names) == 0 {
		return ""
	}
	quoted := make([]string, len(names))
	for i, n := range names {
		quoted[i] = `"` + n + `"`
	}
	which := "agent " + quoted[0]
	if len(quoted) > 1 {
		which = "agents " + strings.Join(quoted, ", ")
	}
	return "# Requested agents\n\nThe user's request in this turn mentions the " + which +
		" (an @agent mention). That is an explicit request to delegate to it: call the `Agent` tool with " +
		"`subagent_type` set to that name for the part of the request it fits, and put everything it needs " +
		"in `prompt` (it does not see this conversation). Do this once per mentioned agent unless you " +
		"already did in this turn."
}

func mentionBoundary(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\r', '(', '[', '{', '"', '\'', ',', ';':
		return true
	}
	return false
}

func nameByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= '0' && b <= '9' || b == '-' || b == '_'
}
