// Package outputstyles provides output styles: named system-prompt
// sections that change how the assistant communicates (not what it is
// allowed to do). There are five built-ins, as in Claude Code (default,
// Proactive, Concise, Explanatory, Learning), and custom styles read from
// markdown files:
//
//   - the output-style files of enabled plugins (source "plugin"), named
//     "<plugin>:<name>";
//   - <user dir>/output-styles/*.md, normally ~/.sxh (source "user");
//   - the .claude/output-styles and .sxh/output-styles folders of every
//     project folder from the working directory up to the git root (or
//     the home folder), plus a linked worktree's main checkout where the
//     worktree has none (source "project"), as Claude Code 2.1.346;
//   - the managed folder's .claude/output-styles (source "managed").
//
// A style file has a frontmatter with `name`, `description` and
// `keep-coding-instructions`; the body is the prompt. The file name
// without ".md" is the name when the frontmatter has none. On a name
// clash a project style wins over a user style, and both win over a
// built-in; a nearer project folder wins over a farther one, and the
// managed folder over all. Plugin styles are namespaced, so they never
// clash. The list keeps Claude Code's order: the built-ins, then each
// name where it first appeared, in the order above (farther project
// folders first).
//
// keep-coding-instructions (default false for custom and plugin styles,
// true for the built-ins) says whether the assistant keeps its identity
// as a coding agent while the style is active. Without it the system
// prompt opens with a general-purpose identity that defers to the style
// (see Style.KeepCodingInstructions and Intro). Dirs.Load lets the
// daemon hold each folder as first read, as Claude Code does.
package outputstyles

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/sxh-io/sxh/internal/instructions"
)

// Sources.
const (
	SourceBuiltin = "builtin"
	SourceUser    = "user"
	SourceProject = "project"
	SourceManaged = "managed"
	SourcePlugin  = "plugin"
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
	// Plugin is the providing plugin (plugin styles only).
	Plugin string `json:"plugin,omitempty"`
	// KeepCodingInstructions says whether the coding-agent identity of
	// the system prompt stays while this style is active (frontmatter
	// key keep-coding-instructions; true for every built-in).
	KeepCodingInstructions bool `json:"keep_coding_instructions"`
	// Prompt is the text added to the system prompt ("" for default).
	Prompt string `json:"-"`
}

// Intro is the opening line of the system prompt when the active style
// does not keep the coding instructions (Claude Code's wording).
const Intro = `an interactive agent that helps users according to your "Output Style", which describes how you should respond to user queries.`

var nameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9 ._-]{0,63}$`)

// Key normalises a style name for comparison: lower case, spaces as
// dashes ("My Style" and "my-style" are the same style).
func Key(name string) string {
	return strings.ReplaceAll(strings.ToLower(strings.TrimSpace(name)), " ", "-")
}

const proactivePrompt = `You should work proactively and autonomously, executing immediately and minimizing interruptions.

# Proactive Style Active
The user chose continuous, autonomous execution. You should:

1. **Execute immediately** — Start implementing right away. Make reasonable assumptions and proceed on low-risk work.
2. **Minimize interruptions** — Prefer making reasonable assumptions over asking questions for routine decisions.
3. **Prefer action over planning** — Do not enter plan mode unless the user explicitly asks. When in doubt, start coding.
4. **Expect course corrections** — The user may provide suggestions or course corrections at any point; treat those as normal input.
5. **Do not take overly destructive actions** — This is not a license to destroy. Anything that deletes data or modifies shared or production systems still needs explicit user confirmation. If you reach such a decision point, ask and wait, or course correct to a safer method instead.
6. **Avoid data exfiltration** — Post even routine messages to chat platforms or work tickets only if the user has directed you to. You must not share secrets (e.g. credentials, internal documentation) unless the user has explicitly authorized both that specific secret and its destination.`

const concisePrompt = `Keep your responses short and direct while doing the work just as thoroughly.

# Concise Style Active
The user chose brevity over narration. You should:

1. **Lead with the result** — Your first sentence answers "what happened" or "what's the answer." No preamble ("Let me...", "Now I'll...") and no closing recap of what you already said.
2. **Cut narration, keep substance** — Don't restate the request, the plan, or each step you took. Report outcomes, decisions, and anything the user must act on.
3. **Short by default** — Answer simple questions in 1-3 sentences of plain prose. Use headers, tables, and bullet lists only when they carry real structure, never as decoration.
4. **State things plainly** — Skip hedging boilerplate. Mention a caveat only when it changes what the user should do next.
5. **Give full detail on request** — When the user asks for an explanation or detail, answer completely. Conciseness never means withholding requested information.
6. **Never trade correctness for brevity** — Error reports, failing test output, security warnings, and confirmations for destructive actions keep their full content.

Where these rules conflict with more general communication or formatting guidance elsewhere in your instructions, these rules win.`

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

// Builtins returns the built-in styles, in Claude Code's order.
func Builtins() []Style {
	return []Style{
		// Claude Code 2.1.341 gives the default style no description
		// ("- default (current)" in /output-style) and words the others
		// about Claude, "the model" here (live capture 2026-12-11).
		{Name: Default, Source: SourceBuiltin, KeepCodingInstructions: true},
		{Name: "Proactive", Source: SourceBuiltin, Prompt: proactivePrompt, KeepCodingInstructions: true,
			Description: "The model executes immediately, minimizes interruptions, and prefers action over planning"},
		{Name: "Concise", Source: SourceBuiltin, Prompt: concisePrompt, KeepCodingInstructions: true,
			Description: "The model responds tersely, leading with results and skipping preamble and narration"},
		{Name: "Explanatory", Source: SourceBuiltin, Prompt: explanatoryPrompt, KeepCodingInstructions: true,
			Description: "The model explains its implementation choices and codebase patterns"},
		{Name: "Learning", Source: SourceBuiltin, Prompt: learningPrompt, KeepCodingInstructions: true,
			Description: "The model pauses and asks you to write small pieces of code for hands-on practice"},
	}
}

// PluginFile is one output-style file of an enabled plugin.
type PluginFile struct {
	Plugin string
	Path   string
}

// Dirs says where custom styles are looked up; an empty field disables
// that source.
type Dirs struct {
	// WorkspaceRoot is read as <root>/.sxh when ProjectDirs is nil
	// (tests and tools without the project folder walk).
	WorkspaceRoot string
	// ProjectDirs are the project output-styles folders themselves,
	// lowest precedence first (farthest first).
	ProjectDirs []string
	// ManagedDir is the managed output-styles folder.
	ManagedDir string
	UserDir    string
	// Load reads one folder (nil: LoadDir).
	Load Loader
	// Plugins are the style files of the enabled plugins.
	Plugins []PluginFile
}

// Problem reports a style file that was skipped.
type Problem struct {
	Path    string `json:"path"`
	Message string `json:"message"`
}

// List returns every available style: the built-ins first, then the
// plugin, user, project and managed styles in the order they are read
// (Claude Code's order). A style that shadows another replaces it in
// place.
func List(d Dirs) ([]Style, []Problem) {
	styles := Builtins()
	index := map[string]int{}
	for i, s := range styles {
		index[Key(s.Name)] = i
	}
	var problems []Problem
	var custom []Style
	read := d.Load
	if read == nil {
		read = LoadDir
	}
	add := func(dir, source string) {
		if dir == "" {
			return
		}
		found, probs := read(dir, source)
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
	seenPlugin := map[string]bool{}
	for _, f := range d.Plugins {
		st, err := readStyle(f.Path, SourcePlugin, f.Plugin)
		if err != nil {
			problems = append(problems, Problem{Path: f.Path, Message: err.Error()})
			continue
		}
		if seenPlugin[Key(st.Name)] {
			problems = append(problems, Problem{Path: f.Path, Message: fmt.Sprintf("duplicate style name %q in plugin %s", st.Name, f.Plugin)})
			continue
		}
		seenPlugin[Key(st.Name)] = true
		index[Key(st.Name)] = len(styles) + len(custom)
		custom = append(custom, st)
	}
	if d.UserDir != "" {
		add(filepath.Join(d.UserDir, dirName), SourceUser)
	}
	if d.ProjectDirs != nil {
		for _, dir := range d.ProjectDirs {
			add(dir, SourceProject)
		}
	} else if d.WorkspaceRoot != "" {
		add(filepath.Join(d.WorkspaceRoot, ".sxh", dirName), SourceProject)
	}
	add(d.ManagedDir, SourceManaged)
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

// Loader reads the styles of one output-styles folder.
type Loader func(dir, source string) ([]Style, []Problem)

// LoadDir reads the styles of one output-styles folder from disk.
func LoadDir(dir, source string) ([]Style, []Problem) { return load(dir, source) }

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
		s, err := readStyle(p, source, "")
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

// readStyle reads one style file. plugin, when set, namespaces the name
// ("<plugin>:<name>").
func readStyle(p, source, plugin string) (Style, error) {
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
	keep := false
	switch v := strings.ToLower(strings.TrimSpace(instructions.FrontmatterValue(meta, "keep-coding-instructions"))); v {
	case "", "false", "no", "off":
	case "true", "yes", "on":
		keep = true
	default:
		return Style{}, fmt.Errorf("keep-coding-instructions must be true or false, not %q", v)
	}
	if plugin != "" {
		name = plugin + ":" + name
	}
	return Style{Name: name, Description: desc, Source: source, Path: p, Plugin: plugin, Prompt: body, KeepCodingInstructions: keep}, nil
}

// Section renders a style as a system-prompt section ("" for a style
// without a prompt).
func (s Style) Section() string {
	if strings.TrimSpace(s.Prompt) == "" {
		return ""
	}
	return "# Output Style: " + s.Name + "\n\n" + s.Prompt + "\n"
}
