// Package outputstyles provides output styles: named system-prompt
// sections that change how the assistant communicates (not what it is
// allowed to do). There are three built-ins (default, explanatory,
// learning) and custom styles read from markdown files:
//
//   - <workspace root>/.sxh/output-styles/*.md (source "project");
//   - <user dir>/output-styles/*.md, normally ~/.config/sxh (source "user").
//
// A style file has a frontmatter with `name` and `description`; the body
// is the prompt. The file name without ".md" is the name when the
// frontmatter has none. On a name clash a project style wins over a user
// style, and both win over a built-in. Styles are read from disk on every
// lookup, so an edited file applies from the next model call.
package outputstyles

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/instructions"
)

// Sources.
const (
	SourceBuiltin = "builtin"
	SourceUser    = "user"
	SourceProject = "project"
)

// Default is the name of the style that adds nothing to the prompt.
const Default = "default"

// Limits.
const (
	MaxPromptBytes = 32 << 10
	maxStyleFiles  = 100
	dirName        = "output-styles"
)

// Style is one output style.
type Style struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Source      string `json:"source"`
	// Path is the style's file (custom styles only).
	Path string `json:"path,omitempty"`
	// Prompt is the text added to the system prompt ("" for default).
	Prompt string `json:"-"`
}

var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,63}$`)

// Key normalises a style name for comparison: lower case, spaces as
// dashes ("My Style" and "my-style" are the same style).
func Key(name string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), " ", "-")
}

const explanatoryPrompt = `You are in the "explanatory" output style. Besides completing the task, help the user understand the codebase and the choices you make.

Before and after writing code, give brief educational insights about implementation choices, using this format:

★ Insight ─────────────────────────────────────
[2-3 key points that explain why the code is written this way]
─────────────────────────────────────────────────

Focus on insights that are specific to this codebase or to the code you just wrote, not on general programming concepts. Do not wait until the end to share them; give them while you work. You may be longer than usual, but stay focused on the task.`

const learningPrompt = `You are in the "learning" output style. Besides completing the task, help the user learn by doing: ask them to write small, meaningful pieces of the code themselves.

Ask for a human contribution of 2 to 10 lines when a piece involves a design decision (error handling, data structure, trade-off), business logic with several valid approaches, or a key algorithm. Do not ask for boilerplate or trivial code. To ask:

1. Prepare the surrounding code first, and put a ` + "`TODO(human)`" + ` marker exactly where the contribution goes. Have exactly one such marker in the code at a time.
2. Then write a request in this format and stop, waiting for the user:

● Learn by Doing
Context: [what is built and why this decision matters]
Your Task: [the function or section to write, naming the file and the TODO(human) marker]
Guidance: [trade-offs and constraints to consider]

After the user contributes, share one insight that connects their code to broader patterns, without praise or repetition. Also give short educational insights as you work, in this format:

★ Insight ─────────────────────────────────────
[2-3 key points specific to this codebase]
─────────────────────────────────────────────────`

// Builtins returns the built-in styles.
func Builtins() []Style {
	return []Style{
		{Name: Default, Source: SourceBuiltin,
			Description: "Complete tasks efficiently with concise responses"},
		{Name: "explanatory", Source: SourceBuiltin, Prompt: explanatoryPrompt,
			Description: "Explain implementation choices and codebase patterns while working"},
		{Name: "learning", Source: SourceBuiltin, Prompt: learningPrompt,
			Description: "Pause and ask you to write small pieces of code for hands-on practice"},
	}
}

// Dirs says where custom styles are looked up; an empty field disables
// that source.
type Dirs struct {
	WorkspaceRoot string
	UserDir       string
}

// Problem reports a style file that was skipped.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// List returns every available style: the built-ins first (default,
// explanatory, learning), then custom styles by name. A custom style
// that shadows another replaces it in place.
func List(d Dirs) ([]Style, []Problem) {
	styles := Builtins()
	index := map[string]int{}
	for i, s := range styles {
		index[Key(s.Name)] = i
	}
	var problems []Problem
	var custom []Style
	add := func(dir, source string) {
		if dir == "" {
			return
		}
		found, probs := load(filepath.Join(dir, dirName), source)
		problems = append(problems, probs...)
		for _, s := range found {
			k := Key(s.Name)
			if i, ok := index[k]; ok {
				if i < len(styles) {
					styles[i] = s
				} else {
					custom[i-len(styles)] = s
				}
				continue
			}
			index[k] = len(styles) + len(custom)
			custom = append(custom, s)
		}
	}
	add(d.UserDir, SourceUser)
	if d.WorkspaceRoot != "" {
		add(filepath.Join(d.WorkspaceRoot, ".sxh"), SourceProject)
	}
	sort.SliceStable(custom, func(i, j int) bool { return Key(custom[i].Name) < Key(custom[j].Name) })
	if problems == nil {
		problems = []Problem{}
	}
	return append(styles, custom...), problems
}

// Get looks a style up by name (see Key).
func Get(d Dirs, name string) (Style, bool) {
	k := Key(name)
	if k == "" {
		k = Default
	}
	styles, _ := List(d)
	for _, s := range styles {
		if Key(s.Name) == k {
			return s, true
		}
	}
	return Style{}, false
}

// load reads the styles of one directory.
func load(dir, source string) ([]Style, []Problem) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, nil
	}
	var out []Style
	var problems []Problem
	seen := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(strings.ToLower(e.Name()), ".md") {
			continue
		}
		p := filepath.Join(dir, e.Name())
		if len(out) >= maxStyleFiles {
			problems = append(problems, Problem{Path: p, Message: fmt.Sprintf("more than %d style files; the rest are ignored", maxStyleFiles)})
			break
		}
		s, err := readStyle(p, source)
		if err != nil {
			problems = append(problems, Problem{Path: p, Message: err.Error()})
			continue
		}
		if Key(s.Name) == Default {
			problems = append(problems, Problem{Path: p, Message: `the name "default" is reserved for the built-in style`})
			continue
		}
		if seen[Key(s.Name)] {
			problems = append(problems, Problem{Path: p, Message: fmt.Sprintf("duplicate style name %q in this directory", s.Name)})
			continue
		}
		seen[Key(s.Name)] = true
		out = append(out, s)
	}
	return out, problems
}

func readStyle(p, source string) (Style, error) {
	info, err := os.Lstat(p)
	if err != nil {
		return Style{}, err
	}
	if !info.Mode().IsRegular() {
		return Style{}, fmt.Errorf("not a regular file")
	}
	f, err := os.Open(p)
	if err != nil {
		return Style{}, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, MaxPromptBytes+4096+1))
	if err != nil {
		return Style{}, err
	}
	if strings.ContainsRune(string(data), 0) {
		return Style{}, fmt.Errorf("the file looks binary")
	}
	meta, body := instructions.ParseFrontmatter(strings.ToValidUTF8(string(data), "\uFFFD"))
	body = strings.TrimSpace(body)
	if len(body) > MaxPromptBytes {
		return Style{}, fmt.Errorf("the prompt exceeds %d bytes", MaxPromptBytes)
	}
	if body == "" {
		return Style{}, fmt.Errorf("the style has no prompt text")
	}
	name := strings.TrimSpace(instructions.FrontmatterValue(meta, "name"))
	if name == "" {
		name = strings.TrimSuffix(filepath.Base(p), filepath.Ext(p))
	}
	if !nameRE.MatchString(name) {
		return Style{}, fmt.Errorf("invalid style name %q (letters, digits, space, dot, dash and underscore; at most 64 characters)", name)
	}
	desc := strings.Join(strings.Fields(instructions.FrontmatterValue(meta, "description")), " ")
	if len(desc) > 300 {
		desc = strings.ToValidUTF8(desc[:300], "") + "…"
	}
	return Style{Name: name, Description: desc, Source: source, Path: p, Prompt: body}, nil
}

// Section renders a style as a system-prompt section ("" for a style
// without a prompt).
func (s Style) Section() string {
	if strings.TrimSpace(s.Prompt) == "" {
		return ""
	}
	return "# Output style: " + s.Name + "\n\n" + s.Prompt + "\n"
}
