package shellenv

import (
	"os"
	"path/filepath"
	"strings"
)

// EveryCommandStartupFile returns a startup file the shell reads for
// every command, a non-interactive `-c` included ("" when none): zsh's
// zshenv (/etc/zshenv, /etc/zsh/zshenv, $ZDOTDIR/.zshenv or
// ~/.zshenv), bash's $BASH_ENV, sh's $ENV. Claude Code 2.1.349 asks
// before a command that sets a variable runs outside the sandbox when the
// shell reads such a file ("if your shell reads a startup file like
// .zshenv for every command").
func (s Shell) EveryCommandStartupFile(lookup func(string) (string, bool)) string {
	get := func(k string) string {
		if lookup == nil {
			return ""
		}
		v, _ := lookup(k)
		return strings.TrimSpace(v)
	}
	exists := func(p string) bool {
		st, err := os.Stat(p)
		return err == nil && !st.IsDir()
	}
	switch s.Kind {
	case Zsh:
		for _, p := range []string{"/etc/zshenv", "/etc/zsh/zshenv"} {
			if exists(p) {
				return p
			}
		}
		dir := get("ZDOTDIR")
		if dir == "" {
			dir = get("HOME")
		}
		if dir != "" {
			if p := filepath.Join(dir, ".zshenv"); exists(p) {
				return p
			}
		}
	case Bash:
		if v := get("BASH_ENV"); v != "" {
			return v
		}
	case Posix:
		if v := get("ENV"); v != "" {
			return v
		}
	}
	return ""
}
