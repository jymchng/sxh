package permissions

import (
	"path"
	"path/filepath"
	"strings"
)

// CommandWords lists the words of a shell command that may name a path,
// and the directories it moves to with cd, starting with cwd. A word is
// given with ~, $HOME and the variables the command sets in place, and
// absolute where it is a path; relative ones are taken from the directory
// the command is in at that point. What echo and printf print is left
// out. Paths are not looked up: ".." is worked out by name.
//
// It tells which path a command was about, not what it can reach.
func CommandWords(cmd, home, cwd string) (words, dirs []string) {
	p := parseShell(cmd)
	vars := shellVars(p, cwd)
	dirs = []string{cwd}
	add := func(w string) string {
		w = expandVars(w, vars)
		if i := strings.IndexByte(w, '='); i > 0 && strings.HasPrefix(w, "-") {
			w = w[i+1:] // --file=/etc/x
		}
		if w == "" || strings.HasPrefix(w, "-") {
			return ""
		}
		a, ok := shellHome(w, home)
		if !ok {
			return ""
		}
		if !filepath.IsAbs(a) {
			if strings.ContainsAny(a, " \t\n") {
				words = append(words, a) // a script: bash -c '…'
				return ""
			}
			a = cwd + "/" + a
		}
		a = path.Clean(filepath.ToSlash(a))
		words = append(words, a)
		return a
	}
	for _, seg := range p.Segments {
		argv := append([]string(nil), seg...)
		if len(argv) > 0 {
			argv[0] = strings.TrimLeft(argv[0], "(")
			argv[len(argv)-1] = strings.TrimRight(argv[len(argv)-1], ")")
		}
		if argv = simpleCommand(argv); len(argv) == 0 || argv[0] == "echo" || argv[0] == "printf" {
			continue
		}
		if argv[0] == "cd" || argv[0] == "pushd" {
			for _, a := range argv[1:] {
				if to := add(a); to != "" {
					cwd = to
					dirs = append(dirs, cwd)
					break
				}
			}
			continue
		}
		for _, a := range argv {
			for _, w := range expandBraces(a) {
				add(w)
			}
		}
	}
	for _, t := range append(append([]string(nil), p.Redirects...), p.Inputs...) {
		add(t)
	}
	return words, dirs
}
