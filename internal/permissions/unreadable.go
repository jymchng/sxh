package permissions

import (
	"path"
	"strings"
)

// What a command line leaves open at its end (Claude Code 2.1.358, live,
// 2026-12-29: runs of one command a step under -p, with and without an
// allow rule for Bash, in the default, acceptEdits and dontAsk modes, and
// through can_use_tool).
const (
	// faultNone: every quote and substitution is closed.
	faultNone = iota
	// faultSingle: the line ends inside '…'. Claude Code runs it (the
	// shell refuses it); sxh asks, as it did before.
	faultSingle
	// faultParse: the line ends inside "…" or `…`, or with a lone
	// backslash. Claude Code asks with "Parse error" unless a rule
	// allows the whole tool.
	faultParse
	// faultSubst: the line ends inside $(…), ${…} or $((…)). Claude Code
	// asks whatever the rules say: it cannot tell what the shell will
	// read.
	faultSubst
)

// ParseErrorText is the reason of the question about a command of
// faultParse, in Claude Code's words.
const ParseErrorText = "Parse error"

// Claude Code's texts for the commands it cannot read or whose removal
// it cannot check (the result under -p, and the decision_reason of
// can_use_tool).
const (
	removalSubstText     = "Dangerous rm operation detected: the target is the output of a command substitution (`$(...)` or backticks) and cannot be checked before the command runs. This requires explicit approval and cannot be auto-allowed by permission rules.\n\nRun the substitution on its own first, then remove the literal paths it prints."
	removalSubstWarning  = "Dangerous rm operation on statically-unresolvable target: command substitution output"
	removalUnreadText    = "sxh can't be sure it read this command the way the shell will, so it can't rule out a dangerous removal. This requires explicit approval. A command that deletes nothing can be sent again in plain syntax that bash and zsh both read, and that is not a workaround. A command that deletes anything, by rm or any other means, needs the user: do not send that part again."
	removalUnreadWarning = "sxh can't be sure it read this command the way the shell will, so it can't rule out a dangerous removal. Read the command, and don't go ahead if you can't tell what it does."
	removalUnreadRmText  = "This command could not be checked for dangerous rm operations: the shell may read it differently than it was parsed. This requires explicit approval."
	removalUnreadRmWarn  = "Dangerous rm operation not ruled out — the shell may read this command differently than it was parsed"
)

// The kinds of removal that cannot be checked (beside removalWorkDir,
// removalDrive and removalHome in shell.go).
const (
	// removalSubst: rm with a recursive option whose target is the
	// output of a command substitution.
	removalSubst = "substitution"
	// removalUnread: a command that ends inside $(…), ${…} or $((…)).
	removalUnread = "unread"
	// removalUnreadRm: such a command that has an rm.
	removalUnreadRm = "unread-rm"
)

// scanWord is one word of a command as written.
type scanWord struct {
	// val is the word without its quotes; substitutions stay as written.
	val string
	// whole: the word is nothing but command substitutions ($(…), `…`,
	// or a ${…} that has one), quoted or not.
	whole bool
	// inQuotes: a command substitution stands inside "…" in the word.
	inQuotes bool
}

// shellScan reads a command line for what it leaves open and for the
// words of its commands, those inside substitutions included. It is a
// second, small reader beside parseShell: that one splits a
// substitution at its spaces, and gives up where this one has to say
// what is open.
type shellScan struct {
	s     string
	i     int
	fault int
	// nest counts the open $(…) and ${…} around the place being read.
	nest int
	cmds [][]scanWord
}

// scanShell reads cmd.
func scanShell(cmd string) *shellScan {
	sc := &shellScan{s: cmd}
	sc.commands(false)
	return sc
}

// shellFault is what cmd leaves open at its end.
func shellFault(cmd string) int { return scanShell(cmd).fault }

func (sc *shellScan) fail(kind int) {
	if sc.nest > 0 {
		kind = faultSubst
	}
	if kind > sc.fault {
		sc.fault = kind
	}
}

// word under construction.
type wordBuild struct {
	val          strings.Builder
	started      bool
	subst, other bool
	// quoted: a substitution was read inside "…".
	quoted bool
}

func (w *wordBuild) lit(s string) {
	w.started = true
	if s != "" {
		w.other = true
		w.val.WriteString(s)
	}
}

func (w *wordBuild) sub(s string) {
	w.started, w.subst = true, true
	w.val.WriteString(s)
}

// commands reads commands up to the end of the text or, inside $(…), up
// to the parenthesis that closes it; it reports whether that one was
// found.
func (sc *shellScan) commands(inSubst bool) bool {
	var (
		words []scanWord
		w     wordBuild
		docs  []struct {
			delim string
			tabs  bool
		}
		depth int
	)
	endWord := func() {
		if w.started {
			words = append(words, scanWord{val: w.val.String(), whole: w.subst && !w.other, inQuotes: w.quoted})
		}
		w = wordBuild{}
	}
	endCmd := func() {
		endWord()
		if len(words) > 0 {
			sc.cmds = append(sc.cmds, words)
		}
		words = nil
	}
	defer endCmd()
	s := sc.s
	for sc.i < len(s) {
		c := s[sc.i]
		switch c {
		case '\\':
			switch {
			case sc.i+1 >= len(s):
				sc.fail(faultParse)
				sc.i++
			case s[sc.i+1] == '\n':
				sc.i += 2
			default:
				w.lit(s[sc.i+1 : sc.i+2])
				sc.i += 2
			}
		case '\'':
			j := strings.IndexByte(s[sc.i+1:], '\'')
			if j < 0 {
				sc.fail(faultSingle)
				w.lit(s[sc.i+1:])
				sc.i = len(s)
				break
			}
			w.started = true
			w.lit(s[sc.i+1 : sc.i+1+j])
			sc.i += j + 2
		case '"':
			sc.i++
			sc.double(&w)
		case '`':
			sc.backtick(&w)
		case '$':
			sc.dollar(&w, false)
		case ' ', '\t', '\r':
			endWord()
			sc.i++
		case '\n':
			endCmd()
			sc.i++
			// The here-documents opened on this line: their lines are
			// not commands.
			for _, d := range docs {
				from, found := sc.i, false
				for !found && sc.i < len(s) {
					end := strings.IndexByte(s[sc.i:], '\n')
					line := s[sc.i:]
					if end >= 0 {
						line = s[sc.i : sc.i+end]
						sc.i += end + 1
					} else {
						sc.i = len(s)
					}
					if d.tabs {
						line = strings.TrimLeft(line, "\t")
					}
					found = line == d.delim
				}
				if !found {
					// Its end is missing, or it was no here-document
					// (`((x<<2))`): the lines are read as commands, so
					// that none of them goes unseen.
					sc.i = from
					break
				}
			}
			docs = nil
		case ';', '|':
			endCmd()
			sc.i++
		case '&':
			if (sc.i > 0 && s[sc.i-1] == '>') || (sc.i+1 < len(s) && s[sc.i+1] == '>') {
				w.lit("&") // >&2, &>file
				sc.i++
				break
			}
			endCmd()
			sc.i++
		case '(':
			endCmd()
			depth++
			sc.i++
		case ')':
			if inSubst && depth == 0 {
				sc.i++
				return true
			}
			endCmd()
			depth--
			sc.i++
		case '<':
			if strings.HasPrefix(s[sc.i:], "<<<") {
				endWord()
				sc.i += 3
				break
			}
			if !strings.HasPrefix(s[sc.i:], "<<") {
				endWord()
				sc.i++
				break
			}
			endWord()
			sc.i += 2
			tabs := false
			if sc.i < len(s) && s[sc.i] == '-' {
				tabs = true
				sc.i++
			}
			for sc.i < len(s) && (s[sc.i] == ' ' || s[sc.i] == '\t') {
				sc.i++
			}
			var delim strings.Builder
		name:
			for sc.i < len(s) {
				switch d := s[sc.i]; d {
				case ' ', '\t', '\n', ';', '|', '&', ')', '(', '<', '>':
					break name
				case '\'', '"':
					j := strings.IndexByte(s[sc.i+1:], d)
					if j < 0 {
						delim.WriteString(s[sc.i+1:])
						sc.i = len(s)
						break name
					}
					delim.WriteString(s[sc.i+1 : sc.i+1+j])
					sc.i += j + 2
				case '\\':
					if sc.i+1 < len(s) {
						delim.WriteByte(s[sc.i+1])
					}
					sc.i += 2
				default:
					delim.WriteByte(d)
					sc.i++
				}
			}
			if sc.i > len(s) {
				sc.i = len(s)
			}
			if delim.Len() > 0 {
				docs = append(docs, struct {
					delim string
					tabs  bool
				}{delim.String(), tabs})
			}
		case '>':
			endWord()
			sc.i++
		case '#':
			if w.started {
				w.lit("#")
				sc.i++
				break
			}
			// A comment, to the end of the line.
			j := strings.IndexByte(s[sc.i:], '\n')
			if j < 0 {
				sc.i = len(s)
			} else {
				sc.i += j
			}
		default:
			w.lit(s[sc.i : sc.i+1])
			sc.i++
		}
	}
	return false
}

// double reads the inside of "…", after its opening quote.
func (sc *shellScan) double(w *wordBuild) {
	w.started = true
	s := sc.s
	for sc.i < len(s) {
		switch c := s[sc.i]; c {
		case '"':
			sc.i++
			return
		case '\\':
			if sc.i+1 >= len(s) {
				sc.i++
				continue
			}
			w.lit(s[sc.i+1 : sc.i+2])
			sc.i += 2
		case '`':
			sc.backtick(w)
			w.quoted = true
		case '$':
			before := w.subst
			w.subst = false
			sc.dollar(w, true)
			w.quoted = w.quoted || w.subst
			w.subst = w.subst || before
		default:
			w.lit(s[sc.i : sc.i+1])
			sc.i++
		}
	}
	sc.fail(faultParse)
}

// backtick reads `…`, at its opening backtick. Its commands are read
// too; what they leave open is the shell's to refuse.
func (sc *shellScan) backtick(w *wordBuild) {
	s := sc.s
	start := sc.i
	j := sc.i + 1
	for j < len(s) && s[j] != '`' {
		if s[j] == '\\' {
			j++
		}
		j++
	}
	if j >= len(s) {
		sc.fail(faultParse)
		w.sub(s[start:])
		sc.i = len(s)
		return
	}
	inner := scanShell(s[start+1 : j])
	sc.cmds = append(sc.cmds, inner.cmds...)
	w.sub(s[start : j+1])
	sc.i = j + 1
}

// dollar reads what a $ starts: $((…)), $(…), ${…}, $'…' or a plain
// variable.
func (sc *shellScan) dollar(w *wordBuild, quoted bool) {
	s := sc.s
	start := sc.i
	rest := s[sc.i:]
	switch {
	case strings.HasPrefix(rest, "$(("):
		sc.i += 3
		for depth := 2; sc.i < len(s); sc.i++ {
			switch s[sc.i] {
			case '(':
				depth++
			case ')':
				depth--
			}
			if depth == 0 {
				sc.i++
				w.lit(s[start:sc.i])
				return
			}
		}
		sc.nest++
		sc.fail(faultSubst)
		sc.nest--
		w.lit(s[start:])
	case strings.HasPrefix(rest, "$("):
		sc.i += 2
		sc.nest++
		closed := sc.commands(true)
		if !closed {
			sc.fail(faultSubst)
		}
		sc.nest--
		w.sub(s[start:sc.i])
	case strings.HasPrefix(rest, "${"):
		sc.i += 2
		sc.nest++
		var in wordBuild
		closed := false
	brace:
		for sc.i < len(s) {
			switch c := s[sc.i]; c {
			case '}':
				sc.i++
				closed = true
				break brace
			case '\\':
				sc.i += 2
			case '"':
				sc.i++
				sc.double(&in)
			case '\'':
				if quoted {
					sc.i++
					continue
				}
				j := strings.IndexByte(s[sc.i+1:], '\'')
				if j < 0 {
					sc.i = len(s)
					continue
				}
				sc.i += j + 2
			case '`':
				sc.backtick(&in)
			case '$':
				sc.dollar(&in, quoted)
			default:
				sc.i++
			}
		}
		if sc.i > len(s) {
			sc.i = len(s)
		}
		if !closed {
			sc.fail(faultSubst)
		}
		sc.nest--
		if in.subst {
			w.sub(s[start:sc.i])
		} else {
			w.lit(s[start:sc.i])
		}
	case strings.HasPrefix(rest, "$'") && !quoted:
		j := sc.i + 2
		for j < len(s) && s[j] != '\'' {
			if s[j] == '\\' {
				j++
			}
			j++
		}
		if j >= len(s) {
			sc.fail(faultSingle)
			w.lit(s[start:])
			sc.i = len(s)
			return
		}
		w.started = true
		w.lit(s[start+2 : j])
		sc.i = j + 1
	default:
		w.lit("$")
		sc.i++
	}
}

// The words that come before a command's own name.
var (
	scanLead = map[string]bool{"{": true, "!": true, "if": true, "then": true, "else": true, "elif": true,
		"do": true, "while": true, "until": true, "time": true}
	scanWrap = map[string]bool{"sudo": true, "doas": true, "env": true, "command": true, "builtin": true,
		"exec": true, "nohup": true, "nice": true, "ionice": true, "timeout": true, "stdbuf": true, "setsid": true, "xargs": true}
	scanShells = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true}
)

// ownWords is a command without the words before its name: keywords,
// assignments, and the programs that run another (sudo, env, timeout
// 5, …) with their options.
func ownWords(words []scanWord) []scanWord {
	for len(words) > 0 {
		v := words[0].val
		switch {
		case scanLead[v], envAssignRe.MatchString(v) && !words[0].whole:
			words = words[1:]
		case scanWrap[path.Base(v)]:
			words = words[1:]
			for len(words) > 0 {
				n := words[0].val
				if strings.HasPrefix(n, "-") || envAssignRe.MatchString(n) || (n != "" && n[0] >= '0' && n[0] <= '9') {
					words = words[1:]
					continue
				}
				break
			}
		default:
			return words
		}
	}
	return words
}

// removals reports what the scanned commands have of rm: any rm at all,
// and an rm with a recursive option whose target is a command
// substitution (its word in subst). Claude Code 2.1.358 (live): `rm -rf
// $(echo x)`, -r, -R, --recursive, -rv, `-v -r`, backticks, the target
// in double quotes, `${X:-$(echo x)}`, after `--`, with other targets
// beside it, behind sudo, env, command, a backslash or a path, in a
// subshell, in `bash -c '…'`, after cd, in an if. Not: rm without a
// recursive option (-f, -d, -i, none), rmdir, unlink, mv, a
// substitution that is part of a path (`sub/$(echo x)`, `$(echo x)/sub`,
// `x$(echo y)`), a variable, a wildcard, find -delete, xargs rm.
func (sc *shellScan) removals() (hasRm bool, subst string) {
	for _, cmd := range sc.cmds {
		words := ownWords(cmd)
		if len(words) == 0 {
			continue
		}
		name := path.Base(words[0].val)
		switch {
		case scanShells[name]:
			for i := 1; i+1 < len(words); i++ {
				if v := words[i].val; strings.HasPrefix(v, "-") && !strings.HasPrefix(v, "--") && strings.HasSuffix(v, "c") {
					a, s := scanShell(words[i+1].val).removals()
					hasRm = hasRm || a
					if subst == "" {
						subst = s
					}
					break
				}
			}
		case name == "eval":
			var rest []string
			for _, w := range words[1:] {
				rest = append(rest, w.val)
			}
			a, s := scanShell(strings.Join(rest, " ")).removals()
			hasRm = hasRm || a
			if subst == "" {
				subst = s
			}
		case name == "rm":
			hasRm = true
			recursive, flags, target := false, true, ""
			for _, w := range words[1:] {
				switch {
				case flags && w.val == "--":
					flags = false
				case flags && w.val == "--recursive":
					recursive = true
				case flags && strings.HasPrefix(w.val, "-") && !strings.HasPrefix(w.val, "--") && !w.whole:
					if strings.ContainsAny(w.val, "rR") {
						recursive = true
					}
				case w.whole && target == "":
					target = w.val
				}
			}
			if recursive && target != "" && subst == "" {
				subst = target
			}
		}
	}
	return hasRm, subst
}

// withoutUnreadable turns the checks of this file off. Tests alone set
// it, to compare a verdict with the one before these checks: none may
// be more permissive with them.
var withoutUnreadable bool

// uncheckedRemoval is the kind of removal of cmd that cannot be checked
// ("" for none) and the word it is about.
func uncheckedRemoval(cmd string) (arg, kind string) {
	if withoutUnreadable || !strings.ContainsAny(cmd, "$`") {
		return "", "" // nothing is substituted
	}
	sc := scanShell(cmd)
	hasRm, subst := sc.removals()
	switch {
	case sc.fault == faultSubst && hasRm:
		return cmd, removalUnreadRm
	case sc.fault == faultSubst:
		return cmd, removalUnread
	case subst != "":
		return subst, removalSubst
	}
	return "", ""
}

// parseError reports a command Claude Code asks about with "Parse
// error": it ends inside "…" or `…`, or with a lone backslash.
func parseError(cmd string) bool {
	if withoutUnreadable || !strings.ContainsAny(cmd, "\"`\\") {
		return false
	}
	return shellFault(cmd) == faultParse
}

// The actions of find that run commands or write files: a rule on find
// does not cover them, only a rule on the whole tool does (Claude Code
// 2.1.358, live: Bash(find:*), and a rule naming the command whole,
// under -p in the default and acceptEdits modes).
var findActions = map[string]bool{"-delete": true, "-exec": true, "-execdir": true, "-ok": true, "-okdir": true,
	"-fprint": true, "-fprint0": true, "-fprintf": true, "-fls": true}

// findAction is the first such action of a find in cmd ("" for none).
func findAction(cmd string) string {
	if withoutUnreadable || !strings.Contains(cmd, "find") {
		return ""
	}
	for _, c := range scanShell(cmd).cmds {
		words := ownWords(c)
		if len(words) == 0 || path.Base(words[0].val) != "find" {
			continue
		}
		for _, w := range words[1:] {
			if findActions[w.val] {
				return w.val
			}
		}
	}
	return ""
}

// findActionText is Claude Code's question about it.
func findActionText(action string) string {
	return "find with '" + action + "' can run commands or change or delete files, so a general rule for find doesn't cover it"
}

// Claude Code's words for a command with a command substitution that no
// rule on the whole tool allows (2.1.358 -p, live, 2026-12-29).
const (
	nestedReason = "A nested command in this command can't be checked before it runs"
	// targetSuffix follows the command's name (rm, mkdir, cp, …).
	targetSuffix = " target contains command-substitution or untracked-variable output — the path is runtime-determined and cannot be validated"
	// redirectSubstReason: `echo x > "dir/$(echo x)"`.
	redirectSubstReason = "A file named by a variable or nested command can't be checked before it runs"
)

// targetCommands are the commands whose targets Claude Code names so.
// Seen: rm, mkdir, cp. touch and mv with a target that is nothing but
// the substitution get the sentence about quoted text.
var targetCommands = map[string]bool{"rm": true, "rmdir": true, "mkdir": true, "cp": true, "mv": true, "touch": true}

// substitutionReason is what Claude Code's print mode says of a command
// with a command substitution ("" when cmd has none it names):
//
//   - outside quotes (`echo $(date)`, `rm sub/$(echo x)`, backticks):
//     nestedReason;
//   - inside the double quotes of a redirection's target:
//     redirectSubstReason;
//   - inside double quotes, as part of a target of rm, mkdir, cp, …
//     (`rm -rf "sub/$(echo x)"`): the sentence about the target;
//   - inside double quotes otherwise (`echo "$(date)"`, `rm "$(echo
//     x)"`): quotedReason, from uncheckedTextReason.
func substitutionReason(cmd string) string {
	if !strings.ContainsAny(cmd, "$`") {
		return ""
	}
	// Outside quotes.
	quote := byte(0)
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch {
		case c == '\\' && quote != '\'':
			i++
		case quote != 0:
			if c == quote {
				quote = 0
			}
		case c == '\'' || c == '"':
			quote = c
		case c == '`', c == '$' && strings.HasPrefix(cmd[i:], "$(") && !strings.HasPrefix(cmd[i:], "$(("):
			return nestedReason
		}
	}
	for _, r := range parseShell(cmd).Redirects {
		if strings.Contains(r, "$(") || strings.Contains(r, "`") {
			return redirectSubstReason
		}
	}
	for _, c := range scanShell(cmd).cmds {
		words := ownWords(c)
		if len(words) == 0 {
			continue
		}
		name := path.Base(words[0].val)
		if !targetCommands[name] {
			continue
		}
		for _, w := range words[1:] {
			if w.inQuotes && !w.whole {
				return name + targetSuffix
			}
		}
	}
	return ""
}

// uncheckedFloor reports a shell command whose floor is a removal that
// cannot be checked (not the removal of a critical path).
func uncheckedFloor(q Query) bool {
	if !isShellTool(q.Effects) {
		return false
	}
	_, kind := criticalRemoval(q.Resource, q.WorkspaceRoot, q.Cwd, q.Home)
	return kind == removalSubst || kind == removalUnread || kind == removalUnreadRm
}
