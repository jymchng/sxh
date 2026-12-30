package permissions

import (
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// The git commands of a session that works in a worktree of its own stay
// in it (Claude Code 2.1.358, live, 2026-12-30:
// docs/cc-parity/knowledge/03-tools.md, "The git limit of a worktree").
// GitUses finds what a command says for itself: git behind an absolute
// path, a compound statement, a function or a command substitution, and
// behind env, command, builtin, timeout, nohup, nice, time, stdbuf and
// sudo; a cd or pushd before it; variables set to plain text. What
// another program runs (bash -c, eval, exec, xargs, find) and a path that
// only the shell knows are not looked at, as in Claude Code. It is a
// guard against mistakes, not a barrier.

// GitUse is one git command of a shell command.
type GitUse struct {
	// Dirs are the folders and files it works on: where it runs, then
	// what GIT_DIR and its like, --git-dir and --work-tree name.
	// Absolute; what cannot be told is left out.
	Dirs []string
	// MovesBranch: `git update-ref` on refs/heads/….
	MovesBranch bool
}

// gitPathVars are the environment variables that point git elsewhere.
var gitPathVars = []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_COMMON_DIR"}

// GitUses returns the git commands of cmd, run in cwd.
func GitUses(cmd, cwd, home string) []GitUse {
	if !strings.Contains(cmd, "git") {
		return nil
	}
	w := &gitWalk{}
	w.walk(cmd, &gitState{cwd: cwd, home: home, vars: map[string]string{}, git: map[string]string{}}, 0)
	return w.uses
}

type gitWalk struct{ uses []GitUse }

// gitState is what the commands so far left behind.
type gitState struct {
	cwd, prev, home string // cwd "": not known
	dirs            []string
	vars, git       map[string]string
}

func (s *gitState) clone() *gitState {
	c := *s
	c.dirs = append([]string(nil), s.dirs...)
	c.vars, c.git = maps.Clone(s.vars), maps.Clone(s.git)
	return &c
}

func (s *gitState) cd(dir string) { s.prev, s.cwd = s.cwd, dir }

// shellWord is a word as written: its plain text, variables and command
// substitutions.
type shellWord struct{ parts []wordPart }

type wordPart struct {
	text string
	kind byte // 't' text, 'v' variable, 's' substitution, '?' unreadable
}

func (w *shellWord) add(kind byte, text string) {
	if n := len(w.parts); kind == 't' && n > 0 && w.parts[n-1].kind == 't' {
		w.parts[n-1].text += text
		return
	}
	w.parts = append(w.parts, wordPart{text, kind})
}

// value is the word's text; ok is false when the shell alone knows it.
func (w *shellWord) value(s *gitState) (v string, ok bool) {
	var b strings.Builder
	for _, p := range w.parts {
		switch p.kind {
		case 't':
			b.WriteString(p.text)
		case 'v':
			x, known := s.vars[p.text]
			switch {
			case known:
			case p.text == "PWD":
				x, known = s.cwd, s.cwd != ""
			case p.text == "HOME":
				x, known = s.home, s.home != ""
			}
			if !known {
				return "", false
			}
			b.WriteString(x)
		default:
			return "", false
		}
	}
	return b.String(), true
}

const maxShellDepth = 20

// walk reads cmd from left to right; st is changed by what it runs.
func (g *gitWalk) walk(cmd string, st *gitState, depth int) {
	if depth > maxShellDepth {
		return
	}
	var (
		words []*shellWord
		word  *shellWord
		outer []*gitState // the states around the open subshells
		docs  []docEnd
		skip  bool // the next word is a redirection's target
		piped bool // the command reads a pipe
		docTo bool // the next word ends a here-document
		dash  bool // and its lines may be indented
	)
	endWord := func() {
		if word == nil {
			return
		}
		switch {
		case docTo:
			end, _ := word.value(&gitState{})
			docs = append(docs, docEnd{end, dash})
		case !skip:
			words = append(words, word)
		}
		word, skip, docTo = nil, false, false
	}
	endCommand := func(pipe bool) {
		endWord()
		if len(words) > 0 {
			on := st
			if pipe || piped {
				on = st.clone() // each side of a pipe is a subshell
			}
			g.command(words, on)
		}
		words, piped = nil, pipe
	}
	sub := func(body string) { g.walk(body, st.clone(), depth+1) }
	need := func() *shellWord {
		if word == nil {
			word = &shellWord{}
		}
		return word
	}
	// dollar reads the expansion at cmd[i] ('$') and returns the index
	// after it.
	dollar := func(i int) int {
		rest := cmd[i+1:]
		switch {
		case strings.HasPrefix(rest, "("):
			body, n := balanced(rest, '(', ')')
			sub(body)
			need().add('s', "")
			return i + 1 + n
		case strings.HasPrefix(rest, "{"):
			body, n := balanced(rest, '{', '}')
			if shellNameRe.FindString(body) == body && body != "" {
				need().add('v', body)
			} else {
				need().add('?', "")
			}
			return i + 1 + n
		}
		if name := shellNameRe.FindString(rest); name != "" {
			need().add('v', name)
			return i + 1 + len(name)
		}
		if rest != "" && strings.ContainsRune("?!#*@$-0123456789", rune(rest[0])) {
			need().add('?', "")
			return i + 2
		}
		need().add('t', "$")
		return i + 1
	}
	tick := func(i int) int {
		end := i + 1
		for end < len(cmd) && cmd[end] != '`' {
			if cmd[end] == '\\' {
				end++
			}
			end++
		}
		end = min(end, len(cmd))
		sub(strings.ReplaceAll(cmd[i+1:end], "\\`", "`"))
		need().add('s', "")
		return end + 1
	}
	for i := 0; i < len(cmd); {
		c := cmd[i]
		switch {
		case c == '\\':
			if i+1 < len(cmd) && cmd[i+1] != '\n' {
				need().add('t', cmd[i+1:i+2])
			}
			i += 2
		case c == '\'':
			end := strings.IndexByte(cmd[i+1:], '\'')
			if end < 0 {
				end = len(cmd) - i - 1
			}
			need().add('t', cmd[i+1:i+1+end])
			i += end + 2
		case c == '"':
			need().add('t', "")
			for i++; i < len(cmd) && cmd[i] != '"'; {
				switch {
				case cmd[i] == '\\' && i+1 < len(cmd):
					if !strings.ContainsRune("$`\"\\\n", rune(cmd[i+1])) {
						need().add('t', `\`)
					}
					if cmd[i+1] != '\n' {
						need().add('t', cmd[i+1:i+2])
					}
					i += 2
				case cmd[i] == '$':
					i = dollar(i)
				case cmd[i] == '`':
					i = tick(i)
				default:
					need().add('t', cmd[i:i+1])
					i++
				}
			}
			i++
		case c == '$' && i+1 < len(cmd) && (cmd[i+1] == '\'' || cmd[i+1] == '"'):
			i++
		case c == '$':
			i = dollar(i)
		case c == '`':
			i = tick(i)
		case c == '#' && word == nil:
			for i < len(cmd) && cmd[i] != '\n' {
				i++
			}
		case c == ' ' || c == '\t':
			endWord()
			i++
		case c == '\n':
			endCommand(false)
			i++
			for _, d := range docs {
				i = d.after(cmd, i)
			}
			docs = nil
		case (c == '<' || c == '>') && i+1 < len(cmd) && cmd[i+1] == '(':
			body, n := balanced(cmd[i+1:], '(', ')')
			sub(body)
			need().add('s', "")
			i += 1 + n
		case c == '<' || c == '>':
			if word != nil && len(word.parts) == 1 && word.parts[0].kind == 't' && allDigits(word.parts[0].text) {
				word = nil // 2>
			}
			endWord()
			switch rest := cmd[i:]; {
			case strings.HasPrefix(rest, "<<<"):
				skip, i = true, i+3
			case strings.HasPrefix(rest, "<<-"):
				docTo, dash, i = true, true, i+3
			case strings.HasPrefix(rest, "<<"):
				docTo, dash, i = true, false, i+2
			default:
				skip = true
				for i++; i < len(cmd) && strings.IndexByte("<>&|", cmd[i]) >= 0; i++ {
				}
			}
		case c == '&' && i+1 < len(cmd) && cmd[i+1] == '>':
			endWord()
			i++
		case c == '|' && !strings.HasPrefix(cmd[i:], "||"):
			endCommand(true)
			if i++; i < len(cmd) && cmd[i] == '&' {
				i++
			}
		case c == ';' || c == '&' || c == '|':
			endCommand(false)
			for i < len(cmd) && strings.IndexByte(";&|", cmd[i]) >= 0 {
				i++
			}
		case c == '(':
			endCommand(false)
			outer = append(outer, st)
			st = st.clone()
			i++
		case c == ')':
			endCommand(false)
			if n := len(outer); n > 0 {
				st, outer = outer[n-1], outer[:n-1]
			}
			i++
		default:
			if c == '~' && word == nil && st.home != "" && (i+1 == len(cmd) || strings.IndexByte("/ \t\n;&|)", cmd[i+1]) >= 0) {
				need().add('t', st.home)
			} else {
				need().add('t', cmd[i:i+1])
			}
			i++
		}
	}
	endCommand(false)
}

var shellNameRe = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*`)

func allDigits(s string) bool { return s != "" && strings.Trim(s, "0123456789") == "" }

type docEnd struct {
	end  string
	dash bool
}

// after returns the index after the here-document that starts at i.
func (d docEnd) after(cmd string, i int) int {
	for i < len(cmd) {
		line, _, _ := strings.Cut(cmd[i:], "\n")
		i = min(i+len(line)+1, len(cmd))
		if d.dash {
			line = strings.TrimLeft(line, "\t")
		}
		if line == d.end {
			break
		}
	}
	return i
}

// balanced returns what stands between the bracket s starts with and the
// one that closes it, and the length of both with their content.
func balanced(s string, open, end byte) (body string, n int) {
	level := 0
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\':
			i++
		case '\'':
			if j := strings.IndexByte(s[i+1:], '\''); j >= 0 {
				i += j + 1
			}
		case open:
			level++
		case end:
			if level--; level == 0 {
				return s[1:i], i + 1
			}
		}
	}
	return s[1:], len(s)
}

// command looks at one simple command.
func (g *gitWalk) command(words []*shellWord, st *gitState) {
	type arg struct {
		text  string
		known bool
	}
	argv := make([]arg, len(words))
	for i, w := range words {
		argv[i].text, argv[i].known = w.value(st)
	}
	// assignment reads NAME=value; a value the shell alone knows is not
	// known here either.
	assignment := func(w *shellWord) (name, v string, known, ok bool) {
		if len(w.parts) == 0 || w.parts[0].kind != 't' {
			return "", "", false, false
		}
		name, first, eq := strings.Cut(w.parts[0].text, "=")
		if !eq || shellNameRe.FindString(name) != name || name == "" {
			return "", "", false, false
		}
		rest := shellWord{parts: append([]wordPart{{first, 't'}}, w.parts[1:]...)}
		v, known = rest.value(st)
		return name, v, known, true
	}
	set := func(name, v string, known bool, git map[string]string) {
		if !known {
			delete(git, name)
			return
		}
		for _, n := range gitPathVars {
			if n == name {
				git[name] = v
			}
		}
	}
	git, cwd := maps.Clone(st.git), st.cwd
	skip := func(n int) { n = min(n, len(argv)); argv, words = argv[n:], words[n:] }
	// options drops the options of a wrapper; withValue are those whose
	// value is a word of its own.
	options := func(withValue string) {
		skip(1)
		for len(argv) > 0 && strings.HasPrefix(argv[0].text, "-") {
			o := argv[0].text
			skip(1)
			if len(o) == 2 && strings.Contains(withValue, o[1:]) {
				skip(1)
			}
		}
	}
	for len(argv) > 0 && shellKeywords[argv[0].text] {
		skip(1)
	}
	var plain [][3]string
	for len(words) > 0 {
		name, v, known, ok := assignment(words[0])
		if !ok {
			break
		}
		k := ""
		if known {
			k = "1"
		}
		plain = append(plain, [3]string{name, v, k})
		set(name, v, known, git)
		skip(1)
	}
	if len(argv) == 0 {
		for _, a := range plain {
			if delete(st.vars, a[0]); a[2] != "" {
				st.vars[a[0]] = a[1]
			}
		}
		st.git = git
		return
	}
wrappers:
	for len(argv) > 0 && argv[0].known {
		switch path.Base(argv[0].text) {
		case "env":
			skip(1)
			for len(argv) > 0 {
				if name, v, known, ok := assignment(words[0]); ok {
					set(name, v, known, git)
					skip(1)
					continue
				}
				o := argv[0].text
				if !strings.HasPrefix(o, "-") {
					break
				}
				skip(1)
				dir, long := strings.CutPrefix(o, "--chdir=")
				switch {
				case long:
					cwd = under(cwd, dir)
				case (o == "-C" || o == "--chdir") && len(argv) > 0:
					if cwd = under(cwd, argv[0].text); !argv[0].known {
						cwd = ""
					}
					skip(1)
				case o == "-u" || o == "--unset":
					skip(1)
				}
			}
		case "command", "builtin", "nohup", "time":
			options("")
		case "nice":
			options("n")
		case "stdbuf":
			options("ioe")
		case "sudo":
			options("ugpCDhRrTtU")
		case "timeout":
			options("ks")
			skip(1)
		default:
			break wrappers
		}
	}
	if len(argv) == 0 || !argv[0].known {
		return
	}
	switch name := argv[0].text; path.Base(name) {
	case "export", "declare", "typeset", "local", "readonly":
		for _, w := range words[1:] {
			if n, v, known, ok := assignment(w); ok {
				if delete(st.vars, n); known {
					st.vars[n] = v
				}
				set(n, v, known, st.git)
			}
		}
	case "cd", "pushd":
		skip(1)
		for len(argv) > 0 && len(argv[0].text) > 1 && argv[0].text[0] == '-' {
			skip(1)
		}
		if name == "pushd" {
			st.dirs = append(st.dirs, st.cwd)
		}
		switch {
		case len(argv) == 0:
			st.cd(st.home)
		case !argv[0].known:
			st.cd("")
		case argv[0].text == "-":
			st.cd(st.prev)
		default:
			st.cd(strings.TrimSuffix(under(st.cwd, argv[0].text), "/"))
		}
	case "popd":
		if n := len(st.dirs); n > 0 {
			st.cd(st.dirs[n-1])
			st.dirs = st.dirs[:n-1]
		}
	case "git":
		skip(1)
		var use GitUse
		var named []string // --git-dir, --work-tree
		dir := cwd
		for len(argv) > 0 && strings.HasPrefix(argv[0].text, "-") {
			o, v, long := strings.Cut(argv[0].text, "=")
			known := argv[0].known
			skip(1)
			switch o {
			case "-C", "-c", "--git-dir", "--work-tree", "--namespace", "--config-env", "--super-prefix", "--attr-source":
				if !long || o == "-C" || o == "-c" {
					if len(argv) == 0 {
						continue
					}
					v, known = argv[0].text, argv[0].known
					skip(1)
				}
			}
			switch {
			case o == "-C" && !known:
				dir = ""
			case o == "-C":
				dir = under(dir, v)
			case (o == "--git-dir" || o == "--work-tree") && known:
				named = append(named, v)
			}
		}
		for _, n := range gitPathVars {
			if v := git[n]; v != "" {
				use.Dirs = append(use.Dirs, v)
			}
		}
		use.Dirs = append(use.Dirs, named...)
		all := []string{dir}
		for _, d := range use.Dirs {
			all = append(all, under(dir, d))
		}
		use.Dirs = nil
		for _, d := range all {
			if d != "" {
				use.Dirs = append(use.Dirs, d)
			}
		}
		if len(argv) > 0 && argv[0].text == "update-ref" {
			for skip(1); len(argv) > 0 && strings.HasPrefix(argv[0].text, "-"); skip(1) {
				if argv[0].text == "-m" {
					skip(1)
				}
			}
			use.MovesBranch = len(argv) > 0 && argv[0].known && strings.HasPrefix(argv[0].text, "refs/heads/")
		}
		g.uses = append(g.uses, use)
	}
}

// under is the path p as a program in dir means it ("" when dir is not
// known and p depends on it). An absolute path keeps a "/" at its end.
func under(dir, p string) string {
	switch {
	case filepath.IsAbs(p):
		clean := filepath.Clean(p)
		if strings.HasSuffix(p, "/") && clean != "/" {
			clean += "/"
		}
		return clean
	case dir == "":
		return ""
	}
	return filepath.Join(dir, p)
}
