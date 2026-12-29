package instructions

import (
	"path"
	"path/filepath"
	"regexp"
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
			// A list item written without its space ("-src/**") is
			// still an item: a rule's `paths` are not lost, and the
			// rule made to apply everywhere, for a missing space.
			if key != "" && strings.HasPrefix(trimmed, "-") {
				if v := unquote(strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))); v != "" {
					meta[key] = append(meta[key], v)
				}
			}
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

// importTokenRE is Claude Code's @include pattern (bundle 2.1.337 tVr):
// '@' at the start of the text or after whitespace, then every
// character that is neither whitespace nor a backslash; "\ " is a
// literal space.
var importTokenRE = regexp.MustCompile(`(?:^|\s)@((?:[^\s\\]|\\ )+)`)

// importStartRE is the first character of a bare import path (Claude
// Code's oVr: /^[a-zA-Z0-9._-]/).
var importStartRE = regexp.MustCompile(`^[a-zA-Z0-9._-]`)

// maxImportPath is the longest import path Claude Code resolves.
const maxImportPath = 4095

// importTokens extracts the @path imports of a line as Claude Code
// 2.1.339 does (tVr, oVr): tokens are not read inside inline code; a
// "#fragment" is cut off; a token must start with "./", "~/", "/" (and
// not be "/" alone) or a letter, a digit, ".", "_" or "-".
func importTokens(line string) []string {
	var out []string
	for _, part := range outsideCodeSpans(line) {
		for _, m := range importTokenRE.FindAllStringSubmatch(part, -1) {
			tok := m[1]
			if i := strings.IndexByte(tok, '#'); i >= 0 {
				tok = tok[:i]
			}
			if tok == "" {
				continue
			}
			tok = strings.ReplaceAll(tok, "\\ ", " ")
			if !importPathAllowed(tok) {
				continue
			}
			out = append(out, tok)
		}
	}
	return out
}

// importPathAllowed is Claude Code's filter of import tokens (oVr).
func importPathAllowed(tok string) bool {
	if len(tok) > maxImportPath {
		return false
	}
	switch {
	case strings.HasPrefix(tok, "./"), strings.HasPrefix(tok, "~/"):
		return true
	case strings.HasPrefix(tok, "/"):
		return tok != "/"
	}
	return importStartRE.MatchString(tok)
}

// outsideCodeSpans returns the parts of a line outside `inline code`.
func outsideCodeSpans(line string) []string {
	var out []string
	for {
		open := strings.IndexByte(line, '`')
		if open < 0 {
			return append(out, line)
		}
		n := 0
		for open+n < len(line) && line[open+n] == '`' {
			n++
		}
		marker := line[open : open+n]
		end := strings.Index(line[open+n:], marker)
		if end < 0 {
			// An unclosed span: the rest of the line is text.
			return append(out, line)
		}
		out = append(out, line[:open])
		line = line[open+n+end+n:]
	}
}

// textExtensions are the extensions of the files an @import may name
// (Claude Code's zKr); a file with another extension is skipped.
var textExtensions = func() map[string]bool {
	m := map[string]bool{}
	for _, e := range strings.Fields(".md .txt .text .json .yaml .yml .toml .xml .csv .html .htm .css .scss .sass .less " +
		".js .ts .tsx .jsx .mjs .cjs .mts .cts .py .pyi .pyw .rb .erb .rake .go .rs .java .kt .kts .scala " +
		".c .cpp .cc .cxx .h .hpp .hxx .cs .swift .sh .bash .zsh .fish .ps1 .bat .cmd .env .ini .cfg .conf .config " +
		".properties .sql .graphql .gql .proto .vue .svelte .astro .ejs .hbs .pug .jade .php .pl .pm .lua .r .R " +
		".dart .ex .exs .erl .hrl .clj .cljs .cljc .edn .hs .lhs .elm .ml .mli .f .f90 .f95 .for " +
		".cmake .make .makefile .gradle .sbt .rst .adoc .asciidoc .org .tex .latex .lock .log .diff .patch") {
		m[e] = true
	}
	return m
}()

// nonTextImport reports whether Claude Code skips path as a non-text
// file: it has an extension (compared in lower case) outside
// textExtensions.
func nonTextImport(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext != "" && !textExtensions[ext]
}

// Brace expansion budget of one rule's `paths:` (Claude Code's Jyo: Y
// and H).
const (
	ruleGlobMaxPatterns = 1000
	ruleGlobMaxBytes    = 4 << 20
)

// globBudget is what is left of a rule's expansion budget.
type globBudget struct{ results, bytes int }

// expandRuleGlobs is Claude Code's expansion of a rule's `paths:`
// (bundle 2.1.337 Jyo, L, q): every value is split at the commas outside
// braces and its {a,b} alternatives are expanded, within a budget of
// 1,000 patterns and 4 MiB for the rule. A pattern whose expansion
// exceeds the budget is used unexpanded.
func expandRuleGlobs(values []string) []string {
	budget := &globBudget{results: ruleGlobMaxPatterns, bytes: ruleGlobMaxBytes}
	var out []string
	for _, v := range values {
		for _, p := range splitTopLevelCommas(v) {
			out = append(out, expandBraceBudget(p, budget)...)
		}
	}
	return out
}

// splitTopLevelCommas splits s at the commas outside braces.
func splitTopLevelCommas(s string) []string {
	var out []string
	depth, start := 0, 0
	flush := func(end int) {
		if t := strings.TrimSpace(s[start:end]); t != "" {
			out = append(out, t)
		}
	}
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '{':
			depth++
		case '}':
			depth--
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

// expandBraceBudget expands the braces of one pattern within budget.
func expandBraceBudget(pattern string, budget *globBudget) []string {
	if !strings.Contains(pattern, "{") {
		return []string{pattern}
	}
	var done []string
	stack := []string{pattern}
	for len(stack) > 0 {
		cur := stack[len(stack)-1]
		stack = stack[:len(stack)-1]
		open := strings.IndexByte(cur, '{')
		var alts []string
		depth, closeAt, start := 0, -1, open+1
		for i := open; i >= 0 && i < len(cur); i++ {
			switch c := cur[i]; {
			case c == '{':
				depth++
			case c == '}':
				depth--
				if depth == 0 {
					closeAt = i
				}
			case c == ',' && depth == 1:
				alts = append(alts, strings.TrimSpace(cur[start:i]))
				start = i + 1
			}
			if closeAt >= 0 {
				break
			}
		}
		if closeAt <= open+1 {
			done = append(done, cur) // no brace, "{}" or an unclosed brace
			continue
		}
		alts = append(alts, strings.TrimSpace(cur[start:closeAt]))
		head, tail := cur[:open], cur[closeAt+1:]
		budget.bytes -= len(cur)
		n := len(done) + len(stack) + len(alts)
		if budget.bytes < 0 || n > budget.results || n*len(pattern) > budget.bytes {
			return []string{pattern}
		}
		for i := len(alts) - 1; i >= 0; i-- {
			stack = append(stack, head+alts[i]+tail)
		}
	}
	budget.results -= len(done)
	budget.bytes -= len(done) * len(pattern)
	return done
}
