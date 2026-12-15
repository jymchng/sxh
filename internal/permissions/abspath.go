package permissions

import (
	"path/filepath"
	"strings"
)

// abs makes p absolute: "~/" from home, a relative path from root ("" when
// it cannot).
func absFrom(p, root, home string) string {
	switch {
	case p == "~" || p == "$HOME" || p == "${HOME}":
		p = home
	case strings.HasPrefix(p, "~/"):
		if home == "" {
			return ""
		}
		p = filepath.Join(home, p[2:])
	case strings.HasPrefix(p, "$HOME/"):
		if home == "" {
			return ""
		}
		p = filepath.Join(home, p[len("$HOME/"):])
	case strings.HasPrefix(p, "${HOME}/"):
		if home == "" {
			return ""
		}
		p = filepath.Join(home, p[len("${HOME}/"):])
	case !filepath.IsAbs(p):
		if root == "" {
			return ""
		}
		p = filepath.Join(root, p)
	}
	return filepath.Clean(p)
}

