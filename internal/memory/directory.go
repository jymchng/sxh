package memory

import (
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// ExpandDirectory resolves an autoMemoryDirectory setting as Claude Code
// 2.1.337 does: a leading "~/" names the home directory (a path that
// climbs out of it is refused), the result must be absolute, at least
// three characters long, not a drive root and free of NUL characters.
// Trailing separators are dropped. ok is false for a value that does not
// name a usable directory: the default directory applies then.
func ExpandDirectory(v, home string) (string, bool) {
	if v == "" {
		return "", false
	}
	if strings.HasPrefix(v, `\\`) || strings.HasPrefix(v, "//") {
		return "", false // a network (UNC) path
	}
	p := v
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		rel := filepath.Clean(p[2:])
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || home == "" {
			return "", false
		}
		p = filepath.Join(home, rel)
	}
	p = strings.TrimRight(filepath.Clean(p), `/\`)
	if !filepath.IsAbs(p) || len(p) < 3 || strings.ContainsRune(p, 0) || !utf8.ValidString(p) ||
		(len(p) == 2 && p[1] == ':') {
		return "", false
	}
	return p, true
}

// WithProjectRoot returns a store whose project scope lives in dir
// instead of the default directory (setting autoMemoryDirectory). The
// other scopes and the lock are shared with s.
func (s *Store) WithProjectRoot(dir string) *Store {
	roots := make(map[string]string, len(s.roots))
	for k, v := range s.roots {
		roots[k] = v
	}
	roots[ScopeProject] = dir
	return &Store{mu: s.mu, roots: roots, agent: s.agent}
}
