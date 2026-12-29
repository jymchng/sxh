package extensions

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"unicode"

	"github.com/sxh-io/sxh/internal/frontyaml"
)

// Scope says where an extension was found.
type Scope string

const (
	ScopeUser    Scope = "user"    // the user's sxh config directory
	ScopeProject Scope = "project" // inside the workspace (trusted workspaces only)
	ScopeBundled Scope = "bundled" // shipped with sxh (bundled.go)
	// ScopeManaged: the managed settings folder (<folder of the managed
	// settings file>/.claude/skills, Claude Code's policy skills), every
	// workspace; first in precedence.
	ScopeManaged Scope = "managed"
	// ScopeMCP: served by a connected MCP server (revision 2026-07-28
	// skills extension), as "<server>:<skill>".
	ScopeMCP Scope = "mcp"
)

// Kind classifies an invocable entry of the command list.
type Kind string

const (
	KindCommand   Kind = "command"
	KindSkill     Kind = "skill"
	KindMCPPrompt Kind = "mcp_prompt"
)

// Source labels (the directory family an entry came from). Plugin
// components use "plugin:<name>", MCP prompts "mcp:<server>".
const (
	SourceSxh    = ".sxh"
	SourceClaude = ".claude"
	SourceUser   = "user"
	// SourceManaged marks the managed settings folder.
	SourceManaged = "managed"
	// SourceBundled marks the skills sxh ships (bundled.go).
	SourceBundled = "bundled"
)

// maxFileBytes bounds a command or skill file.
const maxFileBytes = 256 << 10

// Root is one directory scanned for commands or skills.
type Root struct {
	Dir    string
	Scope  Scope
	Source string
	// Namespace prefixes every name found under Dir ("<ns>:<name>");
	// plugins use their plugin name.
	Namespace string
	// Single: Dir is itself one skill (it holds SKILL.md), as a plugin's
	// "skills": ["./"] names it; the skill's default name is Single.
	Single string
	// Untrusted is the folder the root belongs to when the session does
	// not trust it: a project folder above the workspace in a repository
	// that is not trusted (Claude Code 2.1.341: "Skills and commands
	// higher up in this repository can't run shell commands, pre-approve
	// tools, or set hooks until you trust the repository"). Its skills
	// and commands load without allowed-tools and hooks, and their shell
	// expansions become UntrustedShellText.
	Untrusted string
	// File, when set instead of Dir, is one command file (a plugin's
	// "commands" entry naming a .md file, Claude Code 2.1.353): the
	// command is named after the file, under Namespace.
	File string
}

// Command is a custom slash command template.
type Command struct {
	// Untrusted is Root.Untrusted of the command's folder.
	Untrusted string `json:"-"`
	// Withheld: as Skill.Withheld.
	Withheld []string `json:"-"`
	// WithheldReason: as Skill.WithheldReason.
	WithheldReason string `json:"-"`
	Name           string
	Description    string
	// WhenToUse follows the description in the model's skill listing,
	// after " - " (a saved workflow's meta.whenToUse).
	WhenToUse    string
	ArgumentHint string
	AllowedTools []string
	Model        string
	Kind         Kind
	Source       string
	Scope        Scope
	Path         string
	Body         string
	// Arguments are the frontmatter's argument names ("$<name>").
	Arguments []string
	// DisableModelInvocation keeps a plugin command out of the model's
	// skill list (frontmatter disable-model-invocation).
	DisableModelInvocation bool
	// Override is the skillOverrides value applied to a command of the
	// user's or the project's folder ("" when none): Claude Code
	// 2.1.358 reads the setting for them as for skills (live, case
	// sk8). ListNameOnly lists it without its description
	// ("name-only").
	Override     string
	ListNameOnly bool
	// Prompt, when set, renders the command's prompt from its arguments
	// instead of Body (a named workflow, Claude Code's
	// getPromptForCommand).
	Prompt func(arguments string) string `json:"-"`
}

// Problem reports a file that could not be loaded or was shadowed.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// ProjectCommandRoots lists the command directories of a workspace in
// precedence order: the workspace's own, then those of each folder
// above it (ProjectDirsUp), then, in a git worktree without its own,
// the main checkout's (ProjectKindDirs).
func ProjectCommandRoots(workspace string) []Root {
	return ProjectCommandRootsOf(workspace, true)
}

// ProjectCommandRootsOf is ProjectCommandRoots; worktreeFallback false
// leaves out the main checkout's folders (a session with a project
// configuration root, Claude Code's gr() !== null).
func ProjectCommandRootsOf(workspace string, worktreeFallback bool) []Root {
	var out []Root
	for _, d := range ProjectKindDirs(workspace, "commands", worktreeFallback) {
		out = append(out, Root{Dir: d.Dir, Scope: ScopeProject, Source: d.Source})
	}
	return out
}

// DirCommandRoots lists the command directories of one folder (an
// additional directory, a folder /add-dir loaded).
func DirCommandRoots(dir string) []Root {
	if dir == "" {
		return nil
	}
	return []Root{
		{Dir: filepath.Join(dir, ".sxh", "commands"), Scope: ScopeProject, Source: SourceSxh},
		{Dir: filepath.Join(dir, ".claude", "commands"), Scope: ScopeProject, Source: SourceClaude},
	}
}

// UserCommandRoots lists the command directories of the user config
// directory (for example ~/.sxh).
func UserCommandRoots(userDir string) []Root {
	if userDir == "" {
		return nil
	}
	return []Root{{Dir: filepath.Join(userDir, "commands"), Scope: ScopeUser, Source: SourceUser}}
}

// validName reports whether s is usable as one segment of a command or
// skill name: no whitespace, no path or namespace separators.
func validName(s string) bool {
	if s == "" || strings.HasPrefix(s, ".") {
		return false
	}
	for _, r := range s {
		if r <= ' ' || r == ':' || r == '/' || r == '\\' || r == 0x7f {
			return false
		}
	}
	return true
}

// displayableName reports whether a skill or command name can be shown
// as it is: Claude Code refuses a name with a bidi or other format
// character (zero-width joiners excepted), a control or private-use
// character, or an angle bracket.
func displayableName(s string) bool {
	for _, r := range s {
		switch {
		case r == '<' || r == '>':
			return false
		case r == 0x200c || r == 0x200d:
		case unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || unicode.Is(unicode.Co, r):
			return false
		}
	}
	return true
}

func readCapped(path string) (string, error) {
	st, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	if !st.Mode().IsRegular() {
		return "", fmt.Errorf("not a regular file")
	}
	if st.Size() > maxFileBytes {
		return "", fmt.Errorf("file is larger than %d bytes", maxFileBytes)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// firstLine returns the first non-empty, non-heading-marker line of a
// body, used as a description fallback.
func firstLine(body string) string {
	for _, l := range strings.Split(body, "\n") {
		l = strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(l), "#"))
		if l != "" {
			if len(l) > 120 {
				l = l[:120] + "…"
			}
			return l
		}
	}
	return ""
}

// DiscoverCommands scans the roots in order for "**/*.md" command
// files. The name is the path below the root without ".md", with
// directory separators replaced by ":" ("git/commit.md" is
// "git:commit"). The first root providing a name wins; later duplicates
// are reported as problems. Missing roots are not an error. The result
// is sorted by name.
func DiscoverCommands(roots []Root) ([]Command, []Problem) {
	var out []Command
	var problems []Problem
	seen := map[string]string{}
	for _, root := range roots {
		var files []string
		if root.Dir == "" && root.File != "" {
			if st, err := os.Stat(root.File); err != nil || st.IsDir() || !strings.HasSuffix(root.File, ".md") {
				continue
			}
			root.Dir = filepath.Dir(root.File)
			files = []string{root.File}
		} else if root.Dir == "" {
			continue
		} else if st, err := os.Stat(root.Dir); err != nil || !st.IsDir() {
			continue
		}
		walk := func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if p != root.Dir && strings.HasPrefix(d.Name(), ".") {
					return filepath.SkipDir
				}
				return nil
			}
			if strings.HasSuffix(d.Name(), ".md") {
				files = append(files, p)
			}
			return nil
		}
		if files == nil {
			_ = filepath.WalkDir(root.Dir, walk)
		}
		sort.Strings(files)
		for _, p := range files {
			rel, err := filepath.Rel(root.Dir, p)
			if err != nil {
				continue
			}
			segs := strings.Split(filepath.ToSlash(strings.TrimSuffix(rel, ".md")), "/")
			ok := true
			for _, s := range segs {
				if !validName(s) {
					ok = false
				}
			}
			if !ok {
				problems = append(problems, Problem{Path: p, Message: "invalid command name (no spaces, ':' or leading '.')"})
				continue
			}
			if root.Namespace != "" {
				segs = append([]string{root.Namespace}, segs...)
			}
			name := strings.Join(segs, ":")
			if prev, dup := seen[name]; dup {
				problems = append(problems, Problem{Path: p, Message: fmt.Sprintf("command %q is shadowed by %s", name, prev)})
				continue
			}
			doc, err := readCapped(p)
			if err != nil {
				problems = append(problems, Problem{Path: p, Message: err.Error()})
				continue
			}
			if (root.Scope == ScopeProject || root.Namespace != "") && frontyaml.TooLarge(doc) {
				// Claude Code 2.1.340: not loaded, and /status names it.
				problems = append(problems, Problem{Path: p, Message: frontyaml.OverLimit})
				continue
			}
			fm, body := ParseFrontmatter(doc)
			c := Command{
				Name:         name,
				Description:  fm.Get("description"),
				ArgumentHint: fm.Get("argument-hint"),
				AllowedTools: fm.List("allowed-tools"),
				Model:        fm.Get("model"),
				Kind:         KindCommand,
				Source:       root.Source,
				Scope:        root.Scope,
				Path:         p,
				Body:         body,
				Arguments:    ArgumentNames(fm),
				Untrusted:    root.Untrusted,

				DisableModelInvocation: fm.Bool("disable-model-invocation", false),
			}
			if c.Untrusted != "" {
				c.AllowedTools = nil
			}
			if c.Description == "" {
				c.Description = firstLine(body)
			}
			seen[name] = p
			out = append(out, c)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, problems
}

// SplitArguments splits a command argument string into positional
// arguments, honouring single and double quotes and backslash escapes
// outside single quotes.
func SplitArguments(s string) []string {
	var out []string
	var cur strings.Builder
	inWord := false
	var quote rune
	rs := []rune(s)
	for i := 0; i < len(rs); i++ {
		r := rs[i]
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			} else if r == '\\' && quote == '"' && i+1 < len(rs) && (rs[i+1] == '"' || rs[i+1] == '\\') {
				i++
				cur.WriteRune(rs[i])
			} else {
				cur.WriteRune(r)
			}
		case r == '"' || r == '\'':
			quote = r
			inWord = true
		case r == '\\' && i+1 < len(rs):
			i++
			cur.WriteRune(rs[i])
			inWord = true
		case r == ' ' || r == '\t' || r == '\n':
			if inWord {
				out = append(out, cur.String())
				cur.Reset()
				inWord = false
			}
		default:
			cur.WriteRune(r)
			inWord = true
		}
	}
	if inWord {
		out = append(out, cur.String())
	}
	return out
}

// RenderTemplate substitutes the argument placeholders of a template as
// Claude Code 2.1.337 does: "$ARGUMENTS" is the raw argument string (the
// empty string without arguments), "$ARGUMENTS[N]" and its shorthand
// "$N" are the N-th argument counted from 0 ("$0" is the first; quotes
// group words). A positional placeholder without its argument stays as
// written. When no placeholder was replaced and arguments were given,
// they are appended as a final "ARGUMENTS: ..." line so they are never
// dropped silently. "!`cmd`" shell expansions are left as text; Render
// runs them.
func RenderTemplate(body, arguments string) string {
	out, _ := Render(body, arguments, nil)
	return out
}

// Substitution is what a template's placeholders are replaced with.
type Substitution struct {
	// Arguments is the raw argument string; Args its words.
	Arguments string
	Args      []string
	// Names are the frontmatter's "arguments": "$<name>" is the argument
	// at the name's position ("" when it was not given).
	Names []string
	// Vars are the "${NAME}" values (CLAUDE_SESSION_ID, CLAUDE_SKILL_DIR,
	// CLAUDE_EFFORT, CLAUDE_PROJECT_DIR, CLAUDE_PLUGIN_ROOT,
	// CLAUDE_PLUGIN_DATA); a name without a value stays as written.
	Vars map[string]string
}

// nameAt reports the declared argument name that starts s, when it is
// not followed by "[" or a word character (Claude Code's
// `\$name(?![\[\w])`).
func (sub Substitution) nameAt(s string) (idx, n int, ok bool) {
	for i, name := range sub.Names {
		if name == "" || !strings.HasPrefix(s, name) {
			continue
		}
		if len(s) > len(name) && (s[len(name)] == '[' || isWordByte(s[len(name)])) {
			continue
		}
		return i, len(name), true
	}
	return 0, 0, false
}

// substitute replaces the argument placeholders of text and reports
// whether one was replaced. As Claude Code 2.1.339 does (captured):
// "\$" before a digit, ARGUMENTS or a declared name gives the
// placeholder as written, without the backslash ("\\$0" is not an
// escape); "$<name>" is the named argument or ""; "${NAME}" is a
// variable of Vars.
func substitute(text string, sub Substitution) (string, bool) {
	arguments, args := sub.Arguments, sub.Args
	used := false
	var b strings.Builder
	placeholder := func(rest string) bool {
		if strings.HasPrefix(rest, "ARGUMENTS") || rest != "" && rest[0] >= '0' && rest[0] <= '9' {
			return true
		}
		_, _, ok := sub.nameAt(rest)
		return ok
	}
	for i := 0; i < len(text); i++ {
		if text[i] == '\\' && i+1 < len(text) && text[i+1] == '$' && (i == 0 || text[i-1] != '\\') && placeholder(text[i+2:]) {
			b.WriteByte('$')
			i++
			continue
		}
		if text[i] != '$' {
			b.WriteByte(text[i])
			continue
		}
		rest := text[i+1:]
		if idx, n, ok := sub.nameAt(rest); ok {
			if idx < len(args) {
				b.WriteString(args[idx])
			}
			used = true
			i += n
			continue
		}
		if strings.HasPrefix(rest, "{") {
			if end := strings.IndexByte(rest, '}'); end > 1 {
				if v, ok := sub.Vars[rest[1:end]]; ok {
					b.WriteString(v)
					i += end + 1
					continue
				}
			}
		}
		if strings.HasPrefix(rest, "ARGUMENTS") {
			// "$ARGUMENTS[N]": the N-th argument, or as written.
			if idx, n, ok := bracketIndex(rest[len("ARGUMENTS"):]); ok {
				if idx < len(args) {
					b.WriteString(args[idx])
					used = true
				} else {
					b.WriteString(text[i : i+1+len("ARGUMENTS")+n])
				}
				i += len("ARGUMENTS") + n
				continue
			}
			b.WriteString(arguments)
			i += len("ARGUMENTS")
			used = true
			continue
		}
		if numberedAt(text, i) {
			idx := int(text[i+1] - '0')
			if idx < len(args) {
				b.WriteString(args[idx])
				used = true
			} else {
				b.WriteString(text[i : i+2])
			}
			i++
			continue
		}
		b.WriteByte('$')
	}
	return b.String(), used
}

// ArgumentNames reads the frontmatter's "arguments": a list or a
// space-separated string of names; empty and all-digit names are
// dropped, as Claude Code does.
func ArgumentNames(fm Frontmatter) []string {
	var out []string
	for _, v := range fm["arguments"] {
		for _, n := range strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == '\t' || r == ',' }) {
			digits := true
			for _, c := range n {
				digits = digits && c >= '0' && c <= '9'
			}
			if n != "" && !digits {
				out = append(out, n)
			}
		}
	}
	return out
}

// numberedAt reports a "$N" placeholder at text[i] (the "$"), as Claude
// Code 2.1.347 reads it (D347-25, D347-60): one digit, not followed by a
// word character, by "." and a digit ("$1.50") or by "," and exactly
// three digits ("$1,000"), and not after one or two capitals that start
// a word ("ID$1"). Its regex is `\$(\d)(?!\w|\.\d|,\d{3}(?!\d))`, with
// the capitals rule in the code (live 2.1.351: "ABC$1", "aB$1" and
// "_ID$1" are replaced, "A$1", "ID$1" and "ÉA$1" are not).
func numberedAt(text string, i int) bool {
	if i+1 >= len(text) || text[i] != '$' || text[i+1] < '0' || text[i+1] > '9' {
		return false
	}
	digit := func(j int) bool { return j < len(text) && text[j] >= '0' && text[j] <= '9' }
	if n := i + 2; n < len(text) {
		switch {
		case isWordByte(text[n]):
			return false
		case text[n] == '.' && digit(n+1):
			return false
		case text[n] == ',' && digit(n+1) && digit(n+2) && digit(n+3) && !digit(n+4):
			return false
		}
	}
	k := 0
	for k < 3 && i-k-1 >= 0 && text[i-k-1] >= 'A' && text[i-k-1] <= 'Z' {
		k++
	}
	if k == 1 || k == 2 {
		if j := i - k - 1; j < 0 || !isWordByte(text[j]) {
			return false
		}
	}
	return true
}

// bracketIndex parses "[N]" at the start of s: the index and the bytes
// read.
func bracketIndex(s string) (idx, n int, ok bool) {
	if len(s) < 3 || s[0] != '[' {
		return 0, 0, false
	}
	end := strings.IndexByte(s, ']')
	if end < 2 || end > 7 {
		return 0, 0, false
	}
	for _, c := range s[1:end] {
		if c < '0' || c > '9' {
			return 0, 0, false
		}
	}
	idx, _ = strconv.Atoi(s[1:end])
	return idx, end + 1, true
}

func isWordByte(c byte) bool {
	return c == '_' || c >= '0' && c <= '9' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z'
}

// Segment is a piece of a template: literal text, or a shell expansion
// ("!`cmd`" after whitespace or at the start of a line, or a fenced
// block opened by "```!").
type Segment struct {
	Text string
	// Shell is true for an expansion; Text is then the command and Raw
	// the expansion as written.
	Shell bool
	Raw   string
}

// SplitShell splits a template into text and shell-expansion segments.
// It works on the template as written, before any argument is
// substituted, so argument text can never add an expansion.
func SplitShell(body string) []Segment {
	var out []Segment
	text := func(s string) {
		if s == "" {
			return
		}
		if n := len(out); n > 0 && !out[n-1].Shell {
			out[n-1].Text += s
			return
		}
		out = append(out, Segment{Text: s})
	}
	i, start := 0, 0
	lineStart := true
	for i < len(body) {
		// Fenced block: a line "```!" up to the closing "```" line.
		if lineStart && strings.HasPrefix(body[i:], "```!") {
			nl := strings.IndexByte(body[i:], '\n')
			if nl >= 0 && strings.TrimSpace(body[i+4:i+nl]) == "" {
				rest := body[i+nl+1:]
				end, closed := 0, false
				for end < len(rest) {
					eol := strings.IndexByte(rest[end:], '\n')
					line := rest[end:]
					if eol >= 0 {
						line = rest[end : end+eol]
					}
					if strings.TrimSpace(line) == "```" {
						closed = true
						break
					}
					if eol < 0 {
						end = len(rest)
						break
					}
					end += eol + 1
				}
				if closed {
					cmd := strings.TrimRight(rest[:end], "\n")
					stop := i + nl + 1 + end + strings.Index(rest[end:], "```") + 3
					text(body[start:i])
					if strings.TrimSpace(cmd) != "" {
						out = append(out, Segment{Text: cmd, Shell: true, Raw: body[i:stop]})
					}
					i, start, lineStart = stop, stop, false
					continue
				}
			}
		}
		if body[i] == '!' && i+1 < len(body) && body[i+1] == '`' && (i == 0 || body[i-1] == ' ' || body[i-1] == '\t' || body[i-1] == '\n') {
			if end := strings.IndexByte(body[i+2:], '`'); end > 0 && !strings.Contains(body[i+2:i+2+end], "\n") {
				stop := i + 2 + end + 1
				text(body[start:i])
				out = append(out, Segment{Text: body[i+2 : i+2+end], Shell: true, Raw: body[i:stop]})
				i, start, lineStart = stop, stop, false
				continue
			}
		}
		lineStart = body[i] == '\n'
		i++
	}
	text(body[start:])
	return out
}

// ShellFunc runs one shell expansion and returns its output. An error
// aborts the rendering (for example a command the user did not allow).
type ShellFunc func(command string) (string, error)

// ShellFailure is a shell expansion that did not give its output: the
// permission check did not allow it (Check), or the command failed.
// Render words it as Claude Code 2.1.339 does, with the expansion as
// written: `Shell command permission check failed for pattern "<p>":
// <message>` or `Shell command failed for pattern "<p>": <message>`.
type ShellFailure struct {
	Check   bool
	Message string
	// Pattern is the expansion as written (set by Render).
	Pattern string
}

func (e *ShellFailure) Error() string {
	what := "Shell command failed"
	if e.Check {
		what = "Shell command permission check failed"
	}
	return what + ` for pattern "` + e.Pattern + `": ` + e.Message
}

// ShellDisabledPlaceholder replaces each shell expansion of a skill or
// command when the setting disableSkillShellExecution is on (Claude Code
// 2.1.337's text).
const ShellDisabledPlaceholder = "[shell command execution disabled by policy]"

// NoShell is the ShellFunc of disableSkillShellExecution: no command
// runs; every expansion becomes ShellDisabledPlaceholder.
func NoShell(string) (string, error) { return ShellDisabledPlaceholder, nil }

// Render renders a template: arguments are substituted (see
// RenderTemplate) and, when run is not nil, every shell expansion is
// replaced by the output of its command. Arguments are substituted into
// a command before it runs, so what run receives is the exact command.
// With a nil run expansions stay as written.
func Render(body, arguments string, run ShellFunc) (string, error) {
	return RenderWith(body, arguments, RenderOptions{Run: run})
}

// RenderOptions are Render's options: the shell runner, the names of
// the frontmatter's "arguments" and the "${NAME}" variables. Untrusted
// is the untrusted folder the template comes from (Root.Untrusted): no
// command runs, each expansion becomes UntrustedShellText.
type RenderOptions struct {
	Run       ShellFunc
	Names     []string
	Vars      map[string]string
	Untrusted string
	// Piped: the arguments came in on piped input (-p). A shell
	// expansion that reads them runs only when they are one plain word;
	// otherwise it becomes PipedShellText and PipedSkipped is counted
	// (Claude Code 2.1.348, D348-62).
	Piped        bool
	PipedSkipped *int
}

// PipedShellText replaces a shell expansion that reads piped arguments
// (Claude Code 2.1.348's text, captured live from 2.1.351): command is
// the expansion before its arguments were filled in; numbered says it
// has a "$N" placeholder.
func PipedShellText(command string, numbered bool) string {
	t := "[shell command not run: it reads arguments that were piped in, so someone else may have written them. If you need this output, run the command with the shell tool, with the arguments quoted as plain text. Where a placeholder stands outside quotes, keep each argument a separate shell word."
	if numbered {
		t += " Numbered placeholders count from $0, so $1 is the second argument."
	}
	return t + " The command, before its arguments were filled in: " + command + "]"
}

// PipedShellWarning is Claude Code 2.1.348's stderr line when a -p run
// left such an expansion unrun (sxh's name for claude).
func PipedShellWarning(name string) string {
	return "Warning: /" + name + " didn't run a shell command that reads piped text. To run it, pipe nothing in and type only arguments you trust in the prompt: sxh -p \"/" + name + " <arguments>\""
}

// PlainPipedArguments reports piped arguments a shell expansion may
// read: one word of letters, digits and "-_./~%@+:" (live 2.1.351:
// "a/b.c", "~x", "a@b", "ünï" run; "a b", "a*", "a,b", "a=b", "$HOME",
// "it's" and "a\\b" do not).
func PlainPipedArguments(arguments string) bool {
	a := strings.TrimSpace(arguments)
	if a == "" {
		return true
	}
	for _, r := range a {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("-_./~%@+:", r) {
			continue
		}
		return false
	}
	return true
}

// readsArguments reports a template piece with an argument placeholder
// ($ARGUMENTS, $ARGUMENTS[N], $N, a declared name), and whether one is
// numbered ($N).
func readsArguments(text string, sub Substitution) (reads, numbered bool) {
	probe := Substitution{Arguments: "\x00", Names: sub.Names}
	for i := 0; i < 10; i++ {
		probe.Args = append(probe.Args, "\x00")
	}
	out, _ := substitute(text, probe)
	reads = out != text
	for i := 0; i < len(text); i++ {
		if numberedAt(text, i) && (i == 0 || text[i-1] != '\\') {
			numbered = true
		}
	}
	return reads, numbered
}

// UntrustedShellText replaces a shell expansion of a skill or command
// from a folder the session does not trust (Claude Code 2.1.341's text,
// captured live, with sxh's name).
func UntrustedShellText(dir string) string {
	return "[shell command not run: this file is in " + dir + ", a folder this session does not trust. Tell the user this output is missing. To let it run, they can add that folder with /add-dir, or start sxh there and accept the trust dialog, which also trusts the folders below it, except separate git repositories.]"
}

// RenderWith is Render with named arguments and variables.
func RenderWith(body, arguments string, o RenderOptions) (string, error) {
	run := o.Run
	if o.Untrusted != "" {
		text := UntrustedShellText(o.Untrusted)
		run = func(string) (string, error) { return text, nil }
	}
	sub := Substitution{Arguments: arguments, Args: SplitArguments(arguments), Names: o.Names, Vars: o.Vars}
	used := false
	var b strings.Builder
	for _, seg := range SplitShell(body) {
		if !seg.Shell || run == nil {
			src := seg.Text
			if seg.Shell {
				src = seg.Raw
			}
			t, u := substitute(src, sub)
			used = used || u
			b.WriteString(t)
			continue
		}
		if o.Piped && o.Untrusted == "" && !PlainPipedArguments(arguments) {
			if reads, numbered := readsArguments(seg.Text, sub); reads {
				b.WriteString(PipedShellText(seg.Text, numbered))
				used = true
				if o.PipedSkipped != nil {
					*o.PipedSkipped++
				}
				continue
			}
		}
		cmd, u := substitute(seg.Text, sub)
		used = used || u
		out, err := run(cmd)
		if err != nil {
			var sf *ShellFailure
			if errors.As(err, &sf) {
				// Claude Code names the expansion with its arguments in.
				sf.Pattern, _ = substitute(seg.Raw, sub)
			}
			return "", err
		}
		b.WriteString(strings.TrimRight(out, "\n"))
	}
	out := b.String()
	if !used && strings.TrimSpace(arguments) != "" {
		out += "\n\nARGUMENTS: " + arguments // Claude Code keeps the body's own line ends
	}
	return out, nil
}

// HasShellExpansion reports whether a template contains shell
// expansions ("!`cmd`" or a "```!" block).
func HasShellExpansion(body string) bool {
	for _, seg := range SplitShell(body) {
		if seg.Shell {
			return true
		}
	}
	return false
}
