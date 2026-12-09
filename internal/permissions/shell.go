package permissions

import (
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// shellParse is a deliberately conservative static reading of a shell
// command line. It is used to decide whether a command is read-only (plan
// mode), a plain file command inside the workspace (acceptEdits), or
// covered by a resource rule. It is text matching, not a sandbox: anything
// it cannot read with certainty is marked Opaque and treated as unknown.
type shellParse struct {
	// Segments holds the argv of every simple command (split on ; && ||
	// | & and newlines).
	Segments [][]string
	// Opaque is set when the command uses constructs that cannot be
	// checked before it runs: variable or command substitution,
	// subshells, here-documents, background jobs, environment
	// assignments or unbalanced quotes.
	Opaque bool
	// AssignOnly: Opaque only because a command starts with an
	// environment assignment (FOO=1 npm test); the assignment is the
	// first word of its segment.
	AssignOnly bool
	// Redirects lists the targets of output redirections other than
	// /dev/null and file-descriptor duplication.
	Redirects []string
	// Inputs lists the files of input redirections (< file).
	Inputs []string
}

var envAssignRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)

func isDigits(s string) bool {
	if s == "" {
		return false
	}
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

// parseShell tokenizes cmd. See shellParse.
func parseShell(cmd string) shellParse {
	var (
		p       shellParse
		argv    []string
		word    strings.Builder
		inWord  bool
		pending = "" // "", ">" (output target expected) or "<" (input target expected)
		// hard: a construct that cannot be read; assign: a command
		// starts with VAR=value.
		hard, assign bool
	)
	endWord := func() {
		if !inWord {
			return
		}
		w := word.String()
		word.Reset()
		inWord = false
		switch pending {
		case ">":
			pending = ""
			if w != "/dev/null" {
				p.Redirects = append(p.Redirects, w)
			}
			return
		case "<":
			pending = ""
			p.Inputs = append(p.Inputs, w)
			return
		}
		if len(argv) == 0 && envAssignRe.MatchString(w) {
			assign = true
		}
		argv = append(argv, w)
	}
	endSegment := func() {
		endWord()
		if pending != "" {
			hard = true // redirection without a target
			pending = ""
		}
		if len(argv) > 0 {
			p.Segments = append(p.Segments, argv)
		}
		argv = nil
	}
	rs := []rune(cmd)
	n := len(rs)
	for i := 0; i < n; i++ {
		c := rs[i]
		switch c {
		case '\'':
			inWord = true
			j := i + 1
			for j < n && rs[j] != '\'' {
				word.WriteRune(rs[j])
				j++
			}
			if j >= n {
				hard = true
			}
			i = j
		case '"':
			inWord = true
			j := i + 1
			for j < n && rs[j] != '"' {
				switch rs[j] {
				case '\\':
					if j+1 < n {
						j++
						if rs[j] != '\n' {
							word.WriteRune(rs[j])
						}
					}
				case '$', '`':
					hard = true
					word.WriteRune(rs[j])
				default:
					word.WriteRune(rs[j])
				}
				j++
			}
			if j >= n {
				hard = true
			}
			i = j
		case '\\':
			if i+1 < n {
				i++
				if rs[i] != '\n' {
					inWord = true
					word.WriteRune(rs[i])
				}
			}
		case ' ', '\t', '\r':
			endWord()
		case '\n', ';':
			endSegment()
		case '#':
			if inWord {
				word.WriteRune(c)
				break
			}
			for i < n && rs[i] != '\n' {
				i++
			}
			endSegment()
		case '$', '`', '(', ')':
			hard = true
			inWord = true
			word.WriteRune(c)
		case '|':
			endSegment()
			if i+1 < n && (rs[i+1] == '|' || rs[i+1] == '&') {
				i++
			}
		case '&':
			if i+1 < n && rs[i+1] == '&' {
				endSegment()
				i++
				break
			}
			if i+1 < n && rs[i+1] == '>' {
				// &> file / &>> file
				endWord()
				i++
				if i+1 < n && rs[i+1] == '>' {
					i++
				}
				pending = ">"
				break
			}
			// background job
			hard = true
			endSegment()
		case '>':
			// A digits-only word glued to the operator is a descriptor.
			if inWord && isDigits(word.String()) {
				word.Reset()
				inWord = false
			}
			endWord()
			if i+1 < n && (rs[i+1] == '>' || rs[i+1] == '|') {
				i++
			}
			if i+1 < n && rs[i+1] == '&' {
				// >&N duplicates a descriptor; >&file writes.
				j := i + 2
				for j < n && rs[j] >= '0' && rs[j] <= '9' {
					j++
				}
				if j > i+2 && (j == n || strings.ContainsRune(" \t\n;|&", rs[j])) {
					i = j - 1
					break
				}
				if j == i+2 && j < n && rs[j] == '-' {
					i = j
					break
				}
				i++
			}
			pending = ">"
		case '<':
			if inWord && isDigits(word.String()) {
				word.Reset()
				inWord = false
			}
			endWord()
			if i+1 < n && (rs[i+1] == '<' || rs[i+1] == '(' || rs[i+1] == '>') {
				hard = true // here-document, process substitution, read-write
				i++
				break
			}
			if i+1 < n && rs[i+1] == '&' {
				i++
				for i+1 < n && (rs[i+1] >= '0' && rs[i+1] <= '9' || rs[i+1] == '-') {
					i++
				}
				break
			}
			pending = "<"
		default:
			inWord = true
			word.WriteRune(c)
		}
	}
	endSegment()
	p.Opaque = hard || assign
	p.AssignOnly = assign && !hard
	return p
}

// stripWrappers removes command wrappers that only change how the wrapped
// command runs, so rules and allow-lists see the real command. The set and
// the accepted option forms are Claude Code 2.1.339's (its wrapper
// patterns, for example `^stdbuf(?:[ \t]+-[ioe][LN0-9]+)+[ \t]+(?:--[ \t]+)?`
// and `^command(?:[ \t]+-p+)*(?:[ \t]+--)?[ \t]+(?!-)`): timeout, time,
// nice, nohup, stdbuf, command, builtin, noglob and xargs. A wrapper with
// an option outside those forms is left in place, so the command is
// matched as written.
func stripWrappers(argv []string) []string {
	for len(argv) > 1 {
		rest, ok := stripOneWrapper(argv)
		if !ok || len(rest) == 0 {
			return argv
		}
		argv = rest
	}
	return argv
}

// timeoutValue matches the value of timeout's -k and -s options.
func timeoutValue(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !(r >= 'A' && r <= 'Z' || r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || strings.ContainsRune("_.+-", r)) {
			return false
		}
	}
	return true
}

// timeoutDuration matches `\d+(?:\.\d+)?[smhd]?`.
func timeoutDuration(s string) bool {
	if s != "" && strings.ContainsRune("smhd", rune(s[len(s)-1])) {
		s = s[:len(s)-1]
	}
	whole, frac, dotted := strings.Cut(s, ".")
	if !isDigits(whole) {
		return false
	}
	return !dotted || isDigits(frac)
}

// skipDashDash drops one leading "--".
func skipDashDash(argv []string) []string {
	if len(argv) > 0 && argv[0] == "--" {
		return argv[1:]
	}
	return argv
}

// stripOneWrapper removes the wrapper at argv[0] with its options. ok is
// false when argv[0] is no wrapper or its options are not in Claude Code's
// accepted forms.
func stripOneWrapper(argv []string) (rest []string, ok bool) {
	switch argv[0] {
	case "nohup", "time":
		return skipDashDash(argv[1:]), true
	case "timeout":
		i := 1
		for i < len(argv) {
			a := argv[i]
			switch {
			case a == "--foreground" || a == "--preserve-status" || a == "--verbose" || a == "-v":
				i++
			case strings.HasPrefix(a, "--kill-after=") || strings.HasPrefix(a, "--signal="):
				if _, v, _ := strings.Cut(a, "="); !timeoutValue(v) {
					return nil, false
				}
				i++
			case a == "--kill-after" || a == "--signal" || a == "-k" || a == "-s":
				if i+1 >= len(argv) || !timeoutValue(argv[i+1]) {
					return nil, false
				}
				i += 2
			case len(a) > 2 && (strings.HasPrefix(a, "-k") || strings.HasPrefix(a, "-s")) && timeoutValue(a[2:]):
				i++
			default:
				goto duration
			}
		}
	duration:
		rest = skipDashDash(argv[i:])
		if len(rest) < 2 || !timeoutDuration(rest[0]) {
			return nil, false
		}
		return rest[1:], true
	case "nice":
		rest = argv[1:]
		switch {
		case len(rest) >= 2 && rest[0] == "-n" && isDigits(strings.TrimPrefix(rest[1], "-")):
			rest = rest[2:]
		case len(rest) >= 1 && len(rest[0]) > 1 && rest[0][0] == '-' && isDigits(rest[0][1:]):
			rest = rest[1:]
		}
		return skipDashDash(rest), true
	case "stdbuf":
		i := 1
		for i < len(argv) && stdbufOption(argv[i]) {
			i++
		}
		if i == 1 {
			return nil, false
		}
		return skipDashDash(argv[i:]), true
	case "command":
		i := 1
		for i < len(argv) && len(argv[i]) > 1 && strings.Trim(argv[i], "p") == "-" {
			i++
		}
		rest = skipDashDash(argv[i:])
		if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
			return nil, false
		}
		return rest, true
	case "builtin":
		rest = skipDashDash(argv[1:])
		if len(rest) == 0 || strings.HasPrefix(rest[0], "-") {
			return nil, false
		}
		return rest, true
	case "noglob":
		if strings.HasPrefix(argv[1], "-") {
			return nil, false
		}
		return argv[1:], true
	case "xargs":
		return stripXargs(argv)
	}
	return nil, false
}

// stdbufOption matches `-[ioe][LN0-9]+`.
func stdbufOption(a string) bool {
	if len(a) < 3 || a[0] != '-' || !strings.ContainsRune("ioe", rune(a[1])) {
		return false
	}
	for _, r := range a[2:] {
		if r != 'L' && r != 'N' && (r < '0' || r > '9') {
			return false
		}
	}
	return true
}

// stripXargs removes xargs and its options; the wrapped command is the
// rest. The options are the ones Claude Code accepts for xargs: -I and -E
// with a word, -n, -P, -L and -s with a number, -d with one character, and
// the switches -0, -t, -r and -x. -i and -e (optional arguments) and any
// other option keep xargs in place.
func stripXargs(argv []string) (rest []string, ok bool) {
	i := 1
	for i < len(argv) && strings.HasPrefix(argv[i], "-") && argv[i] != "-" {
		a := argv[i]
		if a == "--" {
			i++
			break
		}
		if len(a) < 2 || a[1] == '-' {
			return nil, false
		}
		// A bundle of switches, optionally ending in an option with a value.
		j := 1
		for ; j < len(a); j++ {
			c := a[j]
			if strings.IndexByte("0trx", c) >= 0 {
				continue
			}
			if strings.IndexByte("IEnPLsd", c) < 0 {
				return nil, false
			}
			val := a[j+1:]
			if val == "" {
				i++
				if i >= len(argv) {
					return nil, false
				}
				val = argv[i]
			}
			if strings.IndexByte("nPLs", c) >= 0 && !isDigits(val) {
				return nil, false
			}
			break
		}
		i++
	}
	if i >= len(argv) {
		return nil, false
	}
	return argv[i:], true
}

func anyArg(args []string, bad func(string) bool) bool {
	for _, a := range args {
		if bad(a) {
			return true
		}
	}
	return false
}

func hasPrefixAny(s string, prefixes ...string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func oneOf(s string, list ...string) bool {
	for _, x := range list {
		if s == x {
			return true
		}
	}
	return false
}

// shortFlag reports whether a is a single-dash flag cluster containing c.
func shortFlag(a string, c byte) bool {
	return len(a) > 1 && a[0] == '-' && a[1] != '-' && strings.IndexByte(a[1:], c) >= 0
}

func positional(args []string) []string {
	var out []string
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			out = append(out, a)
		}
	}
	return out
}

// readOnlyCommands are commands that only observe. A nil check accepts
// every argument list; otherwise the check must return true.
var readOnlyCommands = map[string]func(args []string) bool{
	"ls": nil, "cat": nil, "head": nil, "tail": nil, "wc": nil, "pwd": nil,
	"grep": nil, "egrep": nil, "fgrep": nil, "echo": nil, "printf": nil,
	"which": nil, "type": nil, "whoami": nil, "id": nil, "hostname": nil,
	"uname": nil, "stat": nil, "du": nil, "df": nil, "cut": nil, "tr": nil,
	"diff": nil, "cmp": nil, "basename": nil, "dirname": nil, "realpath": nil,
	"readlink": nil, "printenv": nil, "true": nil, "false": nil, "test": nil,
	"[": nil, "nl": nil, "od": nil, "hexdump": nil, "column": nil, "jq": nil,
	"sha256sum": nil, "sha1sum": nil, "md5sum": nil, "cksum": nil, "ps": nil,
	"cd": nil, "tac": nil, "rev": nil, "comm": nil, "fold": nil, "expand": nil,
	"env": func(args []string) bool { return len(args) == 0 },
	"rg": func(args []string) bool {
		return !anyArg(args, func(a string) bool { return hasPrefixAny(a, "--pre", "--hostname-bin") })
	},
	"find": func(args []string) bool {
		return !anyArg(args, func(a string) bool {
			return oneOf(a, "-delete", "-exec", "-execdir", "-ok", "-okdir", "-fprint", "-fprint0", "-fprintf", "-fls")
		})
	},
	"sort": func(args []string) bool {
		return !anyArg(args, func(a string) bool { return shortFlag(a, 'o') || strings.HasPrefix(a, "--output") })
	},
	"uniq": func(args []string) bool { return len(positional(args)) <= 1 },
	"tree": func(args []string) bool {
		return !anyArg(args, func(a string) bool { return shortFlag(a, 'o') })
	},
	"date": func(args []string) bool {
		return !anyArg(args, func(a string) bool { return shortFlag(a, 's') || strings.HasPrefix(a, "--set") })
	},
	"file": func(args []string) bool {
		return !anyArg(args, func(a string) bool { return shortFlag(a, 'C') || a == "--compile" })
	},
	"git": readOnlyGit,
}

// gitReadOnlySubcommands only observe the repository whatever their
// arguments (except the generic output-to-file flags checked separately).
var gitReadOnlySubcommands = map[string]bool{
	"status": true, "log": true, "diff": true, "show": true, "shortlog": true,
	"blame": true, "describe": true, "rev-parse": true, "rev-list": true,
	"ls-files": true, "ls-tree": true, "cat-file": true, "merge-base": true,
	"grep": true, "whatchanged": true, "name-rev": true, "cherry": true,
	"count-objects": true, "show-ref": true, "for-each-ref": true,
	"diff-tree": true, "diff-files": true, "diff-index": true,
	"check-ignore": true, "version": true, "help": true, "--version": true,
}

var gitBranchListFlags = map[string]bool{
	"-a": true, "-r": true, "-v": true, "-vv": true, "--all": true, "--remotes": true,
	"--list": true, "-l": true, "--show-current": true, "--verbose": true,
	"--no-color": true, "--color": true, "--merged": true, "--no-merged": true,
	"--contains": true, "--no-contains": true, "--no-column": true, "--column": true,
}

func readOnlyGit(args []string) bool {
	// Global options: only the harmless ones are accepted before the
	// subcommand (-c can run arbitrary programs through configuration).
	i := 0
	for i < len(args) && strings.HasPrefix(args[i], "-") {
		switch args[i] {
		case "--no-pager", "--no-optional-locks", "--version":
			i++
		case "-C":
			i += 2
		default:
			return false
		}
	}
	if i >= len(args) {
		return i > 0 && args[i-1] == "--version"
	}
	sub, rest := args[i], args[i+1:]
	if anyArg(rest, func(a string) bool {
		return hasPrefixAny(a, "--output", "--exec", "--upload-pack", "--open-files-in-pager") || a == "-O"
	}) {
		return false
	}
	if gitReadOnlySubcommands[sub] {
		return true
	}
	switch sub {
	case "branch":
		listing := len(rest) == 0
		for _, a := range rest {
			if !strings.HasPrefix(a, "-") {
				continue
			}
			name := a
			if k := strings.IndexByte(a, '='); k > 0 {
				name = a[:k]
			}
			if !gitBranchListFlags[name] && name != "--sort" && name != "--format" {
				return false
			}
			listing = true
		}
		// "git branch <name>" creates a branch; a name is only a pattern
		// or commit next to a listing flag.
		return listing
	case "remote":
		return len(rest) == 0 || (len(rest) == 1 && oneOf(rest[0], "-v", "--verbose")) || rest[0] == "get-url"
	case "tag":
		if len(rest) == 0 {
			return true
		}
		return oneOf(rest[0], "-l", "--list", "-n")
	case "stash":
		return len(rest) > 0 && oneOf(rest[0], "list", "show")
	case "config":
		return len(rest) > 0 && oneOf(rest[0], "--get", "--get-all", "--get-regexp", "--list", "-l")
	case "reflog":
		return len(rest) == 0 || rest[0] == "show"
	case "worktree":
		return len(rest) == 1 && rest[0] == "list"
	}
	return false
}

func readOnlySegment(argv []string) bool {
	argv = stripWrappers(argv)
	if len(argv) == 0 {
		return false
	}
	check, ok := readOnlyCommands[argv[0]]
	if !ok {
		return false
	}
	return check == nil || check(argv[1:])
}

// ReadOnlyShellCommand reports whether cmd is on the read-only allow-list:
// every simple command only observes (ls, cat, head, tail, wc, grep, rg,
// find, git status/log/diff/show/branch, ...), nothing is redirected to a
// file, nothing is piped into a writer, and the command line contains
// nothing that cannot be checked statically.
func ReadOnlyShellCommand(cmd string) bool {
	p := parseShell(cmd)
	if p.Opaque || len(p.Redirects) > 0 || len(p.Segments) == 0 {
		return false
	}
	for _, seg := range p.Segments {
		if !readOnlySegment(seg) {
			return false
		}
	}
	return true
}

var fileCommands = map[string]bool{"mkdir": true, "touch": true, "mv": true, "cp": true, "rm": true, "rmdir": true}

// insideWorkspace reports whether a path argument of a shell command stays
// inside root, returning its cleaned slash-separated path relative to
// root. Home-relative and escaping paths are outside.
func insideWorkspace(root, arg string) (string, bool) {
	if arg == "" || strings.HasPrefix(arg, "~") {
		return "", false
	}
	if filepath.IsAbs(arg) {
		if root == "" {
			return "", false
		}
		rel, err := filepath.Rel(filepath.Clean(root), filepath.Clean(arg))
		if err != nil {
			return "", false
		}
		arg = rel
	}
	clean := path.Clean(filepath.ToSlash(arg))
	if clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	return clean, true
}

// WorkspaceFileCommand reports whether cmd consists only of common file
// commands (mkdir, touch, mv, cp, rm, rmdir), optionally mixed with
// read-only commands, whose every path argument stays inside the workspace
// root and touches neither a protected path nor the root itself. Such
// commands are auto-approved in acceptEdits mode.
func WorkspaceFileCommand(cmd, root string) bool {
	p := parseShell(cmd)
	if p.Opaque || len(p.Redirects) > 0 || len(p.Segments) == 0 {
		return false
	}
	found := false
	for _, seg := range p.Segments {
		argv := stripWrappers(seg)
		if len(argv) == 0 {
			return false
		}
		if argv[0] == "cd" {
			return false // later relative paths would no longer be checkable
		}
		if !fileCommands[argv[0]] {
			if readOnlySegment(argv) {
				continue
			}
			return false
		}
		found = true
		targets := 0
		flags := true
		for _, a := range argv[1:] {
			if flags && a == "--" {
				flags = false
				continue
			}
			if flags && strings.HasPrefix(a, "-") {
				continue
			}
			targets++
			rel, ok := insideWorkspace(root, a)
			if !ok || rel == "." || strings.ContainsAny(rel, "*?[") && strings.Trim(rel, "*?./") == "" {
				return false
			}
			if ProtectedPath(rel) != "" {
				return false
			}
		}
		if targets == 0 {
			return false
		}
	}
	return found
}

// CriticalRemoval reports whether cmd removes (rm, rmdir) a critical
// path: the filesystem root, a home directory, the workspace root or one
// of its ancestors, or a bare wildcard over one of them. It returns the
// offending argument. The check is best effort over what can be parsed.
func CriticalRemoval(cmd, root, home string) string {
	p := parseShell(cmd)
	root = filepath.Clean(root)
	for _, seg := range p.Segments {
		argv := stripWrappers(seg)
		for len(argv) > 1 && oneOf(argv[0], "sudo", "doas") {
			argv = stripWrappers(argv[1:])
		}
		if len(argv) < 2 || !oneOf(argv[0], "rm", "rmdir") {
			continue
		}
		for _, a := range argv[1:] {
			if strings.HasPrefix(a, "-") {
				continue
			}
			if criticalTarget(a, root, home) {
				return a
			}
		}
	}
	return ""
}

func criticalTarget(arg, root, home string) bool {
	// A trailing wildcard over a directory is the directory itself.
	t := arg
	for strings.HasSuffix(t, "/*") || strings.HasSuffix(t, "/.*") {
		t = t[:strings.LastIndexByte(t, '/')]
		if t == "" {
			t = "/"
		}
	}
	switch t {
	case "/", "~", "*", ".*", ".", "..", "$HOME", "${HOME}", "$PWD", "${PWD}":
		return true
	}
	if strings.HasPrefix(t, "~/") || strings.HasPrefix(t, "$HOME/") {
		if home == "" {
			return false
		}
		t = filepath.Join(home, t[strings.IndexByte(t, '/')+1:])
	}
	clean := path.Clean(filepath.ToSlash(t))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return true // the workspace root or above it
	}
	if !filepath.IsAbs(clean) {
		return false
	}
	if clean == "/" || (home != "" && clean == filepath.Clean(home)) {
		return true
	}
	if root != "" && root != "." {
		// The root itself or any ancestor of it.
		if clean == root || strings.HasPrefix(root, strings.TrimSuffix(clean, "/")+"/") {
			return true
		}
	}
	// Top-level system directories.
	return strings.Count(clean, "/") == 1
}

// dangerousShell reports whether a command line is high risk: privilege
// escalation, recursive or forced removal, history rewriting, raw device
// writes, or a download piped into a shell.
func dangerousShell(cmd string) bool {
	p := parseShell(cmd)
	fetch, shell := false, false
	for _, seg := range p.Segments {
		argv := stripWrappers(seg)
		if len(argv) == 0 {
			continue
		}
		args := argv[1:]
		switch argv[0] {
		case "sudo", "doas", "su", "dd", "shred", "mkfs", "fdisk", "reboot", "shutdown":
			return true
		case "rm":
			if anyArg(args, func(a string) bool {
				return shortFlag(a, 'r') || shortFlag(a, 'R') || shortFlag(a, 'f') || a == "--recursive" || a == "--force"
			}) {
				return true
			}
		case "chmod", "chown", "chgrp":
			if anyArg(args, func(a string) bool { return shortFlag(a, 'R') || a == "--recursive" }) {
				return true
			}
		case "git":
			pos := positional(args)
			if len(pos) == 0 {
				break
			}
			switch pos[0] {
			case "push":
				if anyArg(args, func(a string) bool {
					return shortFlag(a, 'f') || hasPrefixAny(a, "--force", "--delete", "--mirror")
				}) {
					return true
				}
			case "reset":
				if anyArg(args, func(a string) bool { return a == "--hard" }) {
					return true
				}
			case "clean", "filter-branch":
				return true
			}
		case "curl", "wget":
			fetch = true
		case "sh", "bash", "zsh", "fish", "dash":
			shell = true
		}
		if strings.HasPrefix(argv[0], "mkfs.") {
			return true
		}
	}
	return fetch && shell
}
