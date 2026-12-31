package permissions

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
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
	reason := fmt.Sprintf("sxh requested permissions to %s %s, but you haven't granted it yet.", verb, q.Path.Abs)
	if link := outsideLinkText(q); link != "" {
		// Claude Code 2.1.354 names the target of a link that leaves
		// the working directories, and nothing more elsewhere.
		reason += " " + link
	}
	return reason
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
	// Write: the command creates, changes or removes the path (cp and mv:
	// all they name).
	Write bool
	// Reads and Edits: what the command does with this very path. cp
	// reads its sources and edits its destination, mv both reads and
	// edits its sources, sed -i its files; a deny rule on Read or Edit
	// binds accordingly (shelldeny.go).
	Reads, Edits bool
	// Given is Path before ".." is worked out; Real is where it leads on
	// disk (followPath). Unsettled: that could not be told.
	Given, Real string
	Unsettled   bool
	// Word is the word as written, without its quotes.
	Word string
	// Glob: the word holds a wildcard, Path is the folder it expands in.
	Glob bool
	// LinkItself: the only operand of an rm is a symbolic link, named
	// without a trailing slash: rm removes the link alone.
	LinkItself bool
	// Pwd: the word names the working directory by $PWD.
	Pwd bool
	// Var: a variable the command sets, or $PWD, is part of the word.
	Var bool
}

// shellOutside is a shellPath outside the working directories.
type shellOutside = shellPath

// givenPath is an absolute path as Claude Code shows it when a link is
// on it: "." and doubled or trailing slashes are dropped, ".." stays.
func givenPath(a string) string {
	var parts []string
	for _, c := range strings.Split(filepath.ToSlash(a), "/") {
		if c != "" && c != "." {
			parts = append(parts, c)
		}
	}
	return "/" + strings.Join(parts, "/")
}

// findValues are the options of find whose value is no path.
var findValues = map[string]bool{"-name": true, "-iname": true, "-regex": true, "-iregex": true, "-type": true,
	"-maxdepth": true, "-mindepth": true, "-size": true, "-mtime": true, "-mmin": true, "-perm": true, "-user": true, "-group": true}

// shellKeywords may stand before a command of a compound statement.
var shellKeywords = map[string]bool{"if": true, "then": true, "elif": true, "else": true, "do": true, "while": true, "until": true, "!": true, "{": true}

// simpleCommand strips what may stand before the program of a simple
// command: a keyword of a compound statement (then cat f), VAR=value,
// the wrappers (timeout 5) and env without options.
func simpleCommand(argv []string) []string {
	for len(argv) > 0 {
		switch {
		case shellKeywords[argv[0]], envAssignRe.MatchString(argv[0]):
			argv = argv[1:]
			continue
		case len(argv) > 1 && argv[0] == "env" && !strings.HasPrefix(argv[1], "-"):
			argv = argv[1:]
			continue
		}
		rest := stripWrappers(argv)
		if len(rest) == len(argv) {
			return argv
		}
		argv = rest
	}
	return argv
}

// shellVars are the variables a command sets to plain text in commands
// of their own (F=a.txt; cat $F), with the working directory as PWD.
func shellVars(p shellParse, cwd string) map[string]string {
	vars := map[string]string{}
	if cwd != "" {
		vars["PWD"] = cwd
	}
	for _, seg := range p.Segments {
		if len(seg) > 1 && seg[0] == "export" {
			seg = seg[1:]
		}
		for i, w := range seg {
			if !envAssignRe.MatchString(w) {
				break
			}
			if i == len(seg)-1 {
				for _, w := range seg {
					name, v, _ := strings.Cut(w, "=")
					vars[strings.TrimSuffix(name, "+")] = expandVars(v, vars)
				}
			}
		}
	}
	return vars
}

var variableRe = regexp.MustCompile(`\$(?:([A-Za-z_][A-Za-z0-9_]*)|\{([A-Za-z_][A-Za-z0-9_]*)\})`)

// expandVars replaces the variables of vars in a word; others stay.
func expandVars(w string, vars map[string]string) string {
	if !strings.Contains(w, "$") {
		return w
	}
	return variableRe.ReplaceAllStringFunc(w, func(m string) string {
		if v, ok := vars[strings.Trim(m, "${}")]; ok {
			return v
		}
		return m
	})
}

// shellPaths lists the paths a shell command names, as arguments of a
// path command (relative ones taken from the shell's directory cwd; ""
// leaves them out) or as redirections. /dev/null and the standard
// streams are not paths. A `cd` earlier in the command moves the
// directory the later relative arguments are taken from.
func shellPaths(cmd, home, cwd string) []shellPath {
	p := parseShell(cmd)
	vars := shellVars(p, cwd)
	var out []shellPath
	var check func(word string, sp shellPath) string
	check = func(word string, sp shellPath) string {
		if p.Brace == "," {
			if words := expandBraces(word); len(words) > 1 {
				first := ""
				for i, w := range words {
					if c := check(w, sp); i == 0 {
						first = c
					}
				}
				return first
			}
		}
		sp.Pwd = strings.Contains(word, "$PWD") || strings.Contains(word, "${PWD}")
		expanded := expandVars(word, vars)
		sp.Var, sp.Word = expanded != word, expanded
		a, ok := shellHome(expanded, home)
		if !ok {
			sp.Path = a
			out = append(out, sp)
			return ""
		}
		slash := strings.HasSuffix(a, "/")
		if g := globBase(a); g != a {
			a, sp.Glob = g, true
		}
		if !filepath.IsAbs(a) {
			if cwd == "" {
				return ""
			}
			a = cwd + "/" + a
		}
		c := path.Clean(filepath.ToSlash(a))
		if c == "/dev/null" || strings.HasPrefix(c, "/dev/std") || strings.HasPrefix(c, "/dev/fd/") || c == "/dev/tty" {
			return c
		}
		sp.Path, sp.Given = c, givenPath(a)
		sp.Real, sp.Unsettled = followPath(a)
		if sp.LinkItself = sp.LinkItself && !slash && !sp.Glob; sp.LinkItself {
			st, err := os.Lstat(a)
			sp.LinkItself = err == nil && st.Mode()&os.ModeSymlink != 0
		}
		out = append(out, sp)
		return c
	}
	for _, t := range p.Redirects {
		check(t, shellPath{Cmd: ">", Write: true, Edits: true})
	}
	for _, t := range p.Inputs {
		check(t, shellPath{Cmd: "<", Reads: true})
	}
	depth := 0 // open "(" of subshells, glued to the words around them
	for _, seg := range p.Segments {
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
		if argv = simpleCommand(argv); len(argv) == 0 {
			continue
		}
		name := argv[0]
		_, read := shellReadVerbs[name]
		write := shellWriteCommands[name]
		if !read && !write {
			continue
		}
		if len(argv) == 1 {
			if (name == "ls" || name == "find") && cwd != "" {
				check(".", shellPath{Cmd: name, Reads: true})
			}
			continue
		}
		if name == "sed" && sedInPlace(argv[1:]) {
			write = true
		}
		var sources, targets []string
		if name == "cp" || name == "mv" {
			sources, targets = cpOperands(argv[1:])
		}
		skip := patternFirst[name]
		if skip && name != "tr" {
			// -e and -f give the pattern or script: every operand is a path.
			for _, a := range argv[1:] {
				if strings.HasPrefix(a, "-f") || strings.HasPrefix(a, "--file") || a == "--from-file" ||
					name != "awk" && name != "jq" && (a == "-e" || strings.HasPrefix(a, "--regexp") || strings.HasPrefix(a, "--expression")) {
					skip = false
				}
			}
		}
		flags := true
		first := ""
		from, operands := len(out), 0
		for i := 1; i < len(argv); i++ {
			a := argv[i]
			if flags && a == "--" {
				flags = false
				continue
			}
			sp := shellPath{Cmd: name, Write: write, Reads: read, Edits: write}
			if name == "cp" || name == "mv" {
				src := oneOf(a, sources...)
				sp.Reads, sp.Edits = src, !src || name == "mv" || oneOf(a, targets...)
			}
			if flags && strings.HasPrefix(a, "-") && a != "-" {
				if name == "find" && findValues[a] {
					i++
				} else if j := strings.IndexByte(a, '='); j > 0 {
					if !oneOf(a[:j], "--file", "--files0-from", "--from-file", "--exclude-from", "--target-directory") {
						sp.Reads, sp.Edits = false, false // --include=*.go
					}
					check(a[j+1:], sp) // --file=/etc/x
				} else if patternFirst[name] && name != "tr" && strings.HasPrefix(a, "-f") && len(a) > 2 {
					check(a[2:], sp) // -f/etc/x
				} else if a == "-e" && oneOf(name, "grep", "egrep", "fgrep", "rg", "sed") {
					i++ // the pattern or script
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
			operands++
			sp.LinkItself = name == "rm"
			c := check(a, sp)
			if first == "" {
				first = c
			}
		}
		if operands > 1 {
			for i := from; i < len(out); i++ {
				out[i].LinkItself = false
			}
		}
		if operands == 0 && (name == "ls" || name == "find") && cwd != "" {
			check(".", shellPath{Cmd: name, Reads: true})
		}
		if name == "cd" && first != "" {
			cwd = first
		}
	}
	return out
}

// realDirs are the working directories with their own links followed.
func realDirs(dirs []string) []string {
	out := append([]string(nil), dirs...)
	for _, d := range dirs {
		if real, _ := followPath(d); real != filepath.Clean(d) {
			out = append(out, real)
		}
	}
	return out
}

// outsideOf reports whether the path lies outside dirs. A command that
// only reads is judged by where the path leads; one that writes also by
// how the path is written (Claude Code 2.1.354, live:
// docs/cc-parity/captures/cc-2.1.354/paths).
func (sp shellPath) outsideOf(dirs, real []string) bool {
	if !filepath.IsAbs(sp.Path) || sp.Unsettled {
		return true
	}
	if !inWorkingDirs(real, sp.Real) {
		return true
	}
	return sp.Write && !inWorkingDirs(dirs, sp.Path)
}

// shellOutsidePaths lists the paths of shellPaths that lie outside dirs
// (and those that cannot be resolved before the command runs).
func shellOutsidePaths(cmd string, dirs []string, home, cwd string) []shellOutside {
	var out []shellOutside
	real := realDirs(dirs)
	for _, sp := range shellPaths(cmd, home, cwd) {
		if sp.outsideOf(dirs, real) {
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
	return pathRuleCovering(rs, q, "Read", p) != nil
}

// pathRuleCovering returns the allow rule on tool (Read or Edit) with a
// path pattern that covers the path p, nil when there is none.
func pathRuleCovering(rs RuleSet, q Query, tool, p string) *PolicyRule {
	class := EffectClassRead
	if tool != "Read" {
		class = EffectClassWrite
	}
	rq := Query{Tool: tool, Resource: p, Effects: []string{class}, Mode: q.Mode,
		WorkspaceRoot: q.WorkspaceRoot, Home: q.Home, WorkingDirs: q.WorkingDirs,
		Path: &tools.PathInfo{Given: p, Abs: p, Real: p, Outside: true, Write: tool != "Read"}}
	named := func(r PolicyRule) bool {
		return r.Effect == Allow && !r.NotInEffect && r.ResourcePattern != "" && r.ResourcePattern != "*"
	}
	if r := bestMatch(rs.All(), rq, named); r != nil {
		return r
	}
	// Read(dir/**) covers the folder itself: `ls dir`.
	for _, r := range rs.All() {
		onTool, _ := path.Match(r.ToolPattern, tool)
		if dir, ok := strings.CutSuffix(r.ResourcePattern, "/**"); ok && dir != "" && named(r) && r.Match == MatchPath &&
			onTool && MatchPathRule(dir, "", p) && !strings.ContainsAny(dir, "*?[") {
			return &r
		}
	}
	return nil
}

// covered reports whether allow rules lift the check of a path outside:
// a Read rule on where a read path leads; for a write, Edit rules that
// cover both the path as written and where it leads (Claude Code
// 2.1.354, live: a rule on the target of a link alone does not).
func (sp shellPath) covered(rs RuleSet, q Query) bool {
	if !filepath.IsAbs(sp.Path) || sp.Unsettled {
		return false
	}
	if !sp.Write {
		return readRuleCovers(rs, q, sp.Real)
	}
	return pathRuleCovering(rs, q, "Edit", sp.Path) != nil && (sp.Real == sp.Path || pathRuleCovering(rs, q, "Edit", sp.Real) != nil)
}

// shellOutsideHit returns the first path outside the working
// directories a shell command names that no Read or Edit rule covers
// (nil when there is none).
func shellOutsideHit(q Query, rs RuleSet) *shellOutside {
	for _, h := range shellOutsidePaths(q.Resource, workingDirs(q), q.Home, shellCwd(q)) {
		if h.covered(rs, q) {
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
	if h.Write || h.Unsettled {
		if h.Write && h.Glob && h.Cmd != ">" {
			return wildcardText
		}
		if why := linkText(q, *h); why != "" {
			return why
		}
	}
	dirs, shown := quotedDirs(workingDirs(q)), h.Path
	if _, err := os.Lstat(h.Real); err == nil && !h.Write {
		// A read is named by the file it reaches.
		shown = h.Real
	}
	switch {
	case h.Cmd == ">":
		return fmt.Sprintf("Output redirection to '%s' needs approval. The path is outside the working directories for this session (%s). Allowing runs the command as written.", h.Path, dirs)
	case h.Cmd == "<":
		return fmt.Sprintf("Input redirection from '%s' was blocked. For security, sxh may only read files in the allowed working directories for this session: %s.", shown, dirs)
	case h.Write:
		return fmt.Sprintf("%s in '%s' needs approval. The path is outside the working directories for this session (%s). Allowing runs the command as written.", h.Cmd, h.Path, dirs)
	}
	return fmt.Sprintf("%s in '%s' was blocked. For security, sxh may only %s the allowed working directories for this session: %s.",
		h.Cmd, shown, shellReadVerbs[h.Cmd], dirs)
}

// shellOutsideWriteReason is shellOutsideReason for the first path the
// command would write outside the working directories ("" when it names
// none, or reads one first: a read has its own answer).
func shellOutsideWriteReason(q Query) string {
	h := shellOutsideHit(q, RuleSet{})
	if h == nil || !h.Write && !ReadOnlyShellCommand(q.Resource) {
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
	if why := uncheckedWrite(q, dirs); why != "" {
		return why
	}
	if q.Mode == ModeAcceptEdits {
		// The path is fine there; what asks is the command itself (Claude
		// Code 2.1.358, live, -p: `mv a.txt b`).
		return ""
	}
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

// Claude Code 2.1.354's questions about a path whose target its text
// alone does not tell.
const (
	wildcardText = "*, ? and square brackets count as wildcards, so what this may change or delete can't be checked. A path without them can be."
	approvalText = "This command requires approval"
	braceText    = "Brace characters in write target require manual approval — bash may brace-expand to paths outside the working directory"
	climbText    = "Path contains '..' traversal after a directory segment, which may follow a symlink outside the working directory"
)

// optionsText is the refusal of cp or mv with an option (2.1.358, live:
// both, `--` too, under a rule on the command and in acceptEdits);
// optionsAskText the prompt's words for it.
func optionsText(name string) string {
	return name + " with flags requires manual approval to ensure path safety. For security, sxh cannot automatically validate " + name + " commands that use flags, as some flags like --target-directory=PATH can bypass path validation."
}

func optionsAskText(name string) string {
	return "With these options, the files " + name + " changes can't be checked before it runs"
}

// writesWildcard reports a file command (touch, mkdir, rm, mv, cp, tee,
// sed -i) whose target is a wildcard.
func writesWildcard(q Query) bool {
	for _, h := range shellPaths(q.Resource, q.Home, shellCwd(q)) {
		if h.Write && h.Glob && h.Cmd != ">" {
			return true
		}
	}
	return false
}

// uncheckedWrite is the question about a file command inside the working
// directories whose text does not tell what it changes ("" for others).
func uncheckedWrite(q Query, dirs []string) string {
	for _, h := range shellPaths(q.Resource, q.Home, shellCwd(q)) {
		switch {
		case !h.Write || !filepath.IsAbs(h.Path) || !inWorkingDirs(dirs, h.Path):
		case h.Cmd != ">" && h.Glob:
			return wildcardText
		case strings.ContainsAny(h.Path, "{}"):
			return braceText
		case (h.Cmd == "cp" || h.Cmd == "mv") && runsWithOptions(q.Resource, h.Cmd):
			return optionsText(h.Cmd)
		case h.Cmd == "touch" && runsWithOptions(q.Resource, "touch"):
			return approvalText
		case climbs(h.Given):
			return climbText
		}
	}
	return ""
}

// runsWithOptions reports a command that runs name with an option.
func runsWithOptions(cmd, name string) bool {
	for _, seg := range parseShell(cmd).Segments {
		if argv := simpleCommand(seg); len(argv) > 0 && argv[0] == name && anyArg(argv[1:], func(a string) bool { return len(a) > 1 && a[0] == '-' }) {
			return true
		}
	}
	return false
}

// climbs reports a path with a ".." after a folder.
func climbs(given string) bool {
	return strings.Contains(given, "/../") || strings.HasSuffix(given, "/..")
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
