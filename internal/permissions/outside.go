package permissions

import (
	"fmt"
	"path"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/tools"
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
// does not auto-allow it. A rule on the whole tool (Bash, Bash),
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
// (Read, Write, Edit; not the search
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
	// Claude Code 2.1.351 (W-13) says no more: no second sentence about
	// the working directories or the target of a link.
	return fmt.Sprintf("sxh requested permissions to %s %s, but you haven't granted it yet.", verb, q.Path.Abs)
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

// shellReadVerbs are Claude Code 2.1.339's read path commands with the
// words its refusal uses for each ("cat in '<p>' was blocked. For
// security, Claude Code may only concatenate files from the allowed
// working directories for this session: …"; measured command by command
// on the live binary, docs/cc-parity/tool-scope.md §1.4).
var shellReadVerbs = map[string]string{
	"cd": "change directories to", "ls": "list files in", "find": "search files in",
	"cat": "concatenate files from", "head": "read the beginning of files from",
	"tail": "read the end of files from", "sort": "sort contents of files from",
	"uniq": "filter duplicate lines from files in", "wc": "count lines/words/bytes in files from",
	"cut": "extract columns from files in", "paste": "merge files from", "column": "format files from",
	"tr": "transform text from files in", "file": "examine file types in", "stat": "read file stats from",
	"diff": "compare files from", "cmp": "compare files from", "comm": "compare files from",
	"awk": "process text from files in", "strings": "extract strings from files in",
	"hexdump": "display hex dump of files from", "od": "display octal dump of files from",
	"base64": "encode/decode files from", "nl": "number lines in files from",
	"grep": "search for patterns in files from", "egrep": "search for patterns in files from",
	"fgrep": "search for patterns in files from", "rg": "search for patterns in files from",
	"sed": "edit files in", "jq": "process JSON from files in",
	"sha256sum": "compute SHA-256 checksums for files in", "sha1sum": "compute SHA-1 checksums for files in",
	"md5sum": "compute MD5 checksums for files in", "tac": "read files (reversed) from",
	"man": "read manual page files from", "fold": "wrap lines of files from",
	"expand": "convert tabs in files from", "unexpand": "convert spaces in files from",
	"numfmt": "reformat numbers in files from", "rev": "read files (reversed lines) from",
	"fmt": "reformat files from", "tsort": "sort files from",
}

// shellWriteCommands are its path commands that create, change or remove
// what they name: outside the working directories they ask with the
// "needs approval" words. sed -i is one of them.
var shellWriteCommands = map[string]bool{
	"mkdir": true, "touch": true, "rm": true, "rmdir": true, "mv": true, "cp": true, "tee": true,
}

// patternFirst are the commands whose first operand is a pattern or a
// script, not a path.
var patternFirst = map[string]bool{"grep": true, "egrep": true, "fgrep": true, "rg": true, "sed": true, "awk": true, "jq": true, "tr": true}

// shellHome expands a leading ~, $HOME or ${HOME}. ok is false for a
// path that cannot be resolved before the command runs (~user, another
// variable).
func shellHome(a, home string) (string, bool) {
	for _, prefix := range []string{"~", "$HOME", "${HOME}"} {
		if a == prefix || strings.HasPrefix(a, prefix+"/") {
			if home == "" {
				return a, false
			}
			return filepath.Join(home, strings.TrimPrefix(a, prefix)), true
		}
	}
	if strings.HasPrefix(a, "~") {
		return a, false // ~user
	}
	return a, true
}

// globBase cuts a path at its first wildcard component: the directory
// the pattern expands in (Claude Code checks `cat ../out/*.txt` as
// ../out).
func globBase(a string) string {
	i := strings.IndexAny(a, "*?[")
	if i < 0 {
		return a
	}
	j := strings.LastIndexByte(a[:i], '/')
	if j < 0 {
		return "."
	}
	if j == 0 {
		return "/"
	}
	return a[:j]
}

// shellPath is a path a shell command names: an argument of a path
// command or a redirection.
type shellPath struct {
	// Path is absolute when it could be resolved (not for ~user); Cmd is
	// the command naming it, ">" for an output redirection and "<" for
	// an input redirection.
	Path, Cmd string
	// Write: the command creates, changes or removes the path.
	Write bool
}

// shellOutside is a shellPath outside the working directories.
type shellOutside = shellPath

// shellPaths lists the paths a shell command names, as arguments of a
// path command (relative ones taken from the shell's directory cwd; ""
// leaves them out) or as redirections. /dev/null and the standard
// streams are not paths. A `cd` earlier in the command moves the
// directory the later relative arguments are taken from.
func shellPaths(cmd, home, cwd string) []shellPath {
	p := parseShell(cmd)
	var out []shellPath
	check := func(a, name string, write bool) string {
		a, ok := shellHome(a, home)
		if !ok {
			out = append(out, shellPath{Path: a, Cmd: name, Write: write})
			return ""
		}
		a = globBase(a)
		if !filepath.IsAbs(a) {
			if cwd == "" {
				return ""
			}
			a = filepath.Join(cwd, a)
		}
		c := path.Clean(filepath.ToSlash(a))
		if c == "/dev/null" || strings.HasPrefix(c, "/dev/std") || strings.HasPrefix(c, "/dev/fd/") || c == "/dev/tty" {
			return c
		}
		out = append(out, shellPath{Path: c, Cmd: name, Write: write})
		return c
	}
	for _, t := range p.Redirects {
		check(t, ">", true)
	}
	for _, t := range p.Inputs {
		check(t, "<", false)
	}
	for _, seg := range p.Segments {
		argv := stripWrappers(seg)
		// A bare `env` in front runs the command as written.
		for len(argv) > 1 && argv[0] == "env" && !strings.HasPrefix(argv[1], "-") && !strings.Contains(argv[1], "=") {
			argv = stripWrappers(argv[1:])
		}
		name := argv[0]
		_, read := shellReadVerbs[name]
		write := shellWriteCommands[name]
		if len(argv) < 2 || (!read && !write) {
			continue
		}
		if name == "sed" {
			for _, a := range argv[1:] {
				if a == "--in-place" || strings.HasPrefix(a, "--in-place=") ||
					(strings.HasPrefix(a, "-") && !strings.HasPrefix(a, "--") && strings.ContainsRune(a, 'i')) {
					write = true
				}
			}
		}
		skip := patternFirst[name]
		if name == "grep" || name == "egrep" || name == "fgrep" || name == "rg" || name == "sed" {
			// -e and -f give the pattern or script: every operand is a path.
			for _, a := range argv[1:] {
				if a == "-e" || a == "-f" || strings.HasPrefix(a, "--regexp") || strings.HasPrefix(a, "--file") || strings.HasPrefix(a, "--expression") {
					skip = false
				}
			}
		}
		flags := true
		first := ""
		for _, a := range argv[1:] {
			if flags && a == "--" {
				flags = false
				continue
			}
			if flags && strings.HasPrefix(a, "-") && a != "-" {
				if i := strings.IndexByte(a, '='); i > 0 {
					check(a[i+1:], name, write) // --file=/etc/x
				}
				continue
			}
			if skip {
				skip = false
				continue
			}
			if a == "-" {
				continue
			}
			c := check(a, name, write)
			if first == "" {
				first = c
			}
		}
		if name == "cd" && first != "" {
			cwd = first
		}
	}
	return out
}

// shellOutsidePaths lists the paths of shellPaths that lie outside dirs
// (and those that cannot be resolved before the command runs).
func shellOutsidePaths(cmd string, dirs []string, home, cwd string) []shellOutside {
	var out []shellOutside
	for _, sp := range shellPaths(cmd, home, cwd) {
		if !filepath.IsAbs(sp.Path) || !inWorkingDirs(dirs, sp.Path) {
			out = append(out, sp)
		}
	}
	return out
}

// ShellOutsidePath returns the first path a shell command names (as an
// argument of a path command or as a redirection) that lies outside
// dirs, and the command naming it; "" when there is none. Relative
// arguments are taken from cwd ("" = not checked).
func ShellOutsidePath(cmd string, dirs []string, home, cwd string) (string, string) {
	if hits := shellOutsidePaths(cmd, dirs, home, cwd); len(hits) > 0 {
		return hits[0].Path, hits[0].Cmd
	}
	return "", ""
}

// ConfigShellCwd is the session configuration key of the directory the
// session's next shell command starts in (the application's shell area
// keeps it).
const ConfigShellCwd = "shell.cwd"

// shellCwd is the directory a shell command of the query starts in.
func shellCwd(q Query) string {
	if q.Cwd != "" {
		return q.Cwd
	}
	return q.WorkspaceRoot
}

// readRuleCovers reports whether an allow rule on Read names p: the
// answer "Yes, allow reading from <dir>" of an earlier prompt, or a
// Read(//dir/**) settings rule. Claude Code checks the paths a read
// command names against its Read rules.
func readRuleCovers(rs RuleSet, q Query, p string) bool {
	rq := Query{Tool: "Read", Resource: p, Effects: []string{EffectClassRead}, Mode: q.Mode,
		WorkspaceRoot: q.WorkspaceRoot, Home: q.Home, WorkingDirs: q.WorkingDirs,
		Path: &tools.PathInfo{Given: p, Abs: p, Real: p, Outside: true}}
	return bestMatch(rs.All(), rq, func(r PolicyRule) bool {
		return r.Effect == Allow && r.ResourcePattern != "" && r.ResourcePattern != "*"
	}) != nil
}

// shellOutsideHit returns the first path outside the working
// directories a shell command names that no Read rule covers (nil when
// there is none).
func shellOutsideHit(q Query, rs RuleSet) *shellOutside {
	for _, h := range shellOutsidePaths(q.Resource, workingDirs(q), q.Home, shellCwd(q)) {
		if !h.Write && filepath.IsAbs(h.Path) && readRuleCovers(rs, q, h.Path) {
			continue
		}
		h := h
		return &h
	}
	return nil
}

// quotedDirs lists the working directories as Claude Code does: each in
// single quotes, separated by ", ".
func quotedDirs(dirs []string) string {
	out := make([]string, len(dirs))
	for i, d := range dirs {
		out[i] = "'" + d + "'"
	}
	return strings.Join(out, ", ")
}

// shellOutsideReason is the reason a shell command naming a path outside
// the working directories asks, in Claude Code 2.1.339's words: a read
// command "was blocked" with the command's own verb, a command that
// writes and an output redirection "need approval".
func shellOutsideReason(q Query, rs RuleSet) string {
	h := shellOutsideHit(q, rs)
	if h == nil {
		return ""
	}
	dirs := quotedDirs(workingDirs(q))
	switch {
	case h.Cmd == ">":
		return fmt.Sprintf("Output redirection to '%s' needs approval. The path is outside the working directories for this session (%s). Allowing runs the command as written.", h.Path, dirs)
	case h.Cmd == "<":
		return fmt.Sprintf("Input redirection from '%s' was blocked. For security, sxh may only read files in the allowed working directories for this session: %s.", h.Path, dirs)
	case h.Write:
		return fmt.Sprintf("%s in '%s' needs approval. The path is outside the working directories for this session (%s). Allowing runs the command as written.", h.Cmd, h.Path, dirs)
	}
	return fmt.Sprintf("%s in '%s' was blocked. For security, sxh may only %s the allowed working directories for this session: %s.",
		h.Cmd, h.Path, shellReadVerbs[h.Cmd], dirs)
}

// shellOutsideWriteReason is shellOutsideReason for the first path the
// command would write outside the working directories ("" when it names
// none, or reads one first: a read has its own answer).
func shellOutsideWriteReason(q Query) string {
	h := shellOutsideHit(q, RuleSet{})
	if h == nil || !(h.Write || h.Cmd == ">") {
		return ""
	}
	return shellOutsideReason(q, RuleSet{})
}

// shellInsideWriteReason is the reason Claude Code 2.1.339 gives for a
// command that creates, changes or removes a path inside the working
// directories (mkdir, touch, rm, rmdir, mv, cp, tee, sed -i) when it
// asks: "touch in '<p>' needs approval. The path is inside the working
// directories for this session ('<dir>'), and Claude Code asks before a
// shell command creates, changes or removes files there." (parity
// harness bash/denied, 2026-12-10), and for an output redirection to
// one (2.1.351). "" when the command names no such path.
func shellInsideWriteReason(q Query) string {
	dirs := workingDirs(q)
	for _, h := range shellPaths(q.Resource, q.Home, shellCwd(q)) {
		if !h.Write || !filepath.IsAbs(h.Path) || !inWorkingDirs(dirs, h.Path) {
			continue
		}
		if h.Cmd == ">" {
			// Claude Code 2.1.351 (live, -p, Bash and Monitor alike:
			// docs/cc-parity/captures/cc-2.1.351/sandbox/print/runs.txt,
			// sandbox/noauto-in).
			return fmt.Sprintf("Output redirection to '%s' needs approval. The path is inside the working directories for this session (%s), and sxh asks before a shell command creates, changes or removes files there.",
				h.Path, quotedDirs(dirs))
		}
		return fmt.Sprintf("%s in '%s' needs approval. The path is inside the working directories for this session (%s), and sxh asks before a shell command creates, changes or removes files there.",
			h.Cmd, h.Path, quotedDirs(dirs))
	}
	return ""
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

// protectedFileOf returns the protected path a file edit writes ("" when
// none): its absolute path, or where its links land. Every component of
// the absolute path counts (Claude Code 2.1.346 `Am`: a workspace below a
// protected folder makes each write in it protected).
func protectedFileOf(q Query) string {
	if q.Path == nil {
		r := absResource(q.WorkspaceRoot, q.Resource)
		if r == "" {
			r = q.Resource
		}
		if ProtectedPath(r) != "" {
			return r
		}
		return ""
	}
	for _, p := range pathSpellings(q) {
		if ProtectedPath(p) != "" {
			return p
		}
	}
	return ""
}
