package instructions

import (
	"path/filepath"
	"strings"
)

// excludedFile returns the claudeMdExcludes pattern matching an
// instruction file ("" when none does). Claude Code 2.1.337 matches the
// absolute path with picomatch (option dot): "*" stays within a path
// segment, "**" spans segments, "{a,b}" alternates, and a pattern
// starting with "!" matches every path the rest does not match. An
// absolute pattern also matches through symbolic links: the part before
// its first glob character is resolved and the resolved form is tried
// too. p is the path as discovered, real its canonical form.
func excludedFile(patterns []string, p, real string) string {
	if len(patterns) == 0 {
		return ""
	}
	names := []string{filepath.ToSlash(real)}
	if q := filepath.ToSlash(filepath.Clean(p)); q != names[0] {
		names = append(names, q)
	}
	for _, pat := range patterns {
		pat = filepath.ToSlash(pat)
		if pat == "" {
			continue
		}
		for _, alt := range patternForms(pat) {
			for _, n := range names {
				if pickMatch(alt, n) {
					return pat
				}
			}
		}
	}
	return ""
}

// patternForms returns pat and, for an absolute pattern whose literal
// prefix resolves through a symbolic link, the resolved form.
func patternForms(pat string) []string {
	out := []string{pat}
	if !strings.HasPrefix(pat, "/") {
		return out
	}
	cut := strings.IndexAny(pat, "*?{[")
	prefix := pat
	if cut >= 0 {
		prefix = pat[:cut]
	}
	// Resolve the directory part of the literal prefix (a partial
	// segment before a glob stays as written).
	dir, rest := prefix, ""
	if cut >= 0 {
		if i := strings.LastIndex(prefix, "/"); i >= 0 {
			dir, rest = prefix[:i], prefix[i:]
		}
	}
	if dir == "" {
		return out
	}
	real, err := filepath.EvalSymlinks(filepath.FromSlash(dir))
	if err != nil {
		return out
	}
	real = filepath.ToSlash(real)
	if real != dir {
		tail := ""
		if cut >= 0 {
			tail = pat[cut:]
		}
		out = append(out, escapeGlob(real)+rest+tail)
	}
	return out
}

func escapeGlob(s string) string {
	var b strings.Builder
	for _, c := range s {
		if strings.ContainsRune(`*?{}[]()|+!@"\`, c) {
			b.WriteByte('\\')
		}
		b.WriteRune(c)
	}
	return b.String()
}

// pickMatch matches a slash path against one picomatch pattern.
func pickMatch(pat, name string) bool {
	if neg, ok := strings.CutPrefix(pat, "!"); ok {
		return !pickMatch(neg, name)
	}
	for _, p := range expandBraces(pat, 0) {
		if matchSegments(splitPattern(p), strings.Split(name, "/")) {
			return true
		}
	}
	return false
}

// splitPattern splits a pattern at its unescaped slashes.
func splitPattern(p string) []string {
	var out []string
	start := 0
	for i := 0; i < len(p); i++ {
		switch p[i] {
		case '\\':
			i++
		case '/':
			out = append(out, p[start:i])
			start = i + 1
		}
	}
	return append(out, p[start:])
}
