package permissions

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"
)

// Paths outside the working directories (Claude Code parity,
// docs/cc-parity/tool-scope.md). The file tools reach any path; the
// working directories are the workspace root and its additional roots
// (session.add_dir, --add-dir, /add-dir, permissions.additionalDirectories).
// A file tool call on a path outside them, or on a path whose symbolic
// links lead outside them, is not refused by the tool but decided here,
// as Claude Code decides it:
//
//   - deny rules, settings ask rules, protected paths and the daemon's own
//     state apply as everywhere (checked on the path as given and on where
//     its links land);
//   - bypassPermissions allows;
//   - acceptEdits does not allow an edit outside (it asks);
//   - otherwise only an allow rule lifts the prompt: a rule whose resource
//     pattern covers the path (a grant offered for the directory, a
//     Read(//dir/**) or Edit(//dir/**) settings rule), or a settings or
//     configuration rule naming the tool. permissions.default_effect and a
//     tool-wide grant given for a call inside the workspace do not;
//   - plan mode asks for a read and denies a write; dontAsk denies.
//
// Shell commands may touch any path, as in Claude Code: an allow rule or
// grant on commands ("cat *") does not cover a command that names a path
// outside the working directories (that command asks), and acceptEdits
// does not auto-allow it. A rule on the whole tool (Bash, execute_shell),
// bypassPermissions and the sandbox apply as usual.

// SourceWorkingDirs marks an "ask" decided because the call reaches
// outside the working directories.
const SourceWorkingDirs Source = "working_dirs"

// workingDirs returns the query's working directories: the tool's report,
// else the workspace root.
func workingDirs(q Query) []string {
	if len(q.WorkingDirs) > 0 {
		return q.WorkingDirs
	}
	if q.WorkspaceRoot != "" {
		return []string{filepath.Clean(q.WorkspaceRoot)}
	}
	return nil
}

// inWorkingDirs reports whether an absolute path lies in one of dirs.
func inWorkingDirs(dirs []string, p string) bool {
	for _, d := range dirs {
		rel, err := filepath.Rel(d, filepath.Clean(p))
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// outsidePath reports whether a file tool call reaches outside the
// working directories (and is not a daemon-kept file of the session).
func outsidePath(q Query) bool {
	return q.Path != nil && q.Path.Outside && !q.Path.Internal
}

// pathSpellings returns the absolute spellings of the call's file path:
// as written and where its links land (one entry when they agree).
func pathSpellings(q Query) []string {
	if q.Path == nil {
		return nil
	}
	out := []string{q.Path.Abs}
	if q.Path.Real != "" && q.Path.Real != q.Path.Abs {
		out = append(out, q.Path.Real)
	}
	return out
}

// resourceIsPath reports whether the call's resource is its file path
// (read_file, list_directory, write_file, edit_file; not the search
// tools, whose resource is the pattern or the query).
func resourceIsPath(q Query) bool {
	return q.Path != nil && q.Path.Given == q.Resource
}

// outsideReason is the prompt reason of a call outside the working
// directories, worded as Claude Code words it.
func outsideReason(q Query) string {
	verb := "read from"
	if q.Path.Write {
		verb = "write to"
	}
	shown := q.Path.Abs
	msg := fmt.Sprintf("sxh requested permissions to %s %s, but you haven't granted it yet.", verb, shown)
	dirs := strings.Join(workingDirs(q), ", ")
	if q.Path.Real != q.Path.Abs && inWorkingDirs(workingDirs(q), q.Path.Abs) {
		return msg + fmt.Sprintf(" %s leads to %s, which is outside the working directories (%s).", shown, q.Path.Real, dirs)
	}
	return msg + fmt.Sprintf(" It is outside the working directories (%s).", dirs)
}

// liftsOutside reports whether the rule that allowed a call may also
// allow it outside the working directories: a rule whose resource
// pattern names the path, or a settings or configuration rule on the
// tool. The default effect and a tool-wide grant do not.
func liftsOutside(r *PolicyRule) bool {
	if r == nil {
		return false
	}
	if r.ResourcePattern != "" && !(r.ResourcePattern == "*" && r.Match == "") {
		return true
	}
	return r.Source == SourceSettings || r.Source == SourceConfig
}

// shellPathCommands are the commands whose path arguments are checked
// against the working directories (Claude Code's list of path commands).
var shellPathCommands = map[string]bool{
	"cd": true, "ls": true, "find": true, "mkdir": true, "touch": true, "rm": true, "rmdir": true,
	"mv": true, "cp": true, "cat": true, "head": true, "tail": true, "sort": true, "uniq": true,
	"wc": true, "cut": true, "paste": true, "column": true, "tr": true, "file": true, "stat": true,
	"diff": true, "awk": true, "strings": true, "hexdump": true, "od": true, "base64": true,
	"nl": true, "grep": true, "egrep": true, "fgrep": true, "rg": true, "sed": true, "git": true,
	"jq": true, "sha256sum": true, "sha1sum": true, "md5sum": true, "tree": true, "du": true,
	"less": true, "more": true, "tee": true, "ln": true, "chmod": true, "chown": true, "truncate": true,
}

// patternFirst are the commands whose first operand is a pattern or a
// script, not a path.
var patternFirst = map[string]bool{"grep": true, "egrep": true, "fgrep": true, "rg": true, "sed": true, "awk": true, "jq": true, "tr": true}

// ShellOutsidePath returns the first absolute or home-relative path a
// shell command names (as an argument of a path command or as an output
// redirection) that lies outside dirs, and the command naming it; "" when
// there is none. /dev/null and the standard streams are not paths.
func ShellOutsidePath(cmd string, dirs []string, home string) (string, string) {
	p := parseShell(cmd)
	check := func(a string) string {
		switch {
		case a == "~" || strings.HasPrefix(a, "~/"):
			if home == "" {
				return a
			}
			a = filepath.Join(home, strings.TrimPrefix(a, "~"))
		case strings.HasPrefix(a, "~"):
			return a // ~user
		case !filepath.IsAbs(a):
			return ""
		}
		c := path.Clean(filepath.ToSlash(a))
		if c == "/dev/null" || strings.HasPrefix(c, "/dev/std") || strings.HasPrefix(c, "/dev/fd/") {
			return ""
		}
		if inWorkingDirs(dirs, c) {
			return ""
		}
		return c
	}
	for _, t := range p.Redirects {
		if out := check(t); out != "" {
			return out, ">"
		}
	}
	for _, seg := range p.Segments {
		argv := stripWrappers(seg)
		if len(argv) < 2 || !shellPathCommands[argv[0]] {
			continue
		}
		skip := patternFirst[argv[0]]
		flags := true
		for _, a := range argv[1:] {
			if flags && a == "--" {
				flags = false
				continue
			}
			if flags && strings.HasPrefix(a, "-") {
				if i := strings.IndexByte(a, '='); i > 0 {
					if out := check(a[i+1:]); out != "" { // --file=/etc/x
						return out, argv[0]
					}
				}
				continue
			}
			if skip {
				skip = false
				continue
			}
			if out := check(a); out != "" {
				return out, argv[0]
			}
		}
	}
	return "", ""
}

// shellOutsideReason is the reason a shell command naming a path outside
// the working directories asks (Claude Code's wording).
func shellOutsideReason(q Query) string {
	p, cmd := ShellOutsidePath(q.Resource, workingDirs(q), q.Home)
	if p == "" {
		return ""
	}
	what := fmt.Sprintf("%s in '%s'", cmd, p)
	if cmd == ">" {
		what = fmt.Sprintf("Output redirection to '%s'", p)
	}
	return fmt.Sprintf("%s needs approval. The path is outside the working directories for this session (%s). Allowing runs the command as written.",
		what, strings.Join(workingDirs(q), ", "))
}

// relToWorkingDir names a path for the protected-path check: relative
// to the working directory holding it (so the components of the root
// itself do not count), else absolute (every component counts).
func relToWorkingDir(dirs []string, p string) string {
	best := ""
	for _, d := range dirs {
		rel, err := filepath.Rel(d, filepath.Clean(p))
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		if best == "" || len(d) > len(best) {
			best = d
		}
	}
	if best == "" {
		return p
	}
	rel, _ := filepath.Rel(best, filepath.Clean(p))
	return rel
}

// protectedFileOf returns why a file edit's path is protected ("" when
// it is not), checking where its links land too.
func protectedFileOf(q Query) string {
	if q.Path == nil {
		r := q.Resource
		if filepath.IsAbs(r) {
			r = relToWorkingDir(workingDirs(q), r)
		}
		return ProtectedPath(r)
	}
	for _, p := range pathSpellings(q) {
		if why := ProtectedPath(relToWorkingDir(workingDirs(q), p)); why != "" {
			return why
		}
	}
	return ""
}
