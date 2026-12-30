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
	// VarOnly: Opaque only because of plain variable references ($HOME,
	// $?): every command and argument word is still read.
	VarOnly bool
	// WordsRead: every command and argument word is still read, though
	// variables, arithmetic, assignments or a background job may make
	// the command Opaque.
	WordsRead bool
	// Redirects lists the targets of output redirections other than
	// /dev/null and file-descriptor duplication.
	Redirects []string
	// Inputs lists the files of input redirections (< file).
	Inputs []string
	// Background: a command of the line is a background job ("&").
	Background bool
	// Brace: an unquoted brace expansion makes the command opaque: ","
	// ({a,b}) or ".." ({1..3}).
	Brace string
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
func parseShell(cmd string) shellParse { return parseShellJobs(cmd, false) }

// parseShellJobs is parseShell; with jobsPlain a background job's "&"
// ends its command as ";" does and is only noted (Background), so that
// the commands around it can be judged.
func parseShellJobs(cmd string, jobsPlain bool) shellParse {
	var (
		p       shellParse
		argv    []string
		word    strings.Builder
		inWord  bool
		pending = "" // "", ">" (output target expected) or "<" (input target expected)
		// hard: a construct that cannot be read; assign: a command
		// starts with VAR=value.
		hard, assign bool
		// strict: unreadable for more than a plain variable reference.
		strict bool
		// lost: a word or a command could not be read at all.
		lost bool
		// docs: the here-documents opened on the current line.
		docs []heredoc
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
			hard, strict, lost = true, true, true // redirection without a target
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
				hard, strict, lost = true, true, true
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
					if rs[j] == '`' || !plainVariable(rs, j) {
						strict = true
						if end := arithmeticEnd(rs, j); end > 0 {
							for ; j < end; j++ {
								word.WriteRune(rs[j])
							}
						} else {
							lost = true
						}
					}
					word.WriteRune(rs[j])
				default:
					word.WriteRune(rs[j])
				}
				j++
			}
			if j >= n {
				hard, strict, lost = true, true, true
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
		case '\n':
			endSegment()
			if len(docs) > 0 {
				// The bodies of the line's here-documents are data, not
				// commands: deny and ask rules do not match text in them
				// (Claude Code 2.1.349, D349-05).
				var ok bool
				i, ok = skipHeredocBodies(rs, i+1, docs)
				i--
				docs = nil
				if !ok {
					hard, strict, lost = true, true, true // unterminated here-document
				}
			}
		case ';':
			endSegment()
		case '#':
			if inWord {
				word.WriteRune(c)
				break
			}
			// The comment runs to the line's end; the newline itself
			// ends the segment (and skips here-document bodies).
			for i+1 < n && rs[i+1] != '\n' {
				i++
			}
		case '$', '`', '(', ')':
			hard = true
			inWord = true
			if c != '$' || !plainVariable(rs, i) {
				strict = true
				if end := arithmeticEnd(rs, i); end > 0 {
					for ; i < end; i++ {
						word.WriteRune(rs[i])
					}
					c = rs[i]
				} else {
					lost = true
				}
			}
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
			p.Background = true
			if !jobsPlain {
				hard, strict = true, true
			}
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
			if i+2 < n && rs[i+1] == '<' && rs[i+2] != '<' {
				// A here-document: its delimiter is no argument, and its
				// body (the lines after this one) is skipped at the
				// line's end.
				hard, strict, lost = true, true, true
				d, next, ok := heredocDelimiter(rs, i+2)
				if !ok {
					i++
					break
				}
				docs = append(docs, d)
				i = next - 1
				break
			}
			if i+1 < n && (rs[i+1] == '<' || rs[i+1] == '(' || rs[i+1] == '>') {
				hard, strict, lost = true, true, true // here-string, process substitution, read-write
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
			if c == '{' && (i == 0 || rs[i-1] != '$') && p.Brace == "" {
				if p.Brace = braceExpansion(rs[i+1:]); p.Brace != "" {
					hard, strict, lost = true, true, true // the shell makes several words of it
				}
			}
			inWord = true
			word.WriteRune(c)
		}
	}
	endSegment()
	p.Opaque = hard || assign
	p.AssignOnly = assign && !hard
	p.VarOnly = hard && !strict && !assign
	p.WordsRead = !lost
	return p
}

// braceExpansion reports the kind of brace expansion the text after an
// unquoted "{" makes: "," ({a,b}), ".." ({1..3}) or "" (none: {}, @{1}).
func braceExpansion(rs []rune) string {
	kind := ""
	for i, c := range rs {
		switch {
		case c == '}':
			return kind
		case c == ',':
			kind = ","
		case c == '.' && i+1 < len(rs) && rs[i+1] == '.' && kind == "":
			kind = ".."
		case strings.ContainsRune(" \t\n;|&<>", c):
			return ""
		}
	}
	return ""
}

// expandBraces are the words the shell makes of a word with {a,b}
// (at most 64; {1..3} is left as it is).
func expandBraces(w string) []string {
	out := []string{w}
	for i := 0; i < len(out) && len(out) < 64; {
		pre, body, post, ok := cutBraces(out[i])
		if !ok {
			i++
			continue
		}
		var words []string
		for _, b := range body {
			words = append(words, pre+b+post)
		}
		out = append(out[:i], append(words, out[i+1:]...)...)
	}
	return out
}

// cutBraces splits a word at its first innermost {a,b}.
func cutBraces(w string) (pre string, body []string, post string, ok bool) {
	open := -1
	for i := 0; i < len(w); i++ {
		switch w[i] {
		case '{':
			open = i
		case '}':
			if open >= 0 && strings.Contains(w[open:i], ",") && (open == 0 || w[open-1] != '$') {
				return w[:open], strings.Split(w[open+1:i], ","), w[i+1:], true
			}
			open = -1
		}
	}
	return "", nil, "", false
}

// arithmeticEnd is the index of the last ")" of the $((…)) at rs[i], 0
// when there is none or it holds more than numbers, names and operators
// (a command substitution, quotes).
func arithmeticEnd(rs []rune, i int) int {
	if i+2 >= len(rs) || rs[i] != '$' || rs[i+1] != '(' || rs[i+2] != '(' {
		return 0
	}
	depth := 0
	for j := i + 1; j < len(rs); j++ {
		switch c := rs[j]; {
		case c == '(':
			depth++
		case c == ')':
			if depth--; depth == 0 {
				if rs[j-1] != ')' {
					return 0
				}
				return j
			}
			if depth == 1 && (j+1 >= len(rs) || rs[j+1] != ')') {
				return 0
			}
		case c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || strings.ContainsRune(" +-*/%<>=!&|^~?:,", c):
		default:
			return 0
		}
	}
	return 0
}

// plainVariable reports whether the "$" at rs[i] starts a plain variable
// reference ($NAME, $?, $1, $#, $$, $!, $@, $*): no command substitution
// and no ${…} expansion, which can hold one.
func plainVariable(rs []rune, i int) bool {
	if i+1 >= len(rs) {
		return false
	}
	c := rs[i+1]
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("?#$!@*", c)
}

// heredoc is a here-document opened by << (or <<-, which strips leading
// tabs from its lines).
type heredoc struct {
	delim    string
	stripTab bool
}

// heredocDelimiter reads the delimiter word after "<<" (at i, an
// optional "-" first). It returns the index after the word; ok is false
// when there is no word.
func heredocDelimiter(rs []rune, i int) (d heredoc, next int, ok bool) {
	n := len(rs)
	if i < n && rs[i] == '-' {
		d.stripTab = true
		i++
	}
	for i < n && (rs[i] == ' ' || rs[i] == '\t') {
		i++
	}
	var w strings.Builder
	for i < n {
		c := rs[i]
		switch {
		case c == '\'' || c == '"':
			j := i + 1
			for j < n && rs[j] != c {
				w.WriteRune(rs[j])
				j++
			}
			if j >= n {
				return d, i, false
			}
			i = j + 1
			continue
		case c == '\\' && i+1 < n:
			w.WriteRune(rs[i+1])
			i += 2
			continue
		case strings.ContainsRune(" \t\r\n;&|<>()", c):
		default:
			w.WriteRune(c)
			i++
			continue
		}
		break
	}
	d.delim = w.String()
	return d, i, d.delim != ""
}

// skipHeredocBodies skips the bodies of docs, one after the other, from
// the line that starts at i. It returns the index after the last
// delimiter line; ok is false when a body has no delimiter line.
func skipHeredocBodies(rs []rune, i int, docs []heredoc) (int, bool) {
	n := len(rs)
	for _, d := range docs {
		for {
			if i >= n {
				return n, false
			}
			j := i
			for j < n && rs[j] != '\n' {
				j++
			}
			line := string(rs[i:j])
			if d.stripTab {
				line = strings.TrimLeft(line, "\t")
			}
			i = j + 1
			if line == d.delim {
				break
			}
		}
	}
	if i > n {
		i = n
	}
	return i, true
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

// stripRuleWrappers is stripWrappers for allow rules: it stops at xargs.
// Since Claude Code 2.1.347 an allow rule such as Bash(rm *) does not
// cover a program that xargs runs (`find . | xargs rm`): the command is
// matched with xargs in it, so it asks, or is refused in -p (D347-57).
// Deny and ask rules still see the program behind xargs.
func stripRuleWrappers(argv []string) []string {
	for len(argv) > 1 && argv[0] != "xargs" {
		rest, ok := stripOneWrapper(argv)
		if !ok || len(rest) == 0 {
			return argv
		}
		argv = rest
	}
	return argv
}

// xargsProgram returns the command xargs runs in one simple command
// (wrappers before and after xargs stripped), or nil when the command
// does not run a program through xargs.
func xargsProgram(argv []string) []string {
	argv = stripRuleWrappers(argv)
	if len(argv) < 2 || argv[0] != "xargs" {
		return nil
	}
	rest, ok := stripXargsWith(argv, true)
	if !ok || len(rest) == 0 {
		return nil
	}
	return stripWrappers(rest)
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
// with a word of its own (not -I{}), -n, -P, -L and -s with a number, -d with one character, and
// the switches -0, -t, -r and -x. -i and -e (optional arguments) and any
// other option keep xargs in place.
func stripXargs(argv []string) (rest []string, ok bool) { return stripXargsWith(argv, false) }

// stripXargsWith is stripXargs; with attached it also reads -I{} and
// -Eword, to name the program behind an xargs that is asked about.
func stripXargsWith(argv []string, attached bool) (rest []string, ok bool) {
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
			if val != "" && (c == 'I' || c == 'E') && !attached && !withoutUnreadable {
				// Claude Code 2.1.358 (live, parity run oddguard): `ls |
				// xargs -I{} echo {}` asks about "xargs -I{} echo {}";
				// with the word apart (-I {}) it runs.
				return nil, false
			}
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

var fileCommands = map[string]bool{"mkdir": true, "touch": true, "mv": true, "cp": true, "rm": true, "rmdir": true}

// WorkspaceFileCommand is workspaceFileCommand for a command that starts
// in the workspace root, the only working directory, without rules.
func WorkspaceFileCommand(cmd, root string) bool {
	return workspaceFileCommand(Query{Resource: cmd, WorkspaceRoot: root}, RuleSet{})
}

// workspaceFileCommand reports whether the command of q consists only of
// common file commands (mkdir, touch, cp, rm, rmdir, a plain in-place sed
// substitution), optionally mixed with read-only commands, and of output
// redirections, whose every path lies in the working directories, as it
// is written and where its links lead, or is covered by Edit rules, and
// touches neither a protected path nor a working directory itself. Such
// commands are auto-approved in acceptEdits mode, and auto mode runs them
// without its classifier (Claude Code 2.1.351, live: `echo inside >
// inside.txt && cat inside.txt`, `echo x >> f`, `cat f > g`, `sed -i
// s/a/b/ f` are accepted in acceptEdits mode and, by the mode, in auto
// mode; a redirection of a command that is neither read-only nor a file
// command (`python3 -c … > out.txt`), one after a cd, and one to a path
// outside or to a settings file are not). Claude Code 2.1.354 also asks
// for a path with a wildcard or with ".." behind a folder, for cp with
// any option and for touch with one.
func workspaceFileCommand(q Query, rs RuleSet) bool {
	p := parseShell(q.Resource)
	if p.Opaque || len(p.Segments) == 0 {
		return false
	}
	found := len(p.Redirects) > 0
	for _, seg := range p.Segments {
		argv := stripWrappers(seg)
		if len(argv) == 0 || argv[0] == "cd" {
			return false // after cd the relative paths start elsewhere
		}
		if _, ok := sedSubstitutes(argv); ok {
			found = true
			continue
		}
		// Claude Code 2.1.340: accept edits asks before every mv.
		if !fileCommands[argv[0]] || argv[0] == "mv" {
			if readOnlySegment(argv) {
				continue
			}
			return false
		}
		option := func(a string) bool { return strings.HasPrefix(a, "-") && a != "-" }
		if argv[0] == "cp" && anyArg(argv[1:], option) ||
			argv[0] == "touch" && anyArg(argv[1:], func(a string) bool { return a != "--" && option(a) }) {
			return false
		}
		operands := len(positional(argv[1:]))
		for i, a := range argv {
			if a == "--" {
				operands += len(argv) - i - 1
				break
			}
		}
		if operands == 0 {
			return false
		}
		found = true
	}
	if !found {
		return false
	}
	dirs := workingDirs(q)
	real := realDirs(dirs)
	for _, sp := range shellPaths(q.Resource, q.Home, shellCwd(q)) {
		outside := sp.outsideOf(dirs, real)
		if outside && !sp.covered(rs, q) {
			return false
		}
		if !sp.Write {
			continue
		}
		if sp.Glob || sp.Unsettled || strings.ContainsAny(sp.Path, "{}") || !outside && (climbs(sp.Given) || oneOf(sp.Path, dirs...)) {
			return false
		}
		if (ProtectedPath(sp.Path) != "" || ProtectedPath(sp.Real) != "" && !sp.LinkItself) && (sp.Edits || !readableConfig(sp.Real)) {
			return false
		}
		if sp.LinkItself && ProtectedPath(sp.Real) != "" {
			return false
		}
	}
	return true
}

// sedSubstitution is the one sed expression accept edits takes: a single
// substitution with "/" as its delimiter and no flag but g.
var sedSubstitution = regexp.MustCompile(`^s/(?:[^/\\\n;]|\\.)*/(?:[^/\\\n]|\\.)*/g?$`)

// sedSubstitutes reads argv as the in-place sed command Claude Code 2.1.351
// accepts in acceptEdits mode (live): `sed -i|--in-place [-E|-r]
// s/<pattern>/<replacement>/[g] <file>...`, returning the files. With
// -e, -n, a backup suffix (-i.bak), another delimiter, another command
// (2d), several commands or the w, e or p flag Claude Code asks ("sed
// command requires approval (contains potentially dangerous
// operations)").
func sedSubstitutes(argv []string) ([]string, bool) {
	if len(argv) < 4 || argv[0] != "sed" {
		return nil, false
	}
	i, inPlace := 1, false
	for ; i < len(argv) && strings.HasPrefix(argv[i], "-"); i++ {
		switch argv[i] {
		case "-i", "--in-place":
			inPlace = true
		case "-E", "-r", "--regexp-extended":
		default:
			return nil, false
		}
	}
	if !inPlace || i >= len(argv)-1 || !sedSubstitution.MatchString(argv[i]) {
		return nil, false
	}
	files := argv[i+1:]
	for _, f := range files {
		if strings.HasPrefix(f, "-") {
			return nil, false
		}
	}
	return files, true
}

// CriticalRemoval reports whether cmd removes (rm, rmdir) a critical
// path: the filesystem root, a home directory, the workspace root or one
// of its ancestors, or a bare wildcard over one of them. It returns the
// offending argument. The check is best effort over what can be parsed.
func CriticalRemoval(cmd, root, home string) string {
	arg, _ := criticalRemoval(cmd, root, "", home)
	return arg
}

// The kinds of critical removal, each with Claude Code's text.
const (
	// removalWorkDir: the working directory, the start directory (the
	// workspace root) or one of their parents (Claude Code 2.1.348).
	removalWorkDir = "workdir"
	// removalDrive: the whole disk or a file or folder at its top level.
	removalDrive = "drive"
	// removalHome: the home folder, when it holds neither directory.
	removalHome = "home"
)

// criticalRemoval is CriticalRemoval with the shell's working directory
// (cwd, "" = root) and the kind of the target.
func criticalRemoval(cmd, root, cwd, home string) (arg, kind string) {
	r := findRemoval(cmd, root, cwd, home)
	return r.arg, r.kind
}

// removal is a removal that always asks.
type removal struct {
	prog string // rm or rmdir
	arg  string // the operand as written
	kind string
	// abs is the operand made absolute: "~" and $HOME are the home
	// folder, a relative path starts at the folder it is worked out
	// from; a trailing wildcard stays.
	abs string
	// unfollowed: a relative cd stands before a path that climbs, so
	// where it leads is not known. everything: it climbs and ends in /*.
	unfollowed, everything bool
}

// findRemoval finds the first critical removal of cmd (kind "" for none).
func findRemoval(cmd, root, cwd, home string) removal {
	// A command that cannot be read to its end comes first: nothing
	// below can be trusted about it.
	unArg, unKind := uncheckedRemoval(cmd)
	if unKind == removalUnread || unKind == removalUnreadRm {
		return removal{prog: "rm", arg: unArg, kind: unKind}
	}
	root = filepath.Clean(root)
	if cwd != "" {
		cwd = filepath.Clean(cwd)
	}
	dirs := []string{root, cwd}
	segs := removalSegments(cmd, 0)
	for i, seg := range append(segs[:len(segs):len(segs)], substitutedCommands(cmd)...) {
		argv := stripWrappers(seg)
		for len(argv) > 1 && oneOf(argv[0], "sudo", "doas") {
			argv = stripWrappers(removalCommand(argv[1:]))
		}
		if len(argv) < 2 || !oneOf(argv[0], "rm", "rmdir") {
			continue
		}
		before := segs[:min(i, len(segs))]
		base := removalBase(before, root, cwd, home)
		flags := true
		for _, a := range argv[1:] {
			if flags && a == "--" {
				flags = false
				continue
			}
			if flags && strings.HasPrefix(a, "-") {
				continue
			}
			if k := criticalTarget(a, home, dirs, base); k != "" {
				r := removal{prog: argv[0], arg: a, kind: k}
				if climbs := strings.HasPrefix(path.Clean(a), "../") || path.Clean(a) == ".."; climbs {
					last := a[strings.LastIndexByte(a, '/')+1:]
					r.unfollowed = movesUnfollowed(before)
					r.everything = last == "*" || last == ".*"
				}
				r.abs = absOperand(a, base, home)
				return r
			}
		}
	}
	if unKind != "" {
		return removal{prog: "rm", arg: unArg, kind: unKind}
	}
	return removal{}
}

// absOperand is the operand of a removal made absolute (removal.abs).
func absOperand(arg, base, home string) string {
	t := arg
	for _, v := range []struct{ name, dir string }{{"$PWD", base}, {"${PWD}", base}, {"~", home}, {"$HOME", home}, {"${HOME}", home}} {
		if rest, ok := strings.CutPrefix(t, v.name); ok && v.dir != "" && (rest == "" || rest[0] == '/') {
			t = strings.TrimSuffix(v.dir, "/") + rest
			break
		}
	}
	relative := !strings.HasPrefix(t, "/")
	if relative {
		t = strings.TrimSuffix(base, "/") + "/" + t
	}
	abs := path.Clean(filepath.ToSlash(t))
	if strings.HasSuffix(t, "/") && abs != "/" && !relative {
		abs += "/"
	}
	return abs
}

// RemovalWarning is the warning line of the prompt that confirms a
// critical removal, as Claude Code 2.1.353 and 2.1.358 word it (live, the
// decision_reason of can_use_tool, 2026-12-20 and 2026-12-30):
//
//	Dangerous rm operation on critical path: /home/u/
//	Dangerous rmdir operation on critical path: /
//	Dangerous rm operation on working directory or its ancestor: /work/proj/*
//	Dangerous rm operation on statically-unresolvable target: /work/x/*
//	Dangerous rm operation on '..': sxh can't follow the directory changes …
//
// "" when cmd removes no critical path.
func RemovalWarning(cmd, root, cwd, home string) string {
	r := findRemoval(cmd, root, cwd, home)
	head := "Dangerous " + r.prog + " operation on "
	switch {
	case r.kind == "":
		return ""
	case r.kind == removalSubst:
		return removalSubstWarning
	case r.kind == removalUnread:
		return removalUnreadWarning
	case r.kind == removalUnreadRm:
		return removalUnreadRmWarn
	case r.unfollowed:
		return head + "'" + r.arg + "': sxh can't follow the directory changes in this command, so it can't tell what that would remove"
	case r.everything:
		return head + "statically-unresolvable target: " + r.abs
	case r.kind == removalWorkDir:
		return head + "working directory or its ancestor: " + r.abs
	}
	return head + "critical path: " + r.abs
}

// text is Claude Code 2.1.358's refusal of the removal (live, -p,
// 2026-12-30).
func (r removal) text() string {
	const approval = " This requires explicit approval and cannot be auto-allowed by permission rules."
	head := "Dangerous " + r.prog + " operation detected: '"
	switch {
	case r.kind == "":
		return ""
	case r.kind == removalSubst:
		return removalSubstText
	case r.kind == removalUnread:
		return removalUnreadText
	case r.kind == removalUnreadRm:
		return removalUnreadRmText
	case r.unfollowed:
		return head + r.arg + "'\n\nsxh can't follow the directory changes in this command, so it can't tell what that target would remove." + approval +
			"\n\nTo let the check see what would be removed, name the folder's whole path in the " + r.prog + " command, keep any wildcard, and leave out the cd."
	case r.everything:
		return head + r.abs + "'\n\nThis command's removal target cannot be statically resolved to a directory." + approval
	case r.kind == removalWorkDir:
		return head + r.abs + "'\n\nThis command would remove a workspace directory (the working directory, an additional working directory, or one of their parent directories)." + approval
	}
	return head + r.abs + "'\n\nThis command would remove a critical system directory." + approval
}

// above reports whether dir is p or one of p's parents.
func above(dir, p string) bool {
	if dir == "" || p == "" || dir == "." || p == "." {
		return false
	}
	return dir == p || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// criticalTarget is the kind of critical path an operand of rm or rmdir
// names. dirs are the working directories, base the directory a path that
// climbs is worked out from ("": not known).
func criticalTarget(arg, home string, dirs []string, base string) string {
	for _, pwd := range []string{"$PWD/", "${PWD}/"} {
		if rest, ok := strings.CutPrefix(arg, pwd); ok {
			arg = "./" + rest // $PWD/../x climbs as ../x does
		}
	}
	// A trailing wildcard over a directory is the directory itself.
	t := arg
	for strings.HasSuffix(t, "/*") || strings.HasSuffix(t, "/.*") {
		t = t[:strings.LastIndexByte(t, '/')]
		if t == "" {
			t = "/"
		}
	}
	switch t {
	case "/":
		return removalDrive
	case "*", ".*", ".", "..", "$PWD", "${PWD}":
		return removalWorkDir
	case "~", "$HOME", "${HOME}":
		t = home
		if t == "" {
			return removalHome
		}
	}
	if strings.HasPrefix(t, "~/") || strings.HasPrefix(t, "$HOME/") || strings.HasPrefix(t, "${HOME}/") {
		if home == "" {
			return ""
		}
		t = filepath.Join(home, t[strings.IndexByte(t, '/')+1:])
	}
	clean := path.Clean(filepath.ToSlash(t))
	if clean == "." || clean == ".." {
		return removalWorkDir // the working directory or above it
	}
	if strings.HasPrefix(clean, "../") {
		return climbingTarget(arg, home, dirs, base)
	}
	if !filepath.IsAbs(clean) {
		return ""
	}
	cands := []string{clean}
	if strings.HasSuffix(arg, "/") && clean != "/" {
		// With a trailing slash rm goes through a link to the folder it
		// leads to; without one it removes the link alone.
		if real := resolveLinks(clean); real != clean {
			cands = append(cands, real)
		}
	}
	for _, c := range cands {
		if k := criticalFolder(c, home, dirs); k != "" {
			return k
		}
	}
	return ""
}

// recursiveRemoval reports whether a command line runs rm on a tree
// (-r, -R, --recursive).
func recursiveRemoval(cmd string) bool {
	for _, seg := range parseShell(cmd).Segments {
		argv := stripWrappers(seg)
		if len(argv) == 0 || argv[0] != "rm" {
			continue
		}
		if anyArg(argv[1:], func(a string) bool { return shortFlag(a, 'r') || shortFlag(a, 'R') || a == "--recursive" }) {
			return true
		}
	}
	return false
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
