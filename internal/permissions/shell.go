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
	// Redirects lists the targets of output redirections other than
	// /dev/null and file-descriptor duplication.
	Redirects []string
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
			return
		}
		if len(argv) == 0 && envAssignRe.MatchString(w) {
			p.Opaque = true
		}
		argv = append(argv, w)
	}
	endSegment := func() {
		endWord()
		if pending != "" {
			p.Opaque = true // redirection without a target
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
				p.Opaque = true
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
					p.Opaque = true
					word.WriteRune(rs[j])
				default:
					word.WriteRune(rs[j])
				}
				j++
			}
			if j >= n {
				p.Opaque = true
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
			p.Opaque = true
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
			p.Opaque = true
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
				p.Opaque = true // here-document, process substitution, read-write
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
	return p
}

// stripWrappers removes command wrappers that only change how the wrapped
// command runs (timeout, nohup, time, nice), so rules and allow-lists see
// the real command.
func stripWrappers(argv []string) []string {
	for len(argv) > 1 {
		switch argv[0] {
		case "nohup", "time":
			argv = argv[1:]
		case "timeout":
			i := 1
			for i < len(argv) && strings.HasPrefix(argv[i], "-") {
				if argv[i] == "-k" || argv[i] == "-s" || argv[i] == "--kill-after" || argv[i] == "--signal" {
					i++
				}
				i++
			}
			i++ // the duration
			if i >= len(argv) {
				return argv
			}
			argv = argv[i:]
		case "nice":
			i := 1
			for i < len(argv) && strings.HasPrefix(argv[i], "-") {
				if argv[i] == "-n" || argv[i] == "--adjustment" {
					i++
				}
				i++
			}
			if i >= len(argv) {
				return argv
			}
			argv = argv[i:]
		default:
			return argv
		}
	}
	return argv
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
