package agents

import (
	"strings"
)

// Agent mentions (COMP-18). A user prompt that names an agent definition
// with "@agent-<name>" (the form the TUI's "@" completion inserts) or
// `@"<name> (agent)"` (the form Claude Code's "@" list inserts) asks for
// that agent explicitly. The daemon turns such a mention into Claude
// Code's system note after the prompt asking the model to invoke the
// agent (application/mentions.go); it never spawns a child by itself.

// MentionedAgents returns the names of the definitions the input
// mentions, in order of first mention, each once. Names that no
// definition in defs carries are ignored. A name is what Claude Code
// 2.1.337 reads after "@agent-" (its p3r: [\w:.@-]+), so a plugin's
// agent is named as it is listed, "@agent-<plugin>:<name>"; the name is
// looked up as written, then with "agent-" in front (G9o: an agent
// called "agent-x"). Unlike Claude Code, a "." , ":" or "@" that ends
// the mention is taken as the sentence's when the name with it is not
// an agent's. A mention must start the input or follow whitespace, an
// opening bracket or a quote, so e-mail addresses and paths do not
// count.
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
			for j < len(name) && (nameByte(name[j]) || strings.IndexByte(":.@", name[j]) >= 0) {
				j++
			}
			name = name[:j]
			for {
				if known[name] || known["agent-"+name] {
					break
				}
				cut := strings.TrimRight(name, ":.@")
				if cut == name {
					break
				}
				name = cut
			}
			if !known[name] {
				name = "agent-" + name
			}
			add(name)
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

func mentionBoundary(b byte) bool {
	switch b {
	case ' ', '\t', '\n', '\r', '(', '[', '{', '"', '\'', ',', ';':
		return true
	}
	return false
}

func nameByte(b byte) bool {
	return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || b == '-' || b == '_'
}
