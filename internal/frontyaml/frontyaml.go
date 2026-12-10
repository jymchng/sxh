// Package frontyaml reads the nested YAML blocks of a markdown
// document's frontmatter (a skill's or an agent's "hooks:").
package frontyaml

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
)

// Block returns, as JSON, the value of a top-level key of a
// markdown document's frontmatter written as a nested YAML block, such
// as a skill's or an agent's "hooks:" (Claude Code reads the frontmatter
// with a YAML parser; the flat Frontmatter map keeps scalars and lists
// only). It returns nil when the key is absent and an error when its
// block is not the YAML subset read here: block mappings and sequences,
// plain, quoted and block (| >) scalars, and flow values written as JSON
// ({…}, […]).
func Block(doc, key string) (json.RawMessage, error) {
	doc = strings.ReplaceAll(strings.TrimPrefix(doc, "\xef\xbb\xbf"), "\r\n", "\n")
	if !strings.HasPrefix(doc, "---\n") {
		return nil, nil
	}
	rest := doc[4:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		return nil, nil
	}
	lines := strings.Split(rest[:end], "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, " ") || strings.HasPrefix(l, "\t") {
			continue
		}
		k, v, ok := strings.Cut(l, ":")
		if !ok || strings.TrimSpace(k) != key {
			continue
		}
		var block []string
		for _, b := range lines[i+1:] {
			if strings.TrimSpace(b) != "" && !strings.HasPrefix(b, " ") && !strings.HasPrefix(b, "\t") && !strings.HasPrefix(b, "-") {
				break
			}
			block = append(block, b)
		}
		var val any
		var err error
		if s := strings.TrimSpace(v); s != "" {
			val, err = yamlScalar(s)
		} else {
			p := &yamlParser{lines: yamlLines(block)}
			val, err = p.value(-1)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", key, err)
		}
		return json.Marshal(val)
	}
	return nil, nil
}

type yamlLine struct {
	indent int
	text   string
}

func yamlLines(raw []string) []yamlLine {
	var out []yamlLine
	for _, l := range raw {
		l = strings.ReplaceAll(l, "\t", "  ")
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		out = append(out, yamlLine{indent: len(l) - len(strings.TrimLeft(l, " ")), text: t})
	}
	return out
}

type yamlParser struct {
	lines []yamlLine
	pos   int
}

// value parses the block that starts at the current line, indented more
// than parent.
func (p *yamlParser) value(parent int) (any, error) {
	if p.pos >= len(p.lines) || p.lines[p.pos].indent <= parent && !(parent >= 0 && strings.HasPrefix(p.lines[p.pos].text, "- ") && p.lines[p.pos].indent == parent) {
		return nil, nil
	}
	l := p.lines[p.pos]
	if l.text == "-" || strings.HasPrefix(l.text, "- ") {
		return p.sequence(l.indent)
	}
	return p.mapping(l.indent)
}

func (p *yamlParser) sequence(indent int) (any, error) {
	out := []any{}
	for p.pos < len(p.lines) && p.lines[p.pos].indent == indent && (p.lines[p.pos].text == "-" || strings.HasPrefix(p.lines[p.pos].text, "- ")) {
		item := strings.TrimSpace(strings.TrimPrefix(p.lines[p.pos].text, "-"))
		if item == "" {
			p.pos++
			v, err := p.value(indent)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			continue
		}
		if k, _, ok := cutKey(item); ok && k != "" {
			// "- key: value" starts a mapping whose keys line up with key.
			p.lines[p.pos] = yamlLine{indent: indent + 2, text: item}
			v, err := p.mapping(indent + 2)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
			continue
		}
		v, err := yamlScalar(item)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
		p.pos++
	}
	return out, nil
}

func (p *yamlParser) mapping(indent int) (any, error) {
	out := map[string]any{}
	for p.pos < len(p.lines) && p.lines[p.pos].indent == indent {
		l := p.lines[p.pos]
		k, v, ok := cutKey(l.text)
		if !ok {
			return nil, fmt.Errorf("line %q is not \"key: value\"", l.text)
		}
		p.pos++
		switch v {
		case "":
			child, err := p.value(indent)
			if err != nil {
				return nil, err
			}
			out[k] = child
		case "|", ">", "|-", ">-":
			var parts []string
			for p.pos < len(p.lines) && p.lines[p.pos].indent > indent {
				parts = append(parts, p.lines[p.pos].text)
				p.pos++
			}
			sep := " "
			if v[0] == '|' {
				sep = "\n"
			}
			out[k] = strings.Join(parts, sep)
		default:
			s, err := yamlScalar(v)
			if err != nil {
				return nil, err
			}
			out[k] = s
		}
	}
	return out, nil
}

// cutKey splits "key: value" (a quoted key allowed).
func cutKey(s string) (key, val string, ok bool) {
	if strings.HasPrefix(s, "\"") || strings.HasPrefix(s, "'") {
		q := s[0]
		if j := strings.IndexByte(s[1:], q); j >= 0 && strings.HasPrefix(s[j+2:], ":") {
			return s[1 : j+1], strings.TrimSpace(s[j+3:]), true
		}
		return "", "", false
	}
	i := strings.Index(s, ": ")
	if i < 0 {
		if strings.HasSuffix(s, ":") {
			return strings.TrimSpace(s[:len(s)-1]), "", true
		}
		return "", "", false
	}
	return strings.TrimSpace(s[:i]), strings.TrimSpace(s[i+2:]), true
}

// yamlScalar reads a scalar or a JSON flow value.
func yamlScalar(s string) (any, error) {
	switch {
	case strings.HasPrefix(s, "{") || strings.HasPrefix(s, "["):
		var v any
		if err := json.Unmarshal([]byte(s), &v); err != nil {
			return nil, fmt.Errorf("flow value %q: %w", s, err)
		}
		return v, nil
	case strings.HasPrefix(s, "\""):
		v, err := strconv.Unquote(s)
		if err != nil {
			return nil, fmt.Errorf("quoted value %s: %w", s, err)
		}
		return v, nil
	case strings.HasPrefix(s, "'") && strings.HasSuffix(s, "'") && len(s) >= 2:
		return strings.ReplaceAll(s[1:len(s)-1], "''", "'"), nil
	}
	if i := strings.Index(s, " #"); i >= 0 {
		s = strings.TrimSpace(s[:i])
	}
	switch s {
	case "true", "True", "TRUE":
		return true, nil
	case "false", "False", "FALSE":
		return false, nil
	case "null", "~":
		return nil, nil
	}
	if n, err := strconv.ParseFloat(s, 64); err == nil {
		return n, nil
	}
	return s, nil
}

// StripKey removes a top-level key and its indented block from
// frontmatter text (the lines between the "---" markers), for readers
// of the flat subset.
func StripKey(head, key string) string {
	lines := strings.Split(head, "\n")
	var out []string
	skip := false
	for _, l := range lines {
		top := l != "" && !strings.HasPrefix(l, " ") && !strings.HasPrefix(l, "\t")
		if top && !strings.HasPrefix(l, "-") {
			k, _, _ := strings.Cut(l, ":")
			skip = strings.TrimSpace(k) == key
		}
		if !skip {
			out = append(out, l)
		}
	}
	return strings.Join(out, "\n")
}

// MaxBytes bounds the frontmatter of a skill, command or agent from a
// project or a plugin: Claude Code 2.1.340 does not load one whose
// frontmatter is over 64 KB (or has too many YAML aliases, which sxh's
// parsers do not expand).
const MaxBytes = 64 << 10

// OverLimit is Claude Code's reason for such a file, as /status names it.
const OverLimit = "its frontmatter is over 64 KB or has too many YAML aliases"

// TooLarge reports whether doc's frontmatter (between its first two
// "---" lines) is over MaxBytes. A document without frontmatter is not.
func TooLarge(doc string) bool {
	doc = strings.TrimPrefix(doc, "\xef\xbb\xbf")
	if !strings.HasPrefix(doc, "---\n") && !strings.HasPrefix(doc, "---\r\n") {
		return false
	}
	rest := doc[strings.IndexByte(doc, '\n')+1:]
	end := strings.Index(rest, "\n---")
	if end < 0 {
		end = len(rest)
	}
	return end > MaxBytes
}
