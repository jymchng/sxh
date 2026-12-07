package extensions

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Skill is a SKILL.md package: a name and description the model always
// sees, and a body loaded on demand.
type Skill struct {
	Name         string
	Description  string
	WhenToUse    string
	ArgumentHint string
	AllowedTools []string
	Model        string
	// Effort is the reasoning effort while the skill is active ("" keeps
	// the session's).
	Effort string
	// Fork is true for "context: fork": the skill runs in a subagent and
	// only its result returns to the conversation. Agent names the
	// subagent type ("" = general-purpose).
	Fork  bool
	Agent string
	// Paths are glob patterns: when set, the model is offered the skill
	// only once a file matching one of them is in play in the session.
	// The user can always run it as /name.
	Paths []string
	// DisableModelInvocation hides the skill from the model's list (it
	// stays invocable by the user as /name).
	DisableModelInvocation bool
	// UserInvocable is false when the skill must not appear as a slash
	// command.
	UserInvocable bool
	Source        string
	Scope         Scope
	Path          string // the SKILL.md file
	Dir           string // the skill directory (scripts and references live here)
	Body          string
}

// EstimatedTokens approximates the context cost of loading the body
// (bytes/4); the always-on cost is the name and description only.
func (s Skill) EstimatedTokens() int { return (len(s.Body) + 3) / 4 }

// ProjectSkillRoots lists the skill directories of a workspace in
// precedence order.
func ProjectSkillRoots(workspace string) []Root {
	if workspace == "" {
		return nil
	}
	return []Root{
		{Dir: filepath.Join(workspace, ".sxh", "skills"), Scope: ScopeProject, Source: SourceSxh},
		{Dir: filepath.Join(workspace, ".claude", "skills"), Scope: ScopeProject, Source: SourceClaude},
	}
}

// UserSkillRoots lists the skill directories of the user config directory.
func UserSkillRoots(userDir string) []Root {
	if userDir == "" {
		return nil
	}
	return []Root{{Dir: filepath.Join(userDir, "skills"), Scope: ScopeUser, Source: SourceUser}}
}

// DiscoverSkills scans the roots in order for "<dir>/SKILL.md". The
// skill name is the frontmatter "name" (default: the directory name);
// the first root providing a name wins. The result is sorted by name.
func DiscoverSkills(roots []Root) ([]Skill, []Problem) {
	var out []Skill
	var problems []Problem
	seen := map[string]string{}
	for _, root := range roots {
		if root.Dir == "" {
			continue
		}
		entries, err := os.ReadDir(root.Dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			dir := filepath.Join(root.Dir, e.Name())
			if st, err := os.Stat(dir); err != nil || !st.IsDir() || strings.HasPrefix(e.Name(), ".") {
				continue
			}
			p := filepath.Join(dir, "SKILL.md")
			if _, err := os.Stat(p); err != nil {
				continue
			}
			doc, err := readCapped(p)
			if err != nil {
				problems = append(problems, Problem{Path: p, Message: err.Error()})
				continue
			}
			fm, body := ParseFrontmatter(doc)
			name := fm.Get("name")
			if name == "" {
				name = e.Name()
			}
			if !validName(name) {
				problems = append(problems, Problem{Path: p, Message: fmt.Sprintf("invalid skill name %q (no spaces, ':' or '/')", name)})
				continue
			}
			if root.Namespace != "" {
				name = root.Namespace + ":" + name
			}
			if prev, dup := seen[name]; dup {
				problems = append(problems, Problem{Path: p, Message: fmt.Sprintf("skill %q is shadowed by %s", name, prev)})
				continue
			}
			s := Skill{
				Name:                   name,
				Description:            fm.Get("description"),
				WhenToUse:              fm.Get("when_to_use"),
				ArgumentHint:           fm.Get("argument-hint"),
				AllowedTools:           fm.List("allowed-tools"),
				Model:                  fm.Get("model"),
				Effort:                 strings.ToLower(fm.Get("effort")),
				Agent:                  fm.Get("agent"),
				Paths:                  fm.List("paths"),
				DisableModelInvocation: fm.Bool("disable-model-invocation", false),
				UserInvocable:          fm.Bool("user-invocable", true),
				Source:                 root.Source,
				Scope:                  root.Scope,
				Path:                   p,
				Dir:                    dir,
				Body:                   body,
			}
			switch ctx := strings.ToLower(fm.Get("context")); ctx {
			case "":
			case "fork":
				s.Fork = true
			default:
				problems = append(problems, Problem{Path: p, Message: fmt.Sprintf("context: %q is not supported (only \"fork\"); the skill runs inline", ctx)})
			}
			if s.Description == "" {
				s.Description = firstLine(body)
				problems = append(problems, Problem{Path: p, Message: "skill has no description; the model cannot tell when to use it"})
			}
			seen[name] = p
			out = append(out, s)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, problems
}

// SkillPrompt is the text given to the model when a skill is loaded,
// either by the skill tool or by "/name" invocation.
func SkillPrompt(s Skill, arguments string) string {
	out, _ := SkillPromptWith(s, arguments, nil)
	return out
}

// SkillPromptWith is SkillPrompt with the skill's shell expansions run
// by run (see Render).
func SkillPromptWith(s Skill, arguments string, run ShellFunc) (string, error) {
	body, err := Render(s.Body, arguments, run)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Skill: %s\nBase directory for this skill: %s\n\n", s.Name, s.Dir) + body, nil
}

// SkillInvocationPrompt is the prompt of a skill the user ran as
// "/name args", as Claude Code 2.1.337 writes it: the base directory
// line, a blank line and the rendered body. The name is not repeated:
// it reaches the model in the command tags of the turn (turn.submit
// {command}).
func SkillInvocationPrompt(s Skill, arguments string, run ShellFunc) (string, error) {
	body, err := Render(s.Body, arguments, run)
	if err != nil {
		return "", err
	}
	return "Base directory for this skill: " + s.Dir + "\n\n" + body, nil
}

// MatchesPath reports whether a workspace-relative path (slashes)
// activates the skill: it has no paths, or one of its globs matches.
// match is the glob matcher ("**" spans directories).
func (s Skill) MatchesPath(rel string, match func(pattern, name string) bool) bool {
	if len(s.Paths) == 0 {
		return true
	}
	for _, g := range s.Paths {
		if match(strings.TrimPrefix(g, "./"), rel) {
			return true
		}
	}
	return false
}

// SkillIndex renders the system-prompt section listing the skills the
// model may load ("" when there are none). maxBytes bounds the section;
// entries that do not fit are counted in a trailing line.
func SkillIndex(skills []Skill, maxBytes int) string {
	var b strings.Builder
	n, omitted := 0, 0
	for _, s := range skills {
		if s.DisableModelInvocation {
			continue
		}
		desc := s.Description
		if s.WhenToUse != "" {
			desc += " " + s.WhenToUse
		}
		desc = strings.Join(strings.Fields(desc), " ")
		if len(desc) > 500 {
			desc = desc[:500] + "…"
		}
		line := fmt.Sprintf("- %s: %s\n", s.Name, desc)
		if maxBytes > 0 && b.Len()+len(line) > maxBytes {
			omitted++
			continue
		}
		b.WriteString(line)
		n++
	}
	if n == 0 && omitted == 0 {
		return ""
	}
	head := "# Skills\n\nSkills are packaged instructions for specific kinds of task. When a task matches a skill below, call the `skill` tool with its name BEFORE doing the task; the tool returns the skill's instructions and its directory. Do not guess a skill's content.\n\n"
	tail := ""
	if omitted > 0 {
		tail = fmt.Sprintf("(%d more skills omitted from this list for size)\n", omitted)
	}
	return head + b.String() + tail
}
