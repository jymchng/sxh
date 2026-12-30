package permissions

import (
	"path"
	"path/filepath"
	"strings"
)

// rm and rmdir on a path that climbs out of the shell's directory
// (../build). Claude Code 2.1.358 works out where it leads and asks only
// when that is a critical path (OWN-134, live 2026-12-30); before, sxh
// asked about every operand that began with "../".
//
// sxh is stricter in one respect: it follows the directory changes of the
// command, where Claude Code runs `cd sub && rm -rf ../../home`. A path
// whose start or target cannot be told still asks.

// maxBases bounds the directories a command's cd commands may lead to.
const maxBases = 64

// shellBases lists the directories the commands of a line may run in: the
// shell's directory and where every `cd <folder>` of the line leads from
// each of them (a cd may fail, or run in a subshell). ok is false when a
// directory change cannot be followed.
func shellBases(p shellParse, root, cwd, home string) (bases []string, ok bool) {
	start := cwd
	if start == "" {
		start = root
	}
	if !path.IsAbs(start) {
		return nil, false
	}
	bases = []string{start}
	seen := map[string]bool{start: true}
	for _, seg := range p.Segments {
		if len(seg) == 0 {
			continue
		}
		to := ""
		switch {
		case len(seg) == 1 && seg[0] == "cd":
			to = "~"
		case len(seg) == 2 && seg[0] == "cd" && seg[1] != "" && seg[1][0] != '-':
			to = seg[1]
		case changesDirectory(seg):
			return nil, false
		default:
			continue
		}
		if to == "~" || strings.HasPrefix(to, "~/") {
			if home == "" {
				return nil, false
			}
			to = strings.TrimSuffix(home, "/") + to[1:]
		}
		if strings.ContainsAny(to, "$`*?[]{}()~\\") {
			return nil, false
		}
		for _, b := range bases {
			next := to
			if !path.IsAbs(to) {
				next = b + "/" + to
			}
			// The shell takes ".." by name (cd), the kernel by the
			// folder (cd -P): both are kept when they differ.
			real, _ := followPath(next)
			for _, d := range []string{path.Clean(next), real} {
				if !seen[d] {
					seen[d] = true
					bases = append(bases, d)
				}
			}
		}
		if len(bases) > maxBases {
			return nil, false
		}
	}
	return bases, true
}

// changesDirectory reports a command that may change the directory of the
// commands after it, or run its own program in another one.
func changesDirectory(seg []string) bool {
	switch strings.TrimLeft(seg[0], "({!$`") {
	case "eval", "source", ".":
		return true
	case "env", "sudo", "doas":
		for _, w := range seg[1:] {
			if strings.HasPrefix(w, "-C") || strings.HasPrefix(w, "-D") || strings.HasPrefix(w, "--chdir") {
				return true
			}
		}
	}
	for _, w := range seg {
		if oneOf(strings.Trim(w, "(){};!$`\\"), "cd", "pushd", "popd", "eval", "source") {
			return true
		}
	}
	return false
}

// climbingTarget is criticalTarget for a relative path that leaves the
// directory it starts in; clean is arg cleaned. A path that cannot be
// told counts as the working directory or above it.
func climbingTarget(arg, clean, home string, dirs, bases []string) string {
	rest := clean
	for strings.HasPrefix(rest, "../") {
		rest = rest[len("../"):]
	}
	last := arg[strings.LastIndexByte(arg, '/')+1:]
	switch {
	case rest == "..", len(bases) == 0:
		return removalWorkDir // nothing but "..", or from an unknown place
	case last == "*", last == ".*":
		return removalWorkDir // everything in a folder (Claude Code asks too)
	case strings.ContainsAny(arg, "$`[]{}()~\\"):
		return removalWorkDir
	}
	if strings.ContainsAny(arg, "*?") {
		// A wildcard may match one of the critical folders; a ".."
		// behind another folder is not worked out.
		if arg != clean && arg != clean+"/" && arg != "./"+clean {
			return removalWorkDir
		}
		for _, b := range bases {
			real, _ := followPath(b)
			for _, from := range []string{b, real} {
				pattern := path.Join(from, clean)
				if strings.Count(pattern, "/") == 1 {
					return removalDrive
				}
				if matchesOrAbove(pattern, home) {
					return removalHome
				}
				for _, d := range dirs {
					if matchesOrAbove(pattern, d) {
						return removalWorkDir
					}
				}
			}
		}
		return ""
	}
	// The last directory first: the one a line's cd commands end in when
	// all of them work names the kind.
	for i := len(bases) - 1; i >= 0; i-- {
		full := bases[i] + "/" + arg
		cands := []string{path.Clean(full)}
		if strings.HasSuffix(arg, "/") || last == "." || last == ".." {
			real, _ := followPath(full)
			cands = append(cands, real)
		} else {
			// Without a trailing slash rm removes a link, not what it
			// leads to: only the folder it is in is followed.
			real, _ := followPath(full[:strings.LastIndexByte(full, '/')])
			cands = append(cands, path.Join(real, last))
		}
		for _, c := range cands {
			if k := criticalFolder(c, home, dirs); k != "" {
				return k
			}
		}
	}
	return ""
}

// matchesOrAbove reports whether pattern matches dir or a parent of it.
func matchesOrAbove(pattern, dir string) bool {
	if !path.IsAbs(dir) {
		return false
	}
	for d := path.Clean(dir); ; d = path.Dir(d) {
		if ok, err := path.Match(pattern, d); ok || err != nil {
			return true
		}
		if d == "/" {
			return false
		}
	}
}

// criticalFolder is the kind of a critical folder, named by a clean
// absolute path ("" for any other). dirs are the working directories.
func criticalFolder(c, home string, dirs []string) string {
	if c == "/" || strings.Count(c, "/") == 1 {
		return removalDrive // the disk, or a top-level folder
	}
	if home != "" && c == filepath.Clean(home) {
		// The home folder is a critical path also when the project
		// is inside it (Claude Code 2.1.351 and 2.1.352, live:
		// "Dangerous rm operation on critical path: <home>/" for a
		// project at ~/proj).
		return removalHome
	}
	for _, d := range dirs {
		if above(c, d) {
			return removalWorkDir
		}
	}
	return ""
}
