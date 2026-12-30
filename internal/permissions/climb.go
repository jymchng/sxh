package permissions

import (
	"path"
	"path/filepath"
	"strings"
)

// rm and rmdir on a path that climbs out of the shell's directory
// (../build), as Claude Code 2.1.358 checks them (OWN-134, OWN-137, live
// 2026-12-30): the path is worked out from the directory the command
// starts in, or from the last `cd` to an absolute folder, and asks when
// it leads to a critical path. What the text does not say is not looked
// for: a relative cd before it (cd sub && rm -rf ../../home), a variable
// (../$X), braces and wildcards (../w?) run in bypass mode. The owner
// chose this over the stricter reading of v0.1.132.

// removalBase is the directory relative operands of the segment after
// segs are worked out from ("" when it is not known).
func removalBase(segs [][]string, root, cwd, home string) string {
	base := cwd
	if base == "" {
		base = root
	}
	for _, seg := range segs {
		if len(seg) != 2 || seg[0] != "cd" {
			continue
		}
		to := seg[1]
		if home != "" && (to == "~" || strings.HasPrefix(to, "~/")) {
			to = strings.TrimSuffix(home, "/") + to[1:]
		}
		if path.IsAbs(to) && !strings.ContainsAny(to, "$`*?[]{}()\\") {
			base = to
		}
	}
	if !path.IsAbs(base) {
		return ""
	}
	return base
}

// movesUnfollowed reports a change of directory removalBase does not
// follow, after the last one it does.
func movesUnfollowed(segs [][]string) bool {
	moved := false
	for _, seg := range segs {
		if len(seg) > 0 && oneOf(seg[0], "cd", "pushd", "popd") {
			moved = !(seg[0] == "cd" && len(seg) == 2 && (path.IsAbs(seg[1]) || seg[1] == "." || seg[1] == "~" || strings.HasPrefix(seg[1], "~/")))
		}
	}
	return moved
}

// climbingTarget is criticalTarget for a relative path that leaves base,
// the directory it is worked out from.
func climbingTarget(arg, home string, dirs []string, base string) string {
	last := arg[strings.LastIndexByte(arg, '/')+1:]
	switch {
	case base == "":
		return removalWorkDir // from an unknown place
	case strings.Contains(arg, "{"):
		return ""
	case last == "*", last == ".*":
		return removalWorkDir // everything in a folder
	case strings.ContainsAny(arg, "$`"):
		return ""
	}
	full := base + "/" + arg
	cands := []string{path.Clean(full)}
	if strings.HasSuffix(arg, "/") || last == "." || last == ".." {
		real, _ := followPath(full)
		cands = append(cands, real)
	} else {
		// Without a trailing slash rm removes a link, not what it leads
		// to: only the folder it is in is followed.
		real, _ := followPath(full[:strings.LastIndexByte(full, '/')])
		cands = append(cands, path.Join(real, last))
	}
	for _, c := range cands {
		if k := criticalFolder(c, home, dirs); k != "" {
			return k
		}
	}
	return ""
}

// removalSegments are the simple commands of a line without what may
// stand around them: the parentheses of a subshell, braces and keywords
// (if …; then rm), assignments and env, and `bash -c '…'`, whose own
// commands take its place.
func removalSegments(cmd string, nested int) [][]string {
	var out [][]string
	depth := 0
	for _, seg := range parseShell(cmd).Segments {
		argv := append([]string(nil), seg...)
		for len(argv) > 0 && strings.HasPrefix(argv[0], "(") {
			depth++
			if argv[0] = argv[0][1:]; argv[0] == "" {
				argv = argv[1:]
			}
		}
		for last := len(argv) - 1; last >= 0 && depth > 0 && strings.HasSuffix(argv[last], ")"); depth-- {
			argv[last] = strings.TrimSuffix(argv[last], ")")
		}
		if argv = removalCommand(argv); len(argv) == 0 {
			continue
		}
		if nested < 3 && len(argv) > 2 && oneOf(path.Base(argv[0]), "bash", "sh", "zsh", "dash") {
			for i, a := range argv[1 : len(argv)-1] {
				if strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.HasSuffix(a, "c") {
					out = append(out, removalSegments(argv[i+2], nested+1)...)
					break
				}
			}
		}
		out = append(out, argv)
	}
	return out
}

// removalCommand is simpleCommand that also looks behind env with options
// (env -i rm) and names rm and rmdir without their folder (/bin/rm).
func removalCommand(argv []string) []string {
	argv = simpleCommand(argv)
	for len(argv) > 1 && path.Base(argv[0]) == "env" {
		i := 1
		for ; i < len(argv); i++ {
			a := argv[i]
			if a == "-u" || a == "-C" || a == "--unset" || a == "--chdir" {
				i++ // its value
			} else if !strings.HasPrefix(a, "-") && !envAssignRe.MatchString(a) {
				break
			}
		}
		if i >= len(argv) {
			return argv
		}
		argv = simpleCommand(argv[i:])
	}
	if len(argv) > 0 && path.IsAbs(argv[0]) && oneOf(path.Base(argv[0]), "rm", "rmdir") {
		argv = append([]string{path.Base(argv[0])}, argv[1:]...)
	}
	return argv
}

// substitutedCommands are the commands of a line that has a command or
// process substitution, those inside it included.
func substitutedCommands(cmd string) [][]string {
	if !strings.Contains(cmd, "$(") && !strings.ContainsAny(cmd, "`") && !strings.Contains(cmd, "<(") && !strings.Contains(cmd, ">(") {
		return nil
	}
	var out [][]string
	for _, words := range scanShell(cmd).cmds {
		argv := make([]string, len(words))
		for i, w := range words {
			argv[i] = w.val
		}
		if argv = removalCommand(argv); len(argv) > 0 {
			out = append(out, argv)
		}
	}
	return out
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
