package instructions

import (
	"path"
	"strings"
)

// ParseFrontmatter splits a leading YAML-style frontmatter block
// ("---" ... "---") from a markdown document. Only the subset used by
// instruction rules and output styles is understood: `key: value`
// scalars (optionally quoted), inline lists (`key: [a, b]`), comma
// separated scalars and block lists (`key:` followed by `- item` lines).
// Every value is returned as a list. A document without frontmatter is
// returned unchanged with a nil map.
func ParseFrontmatter(doc string) (map[string][]string, string) {
	text := strings.TrimPrefix(doc, "\ufeff")
	first, rest, ok := cutLine(text)
	if !ok || strings.TrimRight(first, " \t\r") != "---" {
		return nil, doc
	}
	meta := map[string][]string{}
	key := ""
	for {
		line, next, ok := cutLine(rest)
		if !ok && line == "" {
			return nil, doc // unterminated block: not frontmatter
		}
		rest = next
		trimmed := strings.TrimSpace(line)
		if trimmed == "---" || trimmed == "..." {
			return meta, strings.TrimLeft(rest, "\r\n")
		}
		if !ok {
			return nil, doc
		}
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		if strings.HasPrefix(trimmed, "- ") || trimmed == "-" {
			if key != "" {
				if v := unquote(strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))); v != "" {
					meta[key] = append(meta[key], v)
				}
			}
			continue
		}
		k, v, found := strings.Cut(trimmed, ":")
		if !found {
			continue
		}
		key = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		if _, dup := meta[key]; !dup {
			meta[key] = nil
		}
		switch {
		case v == "":
		case strings.HasPrefix(v, "[") && strings.HasSuffix(v, "]"):
			for _, part := range splitList(v[1 : len(v)-1]) {
				meta[key] = append(meta[key], part)
			}
		case strings.HasPrefix(v, `"`) || strings.HasPrefix(v, `'`):
			meta[key] = append(meta[key], unquote(v))
		default:
			meta[key] = append(meta[key], v)
		}
	}
}

// cutLine returns the first line (without its newline) and the rest;
// ok=false when there is no newline.
func cutLine(s string) (line, rest string, ok bool) {
	i := strings.IndexByte(s, '\n')
	if i < 0 {
		return s, "", false
	}
	return strings.TrimSuffix(s[:i], "\r"), s[i+1:], true
}

func unquote(s string) string {
	if len(s) >= 2 && (s[0] == '"' || s[0] == '\'') && s[len(s)-1] == s[0] {
		return s[1 : len(s)-1]
	}
	return s
}

// splitList splits a comma separated list, honouring quotes and braces
// (so a glob like "*.{ts,tsx}" stays whole).
func splitList(s string) []string {
	var out []string
	var cur strings.Builder
	quote := byte(0)
	depth := 0
	flush := func() {
		if v := unquote(strings.TrimSpace(cur.String())); v != "" {
			out = append(out, v)
		}
		cur.Reset()
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case quote != 0:
			if c == quote {
				quote = 0
			}
			cur.WriteByte(c)
		case c == '"' || c == '\'':
			quote = c
			cur.WriteByte(c)
		case c == '{':
			depth++
			cur.WriteByte(c)
		case c == '}':
			if depth > 0 {
				depth--
			}
			cur.WriteByte(c)
		case c == ',' && depth == 0:
			flush()
		default:
			cur.WriteByte(c)
		}
	}
	flush()
	return out
}

// FrontmatterValue returns the first value of key ("" when absent).
func FrontmatterValue(meta map[string][]string, key string) string {
	if v := meta[key]; len(v) > 0 {
		return v[0]
	}
	return ""
}

// globList expands the `paths:` values of a rule: each value may itself
// be a comma separated list.
func globList(values []string) []string {
	var out []string
	for _, v := range values {
		out = append(out, splitList(v)...)
	}
	return out
}

// MatchGlob reports whether the slash-separated relative path name
// matches pattern. The syntax is path.Match plus "**" (any number of
// path segments, including none) and "{a,b}" alternatives. A pattern
// without a slash matches the base name at any depth ("*.go" matches
// "a/b/c.go"). A leading "./" or "/" on the pattern is ignored.
func MatchGlob(pattern, name string) bool {
	pattern = strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(pattern), "./"), "/")
	if pattern == "" {
		return false
	}
	for _, p := range expandBraces(pattern, 0) {
		if !strings.Contains(p, "/") {
			p = "**/" + p
		}
		if matchSegments(strings.Split(p, "/"), strings.Split(name, "/")) {
			return true
		}
	}
	return false
}

// expandBraces expands the first-level {a,b} alternatives (bounded).
func expandBraces(p string, depth int) []string {
	open := strings.IndexByte(p, '{')
	if open < 0 || depth > 4 {
		return []string{p}
	}
	level := 0
	for i := open; i < len(p); i++ {
		switch p[i] {
		case '{':
			level++
		case '}':
			level--
			if level == 0 {
				var out []string
				for _, alt := range splitList(p[open+1 : i]) {
					out = append(out, expandBraces(p[:open]+alt+p[i+1:], depth+1)...)
					if len(out) > 64 {
						return out
					}
				}
				if len(out) == 0 {
					return []string{p[:open] + p[i+1:]}
				}
				return out
			}
		}
	}
	return []string{p}
}

func matchSegments(pat, name []string) bool {
	for len(pat) > 0 {
		if pat[0] == "**" {
			for len(pat) > 1 && pat[1] == "**" {
				pat = pat[1:]
			}
			if len(pat) == 1 {
				return true
			}
			for i := 0; i <= len(name); i++ {
				if matchSegments(pat[1:], name[i:]) {
					return true
				}
			}
			return false
		}
		if len(name) == 0 {
			return false
		}
		if ok, err := path.Match(pat[0], name[0]); err != nil || !ok {
			return false
		}
		pat, name = pat[1:], name[1:]
	}
	return len(name) == 0
}

// scanText removes HTML block comments and collects "@path" import
// tokens, both only outside fenced code blocks; imports are also ignored
// inside inline code spans.
func scanText(content string) (clean string, imports []string) {
	var out strings.Builder
	out.Grow(len(content))
	inFence := false
	fence := ""
	inComment := false
	lines := strings.SplitAfter(content, "\n")
	for _, line := range lines {
		trimmed := strings.TrimLeft(line, " \t")
		if !inComment {
			if marker := fenceMarker(trimmed); marker != "" {
				if !inFence {
					inFence, fence = true, marker
				} else if strings.HasPrefix(marker, fence) {
					inFence = false
				}
				out.WriteString(line)
				continue
			}
		}
		if inFence {
			out.WriteString(line)
			continue
		}
		kept := stripComments(line, &inComment)
		if strings.TrimSpace(kept) == "" && strings.TrimSpace(line) != "" {
			continue // the line held only a comment
		}
		out.WriteString(kept)
		imports = append(imports, importTokens(kept)...)
	}
	return out.String(), imports
}

func fenceMarker(trimmed string) string {
	for _, m := range []string{"```", "~~~"} {
		if strings.HasPrefix(trimmed, m) {
			n := 0
			for n < len(trimmed) && trimmed[n] == m[0] {
				n++
			}
			return trimmed[:n]
		}
	}
	return ""
}

func stripComments(line string, inComment *bool) string {
	var b strings.Builder
	for len(line) > 0 {
		if *inComment {
			end := strings.Index(line, "-->")
			if end < 0 {
				if strings.HasSuffix(line, "\n") {
					b.WriteString("\n")
				}
				return b.String()
			}
			line = line[end+3:]
			*inComment = false
			continue
		}
		start := strings.Index(line, "<!--")
		if start < 0 {
			b.WriteString(line)
			break
		}
		b.WriteString(line[:start])
		line = line[start+4:]
		*inComment = true
	}
	return b.String()
}

// importTokens extracts @path tokens: '@' at the start of the line or
// after whitespace, up to the next whitespace ("\ " is a literal space).
func importTokens(line string) []string {
	var out []string
	inCode := false
	for i := 0; i < len(line); i++ {
		c := line[i]
		if c == '`' {
			inCode = !inCode
			continue
		}
		if inCode || c != '@' {
			continue
		}
		if i > 0 && line[i-1] != ' ' && line[i-1] != '\t' {
			continue
		}
		var tok strings.Builder
		j := i + 1
		for j < len(line) {
			if line[j] == '\\' && j+1 < len(line) && line[j+1] == ' ' {
				tok.WriteByte(' ')
				j += 2
				continue
			}
			if line[j] == ' ' || line[j] == '\t' || line[j] == '\n' || line[j] == '\r' || line[j] == '`' {
				break
			}
			tok.WriteByte(line[j])
			j++
		}
		if t := tok.String(); t != "" && !strings.Contains(t, "@") && !strings.Contains(t, "://") {
			out = append(out, t)
		}
		i = j - 1
	}
	return out
}
