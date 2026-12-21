package dialogs

import (
	"strings"
	"unicode"
)

// rmRunsIn reports whether a Bash prompt says where its command runs:
// Claude Code 2.1.353 adds " Runs in <cwd>" for an `rm` on its own that
// has a recursive short flag and only plain relative paths, since what
// it deletes depends on the working directory (D353-89; live, captures
// cc-2.1.353/rm-runs-in). Shown for `rm -rf build`, `rm -r ./build`,
// `rm -rf build sub/build`, `rm -fr build`, `rm -R build`, `rm -rfv
// build`, `rm -f -r build`, `rm -r --force build`, `rm -rf -- build`,
// `rm -r -- -x`, `rm -rf ../proj/build`, `rm -rf build/*`, `rm -r .`.
// Not shown for an absolute, `~` or `$VAR` path, a quoted or escaped
// path, braces, a comment, a redirection, `&`, a compound command, a
// variable set in front, `/bin/rm`, `command rm`, `sudo rm`, `rmdir`,
// `rm --recursive build` and an `rm` that is not recursive.
func rmRunsIn(command string) bool {
	if strings.ContainsAny(command, "\n\r") {
		return false
	}
	words := strings.Fields(command)
	if len(words) < 3 || words[0] != "rm" {
		return false
	}
	recursive, paths, opts := false, 0, true
	for _, w := range words[1:] {
		switch {
		case opts && w == "--":
			opts = false
		case opts && strings.HasPrefix(w, "--"):
			if !rmPlain(w[2:]) {
				return false
			}
		case opts && strings.HasPrefix(w, "-") && len(w) > 1:
			for _, r := range w[1:] {
				if !unicode.IsLetter(r) && !unicode.IsDigit(r) {
					return false
				}
				if r == 'r' || r == 'R' {
					recursive = true
				}
			}
		default:
			if !rmPlain(w) || strings.HasPrefix(w, "/") {
				return false
			}
			paths++
		}
	}
	return recursive && paths > 0
}

// rmPlain reports a word the shell takes as it is written, but for
// file name patterns: no quotes, escapes, variables, `~`, braces,
// comments, redirections or separators.
func rmPlain(w string) bool {
	if w == "" {
		return false
	}
	for _, r := range w {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("._-/*?[]+,:@%=", r) {
			continue
		}
		return false
	}
	return true
}
