// Package extensions discovers user-defined commands and skills on disk
// (project scope only for trusted workspaces; the caller decides) and
// renders command templates. It is pure: no daemon services, no events.
package extensions

import (
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// Frontmatter is the parsed YAML-subset header of a command or skill
// file. Only the subset used by command/skill files is supported:
// "key: value" scalars (optionally quoted), inline lists "[a, b]",
// comma-separated lists, block lists ("- item" lines) and folded or
// literal block scalars (joined with spaces).
type Frontmatter map[string][]string

// Get returns the scalar value of key ("" when absent). A list value is
// joined with ", ".
func (f Frontmatter) Get(key string) string {
	return strings.Join(f[key], ", ")
}

// List returns the list value of key. A scalar containing commas is
// split, matching Claude Code's "allowed-tools: Read, Grep" form.
func (f Frontmatter) List(key string) []string {
	v := f[key]
	if len(v) != 1 {
		return append([]string(nil), v...)
	}
	return splitList(v[0])
}

// Bool reports a boolean key; def is returned when absent or unparsable.
func (f Frontmatter) Bool(key string, def bool) bool {
	switch strings.ToLower(f.Get(key)) {
	case "true", "yes", "on":
		return true
	case "false", "no", "off":
		return false
	}
	return def
}

// splitList splits "a, b(c, d), e" on top-level commas (commas inside
// parentheses belong to a permission rule such as "Bash(git add:*)").
func splitList(s string) []string {
	var out []string
	depth, start := 0, 0
	flush := func(end int) {
		if p := unquote(strings.TrimSpace(s[start:end])); p != "" {
			out = append(out, p)
		}
	}
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				flush(i)
				start = i + 1
			}
		}
	}
	flush(len(s))
	return out
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' && s[len(s)-1] == '"' || s[0] == '\'' && s[len(s)-1] == '\'') {
		return s[1 : len(s)-1]
	}
	return s
}

// ParseFrontmatter splits a markdown document into its frontmatter and
// body. A document without a leading "---" line has no frontmatter and
// is returned whole as the body.
func ParseFrontmatter(doc string) (Frontmatter, string) {
	fm := Frontmatter{}
	doc = strings.TrimPrefix(doc, "\xef\xbb\xbf")
	norm := strings.ReplaceAll(doc, "\r\n", "\n")
	if !strings.HasPrefix(norm, "---\n") {
		return fm, norm
	}
	rest := norm[4:]
	var head, body string
	switch {
	case strings.HasPrefix(rest, "---\n"):
		head, body = "", rest[4:]
	case rest == "---":
		head, body = "", ""
	default:
		if i := strings.Index(rest, "\n---\n"); i >= 0 {
			head, body = rest[:i], rest[i+5:]
		} else if strings.HasSuffix(rest, "\n---") {
			head, body = rest[:len(rest)-4], ""
		} else {
			return fm, norm
		}
	}

	broken := yamlBroken(head)
	var key string
	var block []string // lines of a block scalar
	blockMode := false
	for _, line := range strings.Split(head, "\n") {
		trimmed := strings.TrimSpace(line)
		indented := strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if key != "" && (strings.HasPrefix(trimmed, "- ") || trimmed == "-") && !blockMode {
			if item := unquote(strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))); item != "" {
				fm[key] = append(fm[key], item)
			}
			continue
		}
		if key != "" && indented {
			if blockMode || len(fm[key]) <= 1 {
				if !blockMode && len(fm[key]) == 1 && block == nil {
					block = []string{fm[key][0]} // plain scalar continued on the next line
				}
				block = append(block, trimmed)
				fm[key] = []string{strings.Join(block, " ")}
			}
			continue
		}
		i := strings.Index(trimmed, ":")
		if i <= 0 {
			continue
		}
		key = strings.TrimSpace(trimmed[:i])
		val := strings.TrimSpace(trimmed[i+1:])
		block, blockMode = nil, false
		switch {
		case val == "":
			fm[key] = nil
		case val == "|" || val == ">" || val == "|-" || val == ">-":
			fm[key] = nil
			blockMode = true
		case key != "argument-hint" && strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]"):
			// (an argument hint such as "[who] [when]" is text, not a list)
			fm[key] = splitList(val[1 : len(val)-1])
			if fm[key] == nil {
				fm[key] = []string{}
			}
		case key == "disallowed-tools" && strings.HasPrefix(val, "["):
			// A list left open ("[Bash, Write") still names its tools:
			// a missing bracket does not let them through.
			fm[key] = splitList(val[1:])
		default:
			fm[key] = []string{unquote(val)}
		}
	}
	if broken {
		fm = restrictionsOf(fm)
	}
	return fm, body
}

// restrictionsOf is what stays of a frontmatter that is not YAML: the
// keys that keep a skill or command from something, as far as they could
// be read. Claude Code 2.1.358 drops the whole frontmatter; sxh does not
// lift a restriction its author wrote because another line is malformed
// (docs/differences-from-cc.md).
func restrictionsOf(fm Frontmatter) Frontmatter {
	out := Frontmatter{}
	if fm.Bool("disable-model-invocation", false) {
		out["disable-model-invocation"] = []string{"true"}
	}
	if v := fm.List("disallowed-tools"); len(v) > 0 {
		out["disallowed-tools"] = v
	}
	// The other keys that narrow: who may call the skill, where it is
	// offered, and the agent it is handed to.
	if !fm.Bool("user-invocable", true) {
		out["user-invocable"] = []string{"false"}
	}
	if v := fm.List("paths"); len(v) > 0 {
		out["paths"] = v
	}
	if strings.EqualFold(fm.Get("context"), "fork") {
		out["context"] = []string{"fork"}
		if a := fm.Get("agent"); a != "" {
			out["agent"] = []string{a}
		}
	}
	return out
}

// yamlBroken reports whether a frontmatter is not YAML even with its
// odd values quoted. Claude Code 2.1.358 then reads the file as if it
// had no frontmatter (sxh keeps its restrictions, restrictionsOf): a skill is listed by its text's first line (live,
// capture cc-2.1.358/extensions-runtime, case sk1 `brokenyaml`:
// "description: [unclosed" followed by an indented "bad: : :"). A lone
// "description: [unclosed" is kept (`onebad` of sk3): before it gives
// up, Claude Code quotes the values of "key: value" lines that hold one
// of {}[]*&#!|>%@` or ": " (the pattern is in the bundle's string
// table) and reads the YAML again.
func yamlBroken(head string) bool {
	var n yaml.Node
	if yaml.Unmarshal([]byte(head), &n) == nil {
		return false
	}
	lines := strings.Split(head, "\n")
	for i, line := range lines {
		m := yamlKeyLine.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		v := m[2]
		if len(v) >= 2 && (v[0] == '"' && v[len(v)-1] == '"' || v[0] == '\'' && v[len(v)-1] == '\'') {
			continue
		}
		// (a block scalar's mark stays: what Claude Code does with one
		// in a frontmatter it reads a second time was not seen)
		if t := strings.TrimSpace(v); strings.HasPrefix(t, "|") || strings.HasPrefix(t, ">") {
			continue
		}
		if yamlOdd.MatchString(v) {
			lines[i] = m[1] + `: "` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(v) + `"`
		}
	}
	return yaml.Unmarshal([]byte(strings.Join(lines, "\n")), &n) != nil
}

var (
	yamlKeyLine = regexp.MustCompile(`^([a-zA-Z_-]+):\s+(.+)$`)
	yamlOdd     = regexp.MustCompile("[{}\\[\\]*&#!|>%@`]|: ")
)
