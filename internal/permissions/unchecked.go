package permissions

import (
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Why a shell command cannot be checked before it runs, as Claude Code
// 2.1.358 says it in its prompt and tells the model under -p (live,
// 2026-12-31, about 500 commands: gen-oddscreen.py scrperm3 to scrperm5,
// prnreason, prnsecond, prnthird; docs/cc-parity/captures/cc-2.1.358/
// permission-prompts). It gives one reason, in this order:
//
//  1. an unusual or invisible space, a word that starts with "=";
//  2. the first construct, from left to right, that it cannot read: a
//     variable, a substitution, a here-document, a function, …;
//  3. a command that runs other commands (eval, source, setsid, …), and
//     the options and texts of find, awk and jq that do;
//  4. a target made of a substitution's output;
//  5. a group in parentheses;
//  6. a change of directory beside git;
//  7. a path that its text alone does not tell (~user, $ in quotes, "..",
//     a wildcard that is written to).
//
// No rule is offered for the first six (a rule on the command for the
// fourth); a path keeps its own answers.
type unchecked struct {
	// text is the reason; ask the prompt's words where they differ.
	text, ask string
	// ruled: the prompt still offers to remember something.
	ruled bool
	// command is the command a rule is offered for.
	command string
}

const (
	suffixUnchecked = " in this command can't be checked before it runs"

	spaceReason       = "This command has an unusual or invisible space, which can hide what it does"
	equalsReason      = "Contains zsh =cmd equals expansion"
	heredocReason     = "A here-document with an unquoted end marker can run commands of its own"
	heredocTailReason = "Text after the heredoc start on the same line cannot be statically analyzed"
	quotedHashReason  = "A line starting with # inside quotes can hide which files this command uses"
	plainReason       = "This command can't be checked before it runs"
	procReason        = "Accesses /proc/*/environ which may expose secrets"
	cdGitReason       = "This command changes directory before running a version-control command, which can pick up untrusted hooks or repository configuration from the target directory. Approve only if you trust it."
	tildeUserReason   = "Tilde expansion variants (~user, ~+, ~-) in paths require manual approval"
	pathReason        = "A path in this command can't be checked before it runs"
	findGlobReason    = "A wildcard outside quotes could make find run commands or delete files"
	awkGlobReason     = "A wildcard outside quotes could change what awk runs"
	jqFlagsReason     = "jq command contains dangerous flags that could execute code or read arbitrary files"
)

// The commands that run others (reason: "'eval' can run other commands,
// …"), the programs that start one, and zsh's builtins.
var (
	runsOthers = wordSet("eval source . exec coproc let mapfile readarray hash bind complete alias trap enable nocorrect")
	startsOne  = wordSet("setsid flock watch ionice chrt taskset strace ltrace unshare nsenter script")
	zshOnly    = wordSet("shopt setopt unsetopt vared zcompile zmodload zparseopts zregexparse zselect zsocket zstat zstyle ztcp zftp zcurses zpty zsystem zformat zgetattr autoload disable emulate functions getln strftime sysopen sysread syswrite sysseek syserror zf_rm zf_mv zf_ln zf_chmod zf_mkdir zf_rmdir zf_chown")
)

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// unusualSpace reports the characters of spaceReason. The other
// invisible ones (U+200C, U+200D, U+2060, the marks of direction) are
// shown and nothing more.
func unusualSpace(r rune) bool {
	switch {
	case r >= 0x2000 && r <= 0x200b:
		return true
	case r == 0xa0, r == 0x1680, r == 0x2028, r == 0x2029, r == 0x202f, r == 0x205f, r == 0x3000, r == 0xfeff:
		return true
	}
	return false
}

// readWord is one word of a command.
type readWord struct {
	// val is the word without quotes; a substitution in it stays as
	// written.
	val string
	// quoted: some of it stands in quotes or after a backslash.
	quoted bool
	// output: it holds the output of a substitution or arithmetic.
	output bool
	// glob: an unquoted wildcard; hash: a quoted line that starts with #.
	glob, hash bool
	// doc: a `"$(cat <<'EOF' … EOF)"` is in it, as docWord.
	doc bool
}

// docWord and outputWord stand for the text of a here-document and for a
// command's output in the commands a rule is held against.
const (
	docWord    = "__TEXT__"
	outputWord = "__OUTPUT__"
)

// readCommand is one simple command: its assignments, words and the
// files it writes to.
type readCommand struct {
	words, outs []readWord
	assigns     int
	// from and to are its place in the text.
	from, to int
	// inner: it stands in a substitution.
	inner bool
}

// shellReader reads a command line up to the first construct that
// cannot be checked.
type shellReader struct {
	rs    []rune
	i     int
	known map[string]bool
	why   string
	cmds  []readCommand
	// group: there is a (…); control: an if, for, while or until.
	group, control bool
	depth          int
	// tick: the text of a `…`, which ends at the next backquote.
	tick bool
}

func (r *shellReader) stop(why string) {
	if r.why == "" {
		r.why = why
	}
}

func (r *shellReader) at(s string) bool {
	return strings.HasPrefix(string(r.rs[r.i:min(len(r.rs), r.i+len(s))]), s)
}

func (r *shellReader) peek(n int) rune {
	if r.i+n < len(r.rs) {
		return r.rs[r.i+n]
	}
	return 0
}

func readShell(cmd string) *shellReader {
	r := &shellReader{rs: []rune(cmd)}
	var tilde string
	if r.known, tilde = knownVariables(cmd); tilde != "" {
		r.stop(tilde)
		return r
	}
	r.list(0)
	return r
}

var (
	nameRE     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)
	assignRE   = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\+?=`)
	elementRE  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*\[[^]]*\]\+?=`)
	hashLineRE = regexp.MustCompile(`\n[ \t]*#`)
	literalRE  = regexp.MustCompile(`[^A-Za-z0-9_]`)
	// The text of a [[ … ]] that names files and plain words: no
	// arithmetic, no subscript (the shell runs a $(…) in one).
	plainTestRE = regexp.MustCompile(`^(?:\s|-[a-uw-z]\s|[A-Za-z0-9_./="'!&|~]|-[A-Za-z0-9_.])*\]\]$`)
	fdNameRE    = regexp.MustCompile(`^\{[A-Za-z_][A-Za-z0-9_]*\}$`)
	arithVarRE  = regexp.MustCompile(`\$\[|\$?[A-Za-z_][A-Za-z0-9_]*`)
)

// list reads commands up to end (0: the end of the text), which it
// passes over.
func (r *shellReader) list(end rune) {
	var (
		c      = readCommand{from: r.i, inner: end != 0}
		heads  []string // the open if, for, while and until
		docs   []string // here-documents whose text starts on the next line
		forVar = 0      // words read of "for NAME in …"
		doc    = false  // a here-document started in this command
		some   = false  // the command has something in it
		wants  = false  // && or | waits for a command
	)
	add := func() {
		if some {
			wants = false
		}
		some = false
		c.to = r.i
		if len(c.words)+len(c.outs)+c.assigns > 0 {
			if c.assigns > 0 && len(c.words) == 0 && c.assigns > 1 {
				r.stop("Variable assignments" + suffixUnchecked)
			}
			r.cmds = append(r.cmds, c)
		}
		c = readCommand{from: r.i, inner: end != 0}
		forVar = 0
	}
	for r.why == "" && r.i < len(r.rs) {
		ch := r.rs[r.i]
		if ch != '\n' && ch != ' ' && ch != '\t' && len(docs) > 0 {
			switch {
			case ch == '|' && r.peek(1) != '|':
				r.stop("A pipeline" + suffixUnchecked)
			case ch == '>', ch == '<', ch == '&' && r.peek(1) == '>', ch >= '0' && ch <= '9' && (r.peek(1) == '>' || r.peek(1) == '<'):
				if r.at("<<") {
					r.stop("Parser did not consume trailing input")
				} else {
					r.stop("A file redirect" + suffixUnchecked)
				}
			case ch == '#':
			default:
				if ch == ';' || ch == '&' || ch == '|' || doc {
					r.stop(heredocTailReason)
				}
			}
			if r.why != "" {
				return
			}
		}
		switch {
		case end != 0 && ch == end:
			add()
			r.i++
			return
		case ch == ' ' || ch == '\t':
			r.i++
		case ch == '\\' && r.peek(1) == '\n':
			r.i += 2
		case ch == '#':
			for r.i < len(r.rs) && r.rs[r.i] != '\n' {
				r.i++
			}
		case ch == '\n':
			add()
			r.i++
			for _, d := range docs {
				r.skipDoc(d)
			}
			docs, doc = nil, false
		case ch == ';', ch == '|', ch == '&' && r.peek(1) != '>':
			if !some {
				r.stop(ParseErrorText)
				return
			}
			add()
			wants = ch == '|' || r.peek(1) == '&'
			r.i++
			if n := r.peek(0); n == ch || (ch == '|' && n == '&') {
				r.i++
			}
			c.from = r.i
		case ch == ')':
			// A lone parenthesis: the shell refuses the line.
			add()
			r.i++
		case ch == '(':
			if len(c.words) > 0 {
				r.stop("A function definition" + suffixUnchecked)
				return
			}
			if r.at("((") {
				r.stop("A group in braces or double parentheses" + suffixUnchecked)
				return
			}
			add()
			r.i++
			r.group, some = true, true
			r.list(')')
			for r.i < len(r.rs) && r.rs[r.i] == ' ' {
				r.i++
			}
			if n := r.peek(0); n == '>' || n == '<' || (n >= '0' && n <= '9' && r.peek(1) == '>') || r.at("&>") {
				r.stop("A group in parentheses" + suffixUnchecked)
			}
			c.from = r.i
		case ch == '<' && r.at("<<<"):
			some = true
			r.i += 3
			r.blanks()
			r.word()
		case ch == '<' && r.at("<<"):
			some = true
			if d, ok := r.docStart(); ok {
				docs, doc = append(docs, d), true
			}
		case ch == '<' && r.peek(1) == '>':
			r.stop("Unrecognized redirect shape")
		case (ch == '<' || ch == '>') && r.peek(1) == '(':
			w := r.word()
			c.words = append(c.words, w)
		case ch == '<' || ch == '>' || ch == '&':
			if n := heads0(heads, c); n != "" {
				r.stop(n)
				return
			}
			some = true
			write := ch != '<'
			for r.i < len(r.rs) && strings.ContainsRune("<>&|", r.rs[r.i]) {
				r.i++
			}
			r.blanks()
			w := r.word()
			if write && !isDigits(w.val) && w.val != "-" && w.val != "" {
				c.outs = append(c.outs, w)
			}
		default:
			start := r.i
			w := r.word()
			if r.i == start { // nothing it knows
				r.i++
				continue
			}
			some = true
			if n := r.peek(0); (n == '<' || n == '>') && !w.quoted {
				if isDigits(w.val) {
					continue // 2>
				}
				if fdNameRE.MatchString(w.val) {
					r.stop("Redirect uses {fd} fd-variable assignment — modifies shell variable as side effect")
					return
				}
			}
			if forVar > 0 {
				forVar++
				continue
			}
			if len(c.words) == 0 && !w.quoted {
				if done := r.keyword(w.val, &heads, &c, &forVar); done {
					continue
				}
				if elementRE.MatchString(w.val) {
					r.stop(plainReason)
					return
				}
				if assignRE.MatchString(w.val) {
					c.assigns++
					continue
				}
			}
			if len(c.words) == 0 && assignRE.MatchString(w.val) {
				c.assigns++
				continue
			}
			if w.val != "" || w.quoted {
				c.words = append(c.words, w)
			}
		}
	}
	add()
	if r.why == "" && (wants || end != 0 || len(heads) > 0 && heads[len(heads)-1][0] != '/') {
		r.stop(ParseErrorText)
	}
}

// heads0 is the reason of a redirection right after the word that ends
// a loop or an if ("" elsewhere).
func heads0(heads []string, c readCommand) string {
	if len(c.words) > 0 || c.assigns > 0 || len(c.outs) > 0 || len(heads) == 0 {
		return ""
	}
	switch heads[len(heads)-1] {
	case "/while", "/until":
		return "A while or until loop" + suffixUnchecked
	case "/for":
		return "A for or select loop" + suffixUnchecked
	case "/if":
		return "An if statement" + suffixUnchecked
	}
	return ""
}

// keyword handles a word of the shell's own where a command starts.
func (r *shellReader) keyword(w string, heads *[]string, c *readCommand, forVar *int) (handled bool) {
	closed := func(want ...string) bool {
		h := *heads
		for len(h) > 0 && h[len(h)-1][0] == '/' {
			h = h[:len(h)-1]
		}
		for _, k := range want {
			if len(h) > 0 && h[len(h)-1] == k {
				*heads = append(h[:len(h)-1], "/"+k)
				return true
			}
		}
		r.stop(ParseErrorText)
		return true
	}
	open := func(k string) bool {
		h := *heads
		for len(h) > 0 && h[len(h)-1][0] == '/' {
			h = h[:len(h)-1]
		}
		*heads = append(h, k)
		r.control = true
		return true
	}
	at := r.i
	defer func() {
		if handled && w != "[[" {
			c.from = max(at, c.from)
		}
	}()
	switch w {
	case "!":
		r.control = true
		return true
	case "if", "while", "until":
		return open(w)
	case "for":
		r.blanks()
		if r.at("((") {
			r.stop("A counting for loop" + suffixUnchecked)
			return true
		}
		*forVar = 1
		return open("for")
	case "select":
		r.stop("select statement reads stdin into $REPLY; cannot statically model")
		return true
	case "case":
		// The words of the case come first: `case $x in`.
		r.blanks()
		r.word()
		r.stop("A case statement" + suffixUnchecked)
		return true
	case "function":
		r.stop("A function definition" + suffixUnchecked)
		return true
	case "{":
		r.stop("A group in braces or double parentheses" + suffixUnchecked)
		return true
	case "then", "else", "elif", "do":
		if len(*heads) == 0 {
			r.stop(ParseErrorText)
		}
		return true
	case "fi":
		return closed("if")
	case "done":
		return closed("for", "while", "until")
	case "[[":
		// A test: its own words, up to "]]".
		from := r.i
		c.words = append(c.words, readWord{val: "[["})
		defer func() {
			if s := string(r.rs[from:min(r.i, len(r.rs))]); !plainTestRE.MatchString(s) || strings.Contains(s, "-v ") {
				c.words = append(c.words, readWord{val: "$"}) // not known to only read
			}
		}()
		for r.why == "" && r.i < len(r.rs) && !r.at("]]") {
			if strings.ContainsRune(" \t\n()<>|&!;", r.rs[r.i]) {
				r.i++
				continue
			}
			r.word()
		}
		if r.i >= len(r.rs) {
			r.i = from
		} else {
			r.i += 2
		}
		return true
	}
	return false
}

func (r *shellReader) blanks() {
	for r.i < len(r.rs) && (r.rs[r.i] == ' ' || r.rs[r.i] == '\t') {
		r.i++
	}
}

// docStart reads "<<WORD": its end marker, tabs before it allowed with
// "<<-" (a tab stands before the marker then).
func (r *shellReader) docStart() (string, bool) {
	r.i += 2
	d := ""
	if r.peek(0) == '-' {
		d = "\t"
		r.i++
	}
	r.blanks()
	start := r.i
	quoted := false
	var b strings.Builder
	for r.i < len(r.rs) && !strings.ContainsRune(" \t\n;|&<>()", r.rs[r.i]) {
		switch ch := r.rs[r.i]; ch {
		case '\'', '"':
			quoted = true
			r.i++
			for r.i < len(r.rs) && r.rs[r.i] != ch {
				b.WriteRune(r.rs[r.i])
				r.i++
			}
			r.i++
		case '\\':
			quoted = true
			r.i++
		default:
			b.WriteRune(ch)
			r.i++
		}
	}
	r.i = min(r.i, len(r.rs))
	if r.i == start {
		return "", false
	}
	if !quoted {
		// What follows on the line comes first.
		j := r.i
		for j < len(r.rs) && (r.rs[j] == ' ' || r.rs[j] == '\t') {
			j++
		}
		switch {
		case j >= len(r.rs) || r.rs[j] == '\n' || r.rs[j] == '#':
			r.stop(heredocReason)
		case r.rs[j] == '|' && (j+1 >= len(r.rs) || r.rs[j+1] != '|'):
			r.stop("A pipeline" + suffixUnchecked)
		case r.rs[j] == '>' || r.rs[j] == '<':
			r.stop("A file redirect" + suffixUnchecked)
		default:
			r.stop(heredocTailReason)
		}
	}
	return d + b.String(), true
}

// skipDoc passes over a here-document's lines.
func (r *shellReader) skipDoc(marker string) {
	tabs := strings.HasPrefix(marker, "\t")
	marker = strings.TrimPrefix(marker, "\t")
	for r.i < len(r.rs) {
		j := r.i
		for j < len(r.rs) && r.rs[j] != '\n' {
			j++
		}
		line := string(r.rs[r.i:j])
		r.i = min(j+1, len(r.rs))
		if tabs {
			line = strings.TrimLeft(line, "\t")
		}
		if line == marker {
			return
		}
	}
	// Its end is missing.
	r.stop(ParseErrorText)
}

// word reads one word.
func (r *shellReader) word() readWord {
	var (
		w readWord
		b strings.Builder
	)
	start := r.i
	for r.why == "" && r.i < len(r.rs) {
		ch := r.rs[r.i]
		switch {
		case ch == '`' && r.tick:
			w.val = b.String()
			return w
		case ch == '\\':
			w.quoted = true
			if r.peek(1) == '\n' {
				r.i += 2
				continue
			}
			if r.i+1 < len(r.rs) {
				b.WriteRune(r.rs[r.i+1])
			}
			r.i = min(r.i+2, len(r.rs))
		case ch == '\'':
			w.quoted = true
			j := r.i + 1
			for j < len(r.rs) && r.rs[j] != '\'' {
				j++
			}
			s := string(r.rs[r.i+1 : min(j, len(r.rs))])
			b.WriteString(s)
			w.hash = w.hash || hashLineRE.MatchString(s)
			r.i = min(j+1, len(r.rs))
		case ch == '"':
			w.quoted = true
			r.i++
			s, out := r.double()
			b.WriteString(s)
			w.output = w.output || out
			w.doc = w.doc || strings.Contains(s, docWord)
			w.hash = w.hash || hashLineRE.MatchString(s)
		case ch == '`', ch == '$' && r.peek(1) == '(' && r.peek(2) != '(':
			// A substitution outside quotes: only the whole value of an
			// assignment and the words of a for are followed into.
			if v := b.String(); (assignRE.MatchString(v) && strings.HasSuffix(v, "=") || r.forWords(start)) && !w.quoted {
				from := r.i
				r.substitution()
				b.WriteString(string(r.rs[from:r.i]))
				w.output = true
				continue
			}
			r.stop("A nested command" + suffixUnchecked)
		case ch == '$':
			s, out := r.dollar(false)
			b.WriteString(s)
			w.output = w.output || out
		case (ch == '<' || ch == '>') && r.peek(1) == '(':
			r.stop("A command used as a file" + suffixUnchecked)
		case ch == '(' && strings.HasSuffix(b.String(), "=") && assignRE.MatchString(b.String()):
			r.stop("A list of values" + suffixUnchecked)
		case ch == '{' && !w.quoted:
			// {a,b} and {1..3}.
			j, depth, kind := r.i, 0, ""
		scan:
			for ; j < len(r.rs); j++ {
				switch c := r.rs[j]; {
				case c == ' ' || c == '\t' || c == '\n' || c == ';' || c == '\'' || c == '"':
					break scan
				case c == '{':
					depth++
				case c == '}':
					if depth--; depth == 0 {
						break scan
					}
				case c == ',' && kind == "":
					kind = braceListReason
				case c == '.' && j+1 < len(r.rs) && r.rs[j+1] == '.' && kind == "":
					kind = braceRangeReason
				}
			}
			if j < len(r.rs) && r.rs[j] == '}' && kind != "" {
				r.stop(kind)
				continue
			}
			b.WriteRune(ch)
			r.i++
		case strings.ContainsRune(" \t\n;|&<>()", ch):
			w.val = b.String()
			return w
		default:
			if ch == '*' || ch == '?' || ch == '[' {
				w.glob = true
			}
			b.WriteRune(ch)
			r.i++
		}
	}
	w.val = b.String()
	return w
}

// forWords reports whether the word at start is in "for NAME in …".
func (r *shellReader) forWords(start int) bool {
	j := start - 1
	for j >= 0 && r.rs[j] != '\n' && r.rs[j] != ';' && r.rs[j] != '&' && r.rs[j] != '|' {
		j--
	}
	f := strings.Fields(string(r.rs[j+1 : start]))
	for len(f) > 0 && (f[0] == "do" || f[0] == "then" || f[0] == "else") {
		f = f[1:]
	}
	return len(f) >= 3 && f[0] == "for" && nameRE.MatchString(f[1]) && f[2] == "in"
}

// substitution reads $(…) or `…`, the commands in it included.
func (r *shellReader) substitution() {
	if r.depth++; r.depth > 50 {
		r.stop(plainReason)
		return
	}
	defer func() { r.depth-- }()
	before := len(r.cmds)
	if r.rs[r.i] == '$' {
		r.i += 2
		r.list(')')
	} else {
		j := r.i + 1
		for j < len(r.rs) && r.rs[j] != '`' {
			if r.rs[j] == '\\' {
				j++
			}
			j++
		}
		if j >= len(r.rs) {
			r.stop(ParseErrorText)
			return
		}
		in := &shellReader{rs: r.rs[:j+1], i: r.i + 1, known: r.known, depth: r.depth, tick: true}
		in.list('`')
		for k := range in.cmds {
			in.cmds[k].inner = true
		}
		r.cmds = append(r.cmds, in.cmds...)
		r.group, r.control = r.group || in.group, r.control || in.control
		if in.why != "" {
			r.stop(in.why)
		}
		r.i = j + 1
	}
	if n := len(r.cmds) - before; n > 1 {
		// Several commands in one substitution (`$(date; ls)`).
		r.stop(plainReason)
	}
}

// double reads "…" from after its first quote: its text, and whether it
// holds a command's output.
func (r *shellReader) double() (string, bool) {
	var b strings.Builder
	literal := ""
	out := false
	for r.why == "" && r.i < len(r.rs) {
		ch := r.rs[r.i]
		switch {
		case ch == '"':
			r.i++
			if out && !literalRE.MatchString(literal) {
				// Nothing but the output, or that and a plain word.
				r.stop(quotedReason)
			}
			return b.String(), out
		case ch == '\\' && r.i+1 < len(r.rs):
			if n := r.rs[r.i+1]; strings.ContainsRune("$`\"\\", n) {
				b.WriteRune(n)
			} else {
				b.WriteString(string(r.rs[r.i : r.i+2]))
			}
			literal += "\\"
			r.i += 2
		case ch == '`', ch == '$' && r.peek(1) == '(' && r.peek(2) != '(':
			if n := textDoc(r.rs[r.i:]); n > 0 {
				// `$(cat <<'EOF' … EOF)` is a text, as in `git commit -m
				// "$(cat <<'EOF' …)"` (2.1.358, live).
				b.WriteString(docWord)
				literal += " "
				r.i += n
				continue
			}
			from := r.i
			r.substitution()
			b.WriteString(string(r.rs[from:min(r.i, len(r.rs))]))
			out = true
		case ch == '$':
			s, o := r.dollar(true)
			b.WriteString(s)
			if o {
				out = true
			} else {
				literal += s
			}
		default:
			b.WriteRune(ch)
			literal += string(ch)
			r.i++
		}
	}
	return b.String(), out
}

// textDoc is the length of a `$(cat <<'EOF' … EOF)` at the start of rs (0
// for anything else): a text, as in `git commit -m "$(cat <<'EOF' …)"`.
func textDoc(rs []rune) int {
	s := string(rs)
	m := textDocRE.FindStringSubmatch(s)
	if m == nil {
		return 0
	}
	marker := m[1] + m[2] + m[3]
	for from := len(m[0]); from < len(s); {
		line, _, more := strings.Cut(s[from:], "\n")
		if line == marker && more {
			// Nothing but the closing parenthesis may follow.
			tail := strings.TrimLeft(s[from+len(line)+1:], " \t\n")
			if strings.HasPrefix(tail, ")") {
				return len([]rune(s[:len(s)-len(tail)+1]))
			}
			return 0
		}
		from += len(line) + 1
	}
	return 0
}

// dollar reads a "$" that starts no $(…): its text, and whether it is
// worked out when the command runs.
func (r *shellReader) dollar(quoted bool) (string, bool) {
	n := r.peek(1)
	switch {
	case r.at("$(("), n == '[':
		from, open, shut := r.i, '(', ')'
		if n == '[' {
			open, shut = '[', ']'
			r.stop("Arithmetic expansion references variable or non-literal: $[")
			return "", false
		}
		depth := 0
		for ; r.i < len(r.rs); r.i++ {
			if r.rs[r.i] == open {
				depth++
			} else if r.rs[r.i] == shut {
				if depth--; depth == 0 {
					r.i++
					break
				}
			}
		}
		s := string(r.rs[from:r.i])
		if m := arithVarRE.FindString(strings.TrimPrefix(s, "$((")); m != "" {
			r.stop("Arithmetic expansion references variable or non-literal: " + m)
		}
		return s, true
	case n == '{':
		r.stop(braceVariableReason)
	case n == '\'' && !quoted:
		r.stop("Text with escape codes" + suffixUnchecked)
	case n == '"' && !quoted:
		r.stop(plainReason)
	case n >= '0' && n <= '9', n != 0 && strings.ContainsRune("?#!$@*-", n):
		r.stop(VariableReason)
	case n == '_' || n >= 'a' && n <= 'z' || n >= 'A' && n <= 'Z':
		j := r.i + 1
		for j < len(r.rs) && (r.rs[j] == '_' || r.rs[j] >= 'a' && r.rs[j] <= 'z' || r.rs[j] >= 'A' && r.rs[j] <= 'Z' || r.rs[j] >= '0' && r.rs[j] <= '9') {
			j++
		}
		if !r.known[string(r.rs[r.i+1:j])] {
			r.stop(VariableReason)
			return "", false
		}
		s := string(r.rs[r.i:j])
		r.i = j
		return s, false
	default:
		r.i++
		return "$", false
	}
	return "", false
}

// program is a command without the plain wrappers before its name.
func (c readCommand) program() []readWord {
	w := c.words
	for len(w) > 0 {
		skip := 0
		switch path.Base(w[0].val) {
		case "command", "builtin", "nohup", "noglob":
			skip = 1
		case "env":
			skip = 1
			for skip < len(w) && assignRE.MatchString(w[skip].val) {
				skip++
			}
		case "time", "nice", "stdbuf", "timeout":
			vals := make([]string, len(w))
			for i := range w {
				vals[i] = w[i].val
			}
			rest, ok := stripOneWrapper(vals)
			if !ok {
				return w
			}
			skip = len(w) - len(rest)
		}
		if skip == 0 || skip >= len(w) {
			return w
		}
		w = w[skip:]
	}
	return w
}

// awk and jq programs that run commands.
var (
	awkSystemRE = regexp.MustCompile(`\bsystem\s*\(`)
	awkPipeRE   = regexp.MustCompile(`\|\s*"|\|\s*getline|"\s*\|\s*&?\s*getline`)
	jqRunFlags  = wordSet("-f --from-file --rawfile --slurpfile -L --library-path")
)

// programReason is why a command cannot be checked for what it is.
func (c readCommand) programReason() string {
	w := c.program()
	if len(w) == 0 {
		return ""
	}
	name, args := w[0].val, w[1:]
	switch {
	case runsOthers[name]:
		return "'" + name + "' can run other commands, which can't be checked before it runs"
	case zshOnly[name]:
		return "Zsh builtin '" + name + "' can bypass security checks"
	case startsOne[name] && len(args) > 0:
		return "What '" + name + "' starts can't be checked before it runs"
	case name == "jobs" && len(args) > 0 && args[0].val == "-x":
		return "What 'jobs -x' starts can't be checked before it runs"
	case name == "print" && len(args) > 0 && args[0].val == "-P":
		return "What 'print -P' expands can't be checked before it runs"
	}
	for _, a := range c.words {
		if a.hash {
			return quotedHashReason
		}
	}
	for _, a := range c.words {
		if i := strings.Index(a.val, "/proc/"); i >= 0 && strings.Contains(a.val[i:], "/environ") {
			return procReason
		}
	}
	glob := false
	for _, a := range args {
		glob = glob || a.glob
	}
	switch path.Base(name) {
	case "find":
		for _, a := range args {
			if findActions[a.val] {
				return findActionText(a.val)
			}
		}
		if glob {
			return findGlobReason
		}
	case "awk", "gawk", "mawk", "nawk":
		if glob {
			return awkGlobReason
		}
		for _, a := range args {
			switch {
			case a.val == "-f" || strings.HasPrefix(a.val, "--file"):
				return "awk has an option that can't be checked before it runs"
			case awkSystemRE.MatchString(a.val):
				return "awk program contains system() which executes arbitrary commands"
			case awkPipeRE.MatchString(a.val):
				return `awk program contains a command pipe (| "cmd" or | getline) which executes arbitrary commands`
			}
		}
	case "jq":
		for _, a := range args {
			switch {
			case jqRunFlags[a.val]:
				return jqFlagsReason
			case awkSystemRE.MatchString(a.val):
				return "jq command contains system() function which executes arbitrary commands"
			}
		}
	}
	return ""
}

// uncheckedCommand is the reason of cmd by its text alone (the first six
// of unchecked).
func uncheckedCommand(cmd string) unchecked { return readShell(cmd).reason(cmd) }

var (
	textDocRE      = regexp.MustCompile(`^\$\(cat <<(?:'([A-Za-z_]+)'|"([A-Za-z_]+)"|\\([A-Za-z_]+))\n`)
	loopRedirectRE = regexp.MustCompile(`(?s)^\s*(while|until|for|if)\s.*[;\n]\s*(?:done|fi)\s*[0-9]*[<>][^;&|\n]*$`)
	// arithRE is a sum of numbers.
	arithRE = regexp.MustCompile(`\$\(\([0-9+*/% -]*\)\)`)
)

func (r *shellReader) reason(cmd string) unchecked {
	if strings.IndexFunc(cmd, unusualSpace) >= 0 {
		return unchecked{text: spaceReason}
	}
	if m := loopRedirectRE.FindStringSubmatch(cmd); r.why == VariableReason && m != nil {
		// A loop with a redirection after it is read before its body.
		return unchecked{text: heads0([]string{"/" + m[1]}, readCommand{})}
	}
	if r.why != "" {
		return unchecked{text: r.why}
	}
	for _, c := range r.cmds {
		for _, w := range c.words {
			if !w.quoted && len(w.val) > 1 && w.val[0] == '=' && (w.val[1] == '_' || w.val[1] >= 'a' && w.val[1] <= 'z' || w.val[1] >= 'A' && w.val[1] <= 'Z') {
				return unchecked{text: equalsReason}
			}
		}
	}
	for _, c := range r.cmds {
		if why := c.programReason(); why != "" {
			return unchecked{text: why}
		}
	}
	for _, c := range r.cmds {
		w := c.program()
		if len(w) == 0 || !targetCommands[path.Base(w[0].val)] {
			continue
		}
		for _, a := range w[1:] {
			if a.output || a.doc {
				name := path.Base(w[0].val)
				command := name
				if !r.innerReadOnly() {
					command = ""
				}
				return unchecked{text: name + targetSuffix, ruled: true, command: command,
					ask: "The files " + name + " may change or delete aren't known until it runs"}
			}
		}
	}
	for _, c := range r.cmds {
		for _, o := range c.outs {
			if o.output {
				return unchecked{text: redirectSubstReason}
			}
		}
	}
	if r.group {
		return unchecked{text: groupReason}
	}
	return unchecked{}
}

// text is the place of a command in the line.
func (r *shellReader) text(c readCommand) string {
	return strings.TrimSpace(string(r.rs[c.from:min(c.to, len(r.rs))]))
}

// innerReadOnly reports whether every command inside a substitution
// only reads.
func (r *shellReader) innerReadOnly() bool {
	for _, c := range r.cmds {
		if c.inner && !ReadOnlyShellCommand(r.text(c)) {
			return false
		}
	}
	return true
}

// cdBesideGit reports a command that goes to another folder and runs
// git: cd or pushd (popd too) anywhere in it, except to the folder it is
// in already.
func (r *shellReader) cdBesideGit(cwd string) bool {
	moves, git := false, false
	for _, c := range r.cmds {
		w := c.words
		if len(w) == 0 {
			continue
		}
		if w[0].val == "xargs" && len(w) > 1 {
			w = w[1:]
		}
		switch w[0].val {
		case "pushd", "popd":
			moves = true
		case "cd":
			var to string
			if len(w) > 1 {
				to = w[1].val
			}
			switch {
			case to == ".":
			case cwd != "" && filepath.IsAbs(to) && !climbsFolder(to) && filepath.Clean(to) == filepath.Clean(cwd):
			default:
				moves = true
			}
		case "git":
			git = true
		}
	}
	return moves && git
}

// uncheckedReason is why the shell command of q cannot be checked before
// it runs; the zero value when it can.
func uncheckedReason(q Query) unchecked {
	if withoutUnreadable || !isShellTool(q.Effects) {
		return unchecked{}
	}
	r := readShell(q.Resource)
	if u := r.reason(q.Resource); u.text != "" {
		return u
	}
	if r.cdBesideGit(shellCwd(q)) {
		return unchecked{text: cdGitReason}
	}
	for _, c := range r.cmds {
		if w := c.program(); len(w) > 1 && w[0].val == "git" {
			for _, a := range w[1:] {
				if climbsFolder(a.val) && !strings.ContainsAny(a.val, " \t\n") {
					return unchecked{text: climbText, ruled: true}
				}
			}
		}
	}
	return pathUnchecked(q)
}

// pathUnchecked is the reason of the first path whose text alone does
// not tell where it leads.
func pathUnchecked(q Query) unchecked {
	dirs := workingDirs(q)
	// A name with a command's output in it is known not to be known
	// (reason).
	output := map[string]bool{}
	for _, c := range readShell(q.Resource).cmds {
		for _, w := range append(append([]readWord{}, c.words...), c.outs...) {
			if w.output {
				output[w.val] = true
			}
		}
	}
	for _, sp := range shellPaths(q.Resource, q.Home, shellCwd(q)) {
		given, why := sp.Word, ""
		base := filepath.Base(given)
		inside := !filepath.IsAbs(sp.Path) || inWorkingDirs(dirs, sp.Path)
		switch {
		case strings.HasPrefix(sp.Path, "~"):
			// Claude Code offers a folder "~name" of the working directory
			// here, which is not the one the shell would use: no rule.
			if sp.Cmd == ">" {
				return unchecked{text: pathReason}
			}
			return unchecked{text: tildeUserReason}
		case strings.ContainsAny(given, "$`") && !sp.Var && !output[given] && (!homePath(given, sp.Path, q.Home) || strings.Contains(q.Resource, "'"+given)), strings.HasPrefix(base, "=") && inside:
			why = pathReason
		case inside && climbsFolder(given):
			why = climbText
		case sp.Write && sp.Glob && sp.Cmd == ">":
			why = pathReason
		case sp.Write && sp.Glob:
			why = wildcardText
		}
		if why != "" {
			return unchecked{text: why, ruled: true}
		}
	}
	return unchecked{}
}

// homePath reports $HOME/… read as a path of the home folder.
func homePath(given, p, home string) bool {
	for _, v := range []string{"$HOME", "${HOME}"} {
		if rest, ok := strings.CutPrefix(given, v); ok && home != "" && !strings.ContainsAny(rest, "$`") {
			return filepath.Clean(p) == filepath.Join(home, rest)
		}
	}
	return false
}

// climbsFolder reports a ".." after a folder's name in a path as
// written (`sub/../a`; not `../a`).
func climbsFolder(p string) bool {
	folder := false
	for _, seg := range strings.Split(p, "/") {
		switch seg {
		case "", ".":
		case "..":
			if folder {
				return true
			}
		default:
			folder = true
		}
	}
	return false
}

// flat writes the commands of an if, a loop, a here-document with a
// quoted marker or a substitution inside quotes as a plain list, for the
// read-only check: Claude Code 2.1.358 runs `if ls; then ls; fi`, `for i
// in $(ls); do ls; done`, `[ -f a ] && ls` and `echo "now $(date)"`
// without asking (live). "" when one of them does more than its words
// tell.
func (r *shellReader) flat(cmd string) string {
	if u := r.reason(cmd); u.text != "" || len(r.cmds) == 0 {
		return ""
	}
	var out []string
	for i, c := range r.cmds {
		if len(c.outs) > 0 || c.assigns > 0 && (len(c.words) > 0 || i != len(r.cmds)-1) {
			return ""
		}
		if len(c.words) == 0 {
			continue
		}
		words := c.words
		name := words[0].val
		switch {
		case name == "[[":
			if len(words) > 1 {
				return ""
			}
			continue
		case name == "[" && words[len(words)-1].val == "]":
			words = append([]readWord{{val: "test"}}, words[1:len(words)-1]...)
		case (name == "cd" || name == "pushd" || name == "popd") && r.control:
			return ""
		}
		parts := make([]string, len(words))
		for j, w := range words {
			v := w.val
			if s := arithRE.ReplaceAllString(v, "0"); s != v && !strings.ContainsAny(s, "$`") {
				v, w.output = s, false
			}
			if w.output || w.doc || strings.ContainsAny(v, "$`") {
				if name != "echo" {
					return ""
				}
				v = strings.NewReplacer("$", "", "`", "").Replace(v)
			}
			if w.glob && !w.quoted || plainWordRE.MatchString(v) {
				parts[j] = v
			} else {
				parts[j] = "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
			}
		}
		out = append(out, strings.Join(parts, " "))
	}
	if len(out) == 0 {
		return "true"
	}
	return strings.Join(out, "\n")
}

var plainWordRE = regexp.MustCompile(`^[A-Za-z0-9_./:=,@%+-]+$`)

// flatShell is flat for a command that needs it ("" for a plain one).
func flatShell(cmd string) string {
	if !strings.ContainsAny(cmd, "`$[<!") && !loopRE.MatchString(cmd) {
		return ""
	}
	r := readShell(cmd)
	return r.flat(cmd)
}

var loopRE = regexp.MustCompile(`(?:^|[\s;&|])(?:if|for|while|until)\s`)

// wrapped reports a command behind nohup, time, nice or stdbuf: Claude
// Code 2.1.358 asks about `time ls` and `nohup ls` (`timeout 5 ls` and
// `command ls` run).
func (r *shellReader) wrapped() bool {
	for _, c := range r.cmds {
		if len(c.words) > 0 && oneOf(c.words[0].val, "nohup", "time", "nice", "stdbuf") {
			return true
		}
	}
	return false
}

// commands writes the commands of an if, a loop and a substitution, each
// as one plain command, for the rules: Claude Code 2.1.358 (live, -p with
// --allowedTools) runs `git commit -m "a $(date) b"`, `git commit -m
// "$(cat <<'EOF' …)"`, `if true; then git commit -m x; fi` and `python3 -
// <<'EOF'` under Bash(git commit:*) and Bash(python3:*), as every command
// in them runs by itself. nil when one does more than its words tell;
// misplaced: a here-document's text is an argument that is no message.
func (r *shellReader) commands(cmd string) (out []string, misplaced bool) {
	if r.reason(cmd).text != "" || len(r.cmds) == 0 || (strings.Contains(cmd, "<<") && hasPipe(cmd)) || strings.Contains(cmd, "<<<") || hasBackground(cmd) || parseError(cmd) {
		return nil, false
	}
	needed, assigns := r.control || strings.Contains(cmd, "<<"), false
	for _, c := range r.cmds {
		needed, assigns = needed || c.inner, assigns || c.assigns > 0
		for _, w := range c.words {
			needed = needed || w.output || w.doc || strings.Contains(w.val, "$")
		}
	}
	if !needed {
		return nil, false // a plain list has its own reading (partsAllowed)
	}
	for _, c := range r.cmds {
		if len(c.outs) > 0 || len(c.words) == 0 && c.assigns == 0 {
			return nil, false
		}
		if c.assigns > 0 {
			name, _, _ := strings.Cut(r.text(c), "=")
			if _, exported := os.LookupEnv(name); len(c.words) > 0 || exported || !nameRE.MatchString(name) || startVarRE.MatchString(name) {
				return nil, false
			}
			continue
		}
		name := c.words[0]
		if name.output || name.doc || strings.ContainsAny(name.val, "$`") || oneOf(name.val, "cd", "pushd", "popd") {
			return nil, false
		}
		if name.val == "[[" {
			if len(c.words) > 1 {
				return nil, false
			}
			continue
		}
		parts := make([]string, len(c.words))
		for j, w := range c.words {
			v := w.val
			if w.doc && name.val != "echo" && (v != docWord || !messageFlags[c.words[max(j-1, 0)].val]) {
				misplaced = true
			}
			if w.output {
				v = maskOutput(v)
			}
			if assigns && strings.Contains(v, "$") {
				return nil, false // a variable set in the line
			}
			if w.glob && !w.quoted || plainWordRE.MatchString(v) {
				parts[j] = v
			} else {
				parts[j] = "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
			}
		}
		if parts[0] == "[" && parts[len(parts)-1] == "']'" {
			parts = append([]string{"test"}, parts[1:len(parts)-1]...)
		}
		out = append(out, strings.Join(parts, " "))
	}
	return out, misplaced
}

var (
	// messageFlags take a text of their own.
	messageFlags = wordSet("-m --message --body --title --notes --description")
	// startVarRE are variables that change what a program does.
	startVarRE = regexp.MustCompile(`^(?:PATH|IFS|ENV|HOME|SHELL|EDITOR|VISUAL|PAGER|PS4|CDPATH)$|^(?:LD|DYLD|GIT|BASH|PYTHON|NODE|PERL|RUBY|NPM|npm|JAVA|GO|SSH|LESS)`)
)

// maskOutput writes outputWord for the substitutions in a word.
func maskOutput(v string) string {
	var b strings.Builder
	for i := 0; i < len(v); {
		switch {
		case strings.HasPrefix(v[i:], "$("):
			depth, j := 0, i+1
			for ; j < len(v); j++ {
				if v[j] == '(' {
					depth++
				} else if v[j] == ')' {
					if depth--; depth == 0 {
						j++
						break
					}
				}
			}
			b.WriteString(outputWord)
			i = j
		case v[i] == '`':
			j := strings.IndexByte(v[i+1:], '`')
			if j < 0 {
				return b.String() + outputWord
			}
			b.WriteString(outputWord)
			i += j + 2
		default:
			b.WriteByte(v[i])
			i++
		}
	}
	return b.String()
}

// hasBackground reports a "&" outside quotes that starts a job.
func hasBackground(cmd string) bool {
	quote := byte(0)
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch {
		case quote != 0:
			if c == '\\' && quote == '"' {
				i++
			} else if c == quote {
				quote = 0
			}
		case c == '\\':
			i++
		case c == '\'' || c == '"':
			quote = c
		case c == '&':
			switch {
			case i+1 < len(cmd) && cmd[i+1] == '&':
				i++
			case i > 0 && (cmd[i-1] == '>' || cmd[i-1] == '<' || cmd[i-1] == '|'), i+1 < len(cmd) && cmd[i+1] == '>':
			default:
				return true
			}
		}
	}
	return false
}

// plainList writes the commands of an if or a loop as a list, for the
// answers of its prompt: `if true; then touch x; fi` is answered as
// `true; touch x` is (Claude Code 2.1.358, live); tests in [[ … ]] and
// assignments are left out. cmd itself for a command without these.
func plainList(cmd string) string {
	r := readShell(cmd)
	if r.why != "" {
		return cmd
	}
	quoted := false
	for _, c := range r.cmds {
		for _, w := range c.words {
			quoted = quoted || w.output || w.doc
		}
	}
	if quoted {
		// The rule for `git commit -m "a $(date) b"` is "git commit *".
		if list, _ := r.commands(cmd); list != nil {
			return strings.Join(list, "\n")
		}
	}
	var out []string
	changed := r.control
	for _, c := range r.cmds {
		if len(c.words) == 0 && len(c.outs) == 0 && !strings.Contains(cmd, "$") || len(c.words) > 0 && c.words[0].val == "[[" {
			changed = true
			continue
		}
		out = append(out, r.text(c))
	}
	if !changed || len(out) == 0 {
		return cmd
	}
	return strings.Join(out, "\n")
}

// userTilde reports an unquoted ~name word, which the shell expands.
func (r *shellReader) userTilde() bool {
	for _, c := range r.cmds {
		for _, w := range c.words {
			if !w.quoted && len(w.val) > 1 && w.val[0] == '~' && w.val[1] != '/' {
				return true
			}
		}
	}
	return false
}
