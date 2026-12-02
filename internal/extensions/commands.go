package extensions

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Scope says where an extension was found.
type Scope string

const (
	ScopeUser    Scope = "user"    // the user's sxh config directory
	ScopeProject Scope = "project" // inside the workspace (trusted workspaces only)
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
}

// Command is a custom slash command template.
type Command struct {
	Name         string
	Description  string
	ArgumentHint string
	AllowedTools []string
	Model        string
	Kind         Kind
	Source       string
	Scope        Scope
	Path         string
	Body         string
}

// Problem reports a file that could not be loaded or was shadowed.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// ProjectCommandRoots lists the command directories of a workspace in
// precedence order.
func ProjectCommandRoots(workspace string) []Root {
	if workspace == "" {
		return nil
	}
	return []Root{
		{Dir: filepath.Join(workspace, ".sxh", "commands"), Scope: ScopeProject, Source: SourceSxh},
		{Dir: filepath.Join(workspace, ".claude", "commands"), Scope: ScopeProject, Source: SourceClaude},
	}
}

// UserCommandRoots lists the command directories of the user config
// directory (for example ~/.config/sxh).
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
		if root.Dir == "" {
			continue
		}
		if st, err := os.Stat(root.Dir); err != nil || !st.IsDir() {
			continue
		}
		var files []string
		_ = filepath.WalkDir(root.Dir, func(p string, d fs.DirEntry, err error) error {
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
		})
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

// RenderTemplate substitutes "$ARGUMENTS" with the raw argument string
// and "$1".."$9" with the positional arguments (missing ones become
// empty). When the template has no placeholder and arguments were
// given, they are appended as a final "ARGUMENTS: ..." line so they are
// never dropped silently. "!`cmd`" shell expansion is NOT performed: the
// text stays literal.
func RenderTemplate(body, arguments string) string {
	args := SplitArguments(arguments)
	used := false
	var b strings.Builder
	for i := 0; i < len(body); i++ {
		if body[i] != '$' {
			b.WriteByte(body[i])
			continue
		}
		rest := body[i+1:]
		if strings.HasPrefix(rest, "ARGUMENTS") {
			b.WriteString(arguments)
			i += len("ARGUMENTS")
			used = true
			continue
		}
		if len(rest) > 0 && rest[0] >= '1' && rest[0] <= '9' && (len(rest) == 1 || rest[1] < '0' || rest[1] > '9') {
			if n := int(rest[0] - '1'); n < len(args) {
				b.WriteString(args[n])
			}
			i++
			used = true
			continue
		}
		b.WriteByte('$')
	}
	out := b.String()
	if !used && strings.TrimSpace(arguments) != "" {
		out = strings.TrimRight(out, "\n") + "\n\nARGUMENTS: " + arguments
	}
	return out
}

// HasShellExpansion reports whether a template contains "!`cmd`"
// expansions, which sxh leaves literal (known gap).
func HasShellExpansion(body string) bool {
	return strings.Contains(body, "!`")
}
