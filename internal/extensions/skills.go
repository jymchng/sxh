package extensions

import (
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/frontyaml"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Skill is a SKILL.md package: a name and description the model always
// sees, and a body loaded on demand.
type Skill struct {
	// Name is the skill's folder name ("<plugin>:<folder>" for a
	// plugin's): what "/name" and the Skill tool run it by. DisplayName
	// is the frontmatter's "name" when it differs and can be shown
	// (displayName); the frontmatter's name, whatever it holds, is among
	// the Aliases, so "/<that name>" and the Skill tool find the skill by
	// it too (Claude Code 2.1.358, live: capture
	// cc-2.1.358/extensions-runtime, cases sk1 to sk3).
	Name        string
	DisplayName string
	Description string
	// NoDescription: the frontmatter gives none (Description is then the
	// body's first line). Claude Code leaves such a skill out of the
	// `skills` of a print run's init.
	NoDescription bool
	WhenToUse     string
	// Compatibility is the frontmatter's "compatibility": what the skill
	// needs from its environment, in the author's words (at most
	// MaxCompatibilityChars). Claude Code 2.1.346 reads the key but, in a
	// session on the person's own computer, puts no line for it in the
	// Skill result (live probe, captures/cc-2.1.346/skill-compatibility).
	Compatibility string
	ArgumentHint  string
	AllowedTools  []string
	// DisallowedTools are the frontmatter's "disallowed-tools": tools the
	// model cannot call while the skill's turn runs.
	DisallowedTools []string
	// Arguments are the frontmatter's argument names ("$<name>").
	Arguments []string
	// Shell is the frontmatter's "shell" ("bash", the default, or
	// "powershell"): what runs the skill's shell expansions.
	Shell string
	// Background is the frontmatter's "background" of a forked skill
	// (nil: the default, true).
	Background *bool
	// Vars are the "${NAME}" values of this rendering (set by the
	// caller: CLAUDE_SESSION_ID and the like).
	Vars  map[string]string
	Model string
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
	// ListNameOnly lists the skill without its description (setting
	// skillOverrides "name-only").
	ListNameOnly bool
	// Override is the skillOverrides value applied to the skill ("" when
	// none).
	Override string
	// Prompt, when set, renders the skill's text instead of Body (a
	// bundled skill composes its text as Claude Code does; no shell
	// expansion).
	Prompt func(arguments string) string
	// ClosedToRepositories: a skill of a repository (the project scope)
	// cannot take this bundled skill's name (Claude Code's
	// isNameClosedToRepositories).
	ClosedToRepositories bool
	// Hooks is the frontmatter's "hooks" (Claude Code's hooks object, as
	// JSON): registered for the session when the skill is invoked.
	Hooks json.RawMessage
	// Untrusted is Root.Untrusted of the skill's folder.
	Untrusted string `json:"-"`
	// Withheld are the allowed-tools the skill declares and a session
	// does not apply, because its managed settings set
	// allowManagedPermissionRulesOnly and the skill is not from a source
	// that keeps its grants there (AllowedTools is then empty).
	Withheld []string `json:"-"`
	// WithheldReason says why: "managed_rules_only" or
	// "personal_config" (CLAUDE_CODE_RESTRICT_PERSONAL_CONFIG).
	WithheldReason string `json:"-"`
	Source         string
	Scope          Scope
	Path           string // the SKILL.md file
	Dir            string // the skill directory (scripts and references live here)
	Body           string
	// MenuDescription is the "/" menu's text of a bundled skill when it
	// differs from Description (what the model reads); Aliases are its
	// other names. A skill of internal/bundledskills has neither file nor
	// Prompt: its prompt is generated per session (extensions module).
	MenuDescription string
	Aliases         []string
	// MCPServer and MCPURI name the MCP server that serves the skill and
	// the address of its SKILL.md (ScopeMCP). Body is empty until the
	// skill is loaded from the server.
	MCPServer string
	MCPURI    string
}

// Bundled reports a skill that ships with sxh.
func (s Skill) Bundled() bool { return s.Scope == ScopeBundled }

// EstimatedTokens approximates the context cost of loading the body
// (bytes/4); the always-on cost is the name and description only.
func (s Skill) EstimatedTokens() int { return (len(s.Body) + 3) / 4 }

// ProjectSkillRoots lists the skill directories of a workspace in
// precedence order (ProjectKindDirs).
func ProjectSkillRoots(workspace string) []Root {
	return ProjectSkillRootsOf(workspace, true)
}

// ProjectSkillRootsOf is ProjectSkillRoots; worktreeFallback false
// leaves out the main checkout's folders.
func ProjectSkillRootsOf(workspace string, worktreeFallback bool) []Root {
	var out []Root
	for _, d := range ProjectKindDirs(workspace, "skills", worktreeFallback) {
		out = append(out, Root{Dir: d.Dir, Scope: ScopeProject, Source: d.Source})
	}
	return out
}

// DirSkillRoots lists the skill directories of one folder (a project
// folder, an additional directory, a nested folder).
func DirSkillRoots(dir string) []Root {
	if dir == "" {
		return nil
	}
	return []Root{
		{Dir: filepath.Join(dir, ".sxh", "skills"), Scope: ScopeProject, Source: SourceSxh},
		{Dir: filepath.Join(dir, ".claude", "skills"), Scope: ScopeProject, Source: SourceClaude},
	}
}

// ManagedSkillRoots lists the managed skill directory of a managed
// settings file: <its folder>/.claude/skills (Claude Code's
// /etc/claude-code/.claude/skills).
func ManagedSkillRoots(managedSettings string) []Root {
	if managedSettings == "" {
		return nil
	}
	return []Root{{Dir: filepath.Join(filepath.Dir(managedSettings), ".claude", "skills"), Scope: ScopeManaged, Source: SourceManaged}}
}

// NestedSkillDirs lists the folders between a file and the workspace
// (the workspace excluded, the nearest first) that hold a skills
// directory: Claude Code loads the skills of a nested folder
// ("packages/web/.claude/skills") once a file under it is in play.
func NestedSkillDirs(workspace, file string) []string {
	workspace, file = filepath.Clean(workspace), filepath.Clean(file)
	var out []string
	for dir := filepath.Dir(file); strings.HasPrefix(dir, workspace+string(filepath.Separator)); dir = filepath.Dir(dir) {
		for _, r := range DirSkillRoots(dir) {
			if st, err := os.Stat(r.Dir); err == nil && st.IsDir() {
				out = append(out, dir)
				break
			}
		}
	}
	return out
}

// SyncedDir is the folder of a skills directory that holds the skills
// synced from claude.ai; Claude Code never reads it as a skill.
const SyncedDir = "synced"

// reservedSkillName reports a name Claude Code refuses to load:
// "anthropic-skills" and everything in that namespace.
func reservedSkillName(name string) bool {
	return name == "anthropic-skills" || strings.HasPrefix(name, "anthropic-skills:")
}

// SkillsDirPluginManifest is the file that makes a folder of a skills
// directory a plugin ("<name>@skills-dir") instead of a skill.
var SkillsDirPluginManifest = filepath.Join(".claude-plugin", "plugin.json")

// SkillsDirPlugins lists the folders of the roots that hold a plugin
// manifest: Claude Code loads each as the plugin "<name>@skills-dir".
func SkillsDirPlugins(roots []Root) []string {
	var out []string
	for _, root := range roots {
		entries, err := os.ReadDir(root.Dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if strings.HasPrefix(e.Name(), ".") || e.Name() == SyncedDir {
				continue
			}
			dir := filepath.Join(root.Dir, e.Name())
			if st, err := os.Stat(filepath.Join(dir, SkillsDirPluginManifest)); err == nil && st.Mode().IsRegular() {
				out = append(out, dir)
			}
		}
	}
	return out
}

// UserSkillRoots lists the skill directories of the user config directory.
func UserSkillRoots(userDir string) []Root {
	if userDir == "" {
		return nil
	}
	return []Root{{Dir: filepath.Join(userDir, "skills"), Scope: ScopeUser, Source: SourceUser}}
}

// DiscoverSkills scans the roots in order for "<dir>/SKILL.md". The
// skill name is the directory name (the frontmatter "name" is its
// display name and an alias); the first root providing a name wins. A
// folder whose name holds a space is offered to the model only: it
// cannot be typed as "/name". The result is sorted by name.
func DiscoverSkills(roots []Root) ([]Skill, []Problem) {
	var out []Skill
	var problems []Problem
	seen := map[string]string{}
	for _, root := range roots {
		if root.Dir == "" {
			continue
		}
		type skillDir struct{ name, dir string }
		var entries []skillDir
		if root.Single != "" {
			entries = []skillDir{{root.Single, root.Dir}}
		} else {
			list, err := os.ReadDir(root.Dir)
			if err != nil {
				continue
			}
			for _, e := range list {
				dir := filepath.Join(root.Dir, e.Name())
				if st, err := os.Stat(dir); err != nil || !st.IsDir() || strings.HasPrefix(e.Name(), ".") || e.Name() == SyncedDir {
					continue
				}
				if _, err := os.Stat(filepath.Join(dir, SkillsDirPluginManifest)); err == nil {
					continue // a plugin "<name>@skills-dir" (SkillsDirPlugins)
				}
				entries = append(entries, skillDir{e.Name(), dir})
			}
		}
		for _, e := range entries {
			dir := e.dir
			p := filepath.Join(dir, "SKILL.md")
			if _, err := os.Stat(p); err != nil {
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
			hooksBlock, herr := frontyaml.Block(doc, "hooks")
			if herr != nil {
				problems = append(problems, Problem{Path: p, Message: herr.Error() + "; the skill's hooks are ignored"})
			}
			name, shown := e.name, strings.TrimSpace(fm.Get("name"))
			modelOnly := false
			if strings.Contains(name, " ") && validName(strings.ReplaceAll(name, " ", "")) {
				modelOnly = true
			} else if !validName(name) {
				problems = append(problems, Problem{Path: p, Message: fmt.Sprintf("invalid skill name %q (no spaces, ':' or '/')", name)})
				continue
			}
			if !displayableName(name) {
				problems = append(problems, Problem{Path: p, Message: fmt.Sprintf("skill name %q refused: it holds a hidden, control or private-use character or an angle bracket; rename it", name)})
				continue
			}
			if reservedSkillName(name) {
				problems = append(problems, Problem{Path: p, Message: fmt.Sprintf("skill name %q is reserved (anthropic-skills)", name)})
				continue
			}
			// The frontmatter's name is held to the same two rules.
			if shown != "" && !displayableName(shown) {
				problems = append(problems, Problem{Path: p, Message: fmt.Sprintf("skill name %q refused: it holds a hidden, control or private-use character or an angle bracket; rename it", shown)})
				continue
			}
			if reservedSkillName(shown) {
				problems = append(problems, Problem{Path: p, Message: fmt.Sprintf("skill name %q is reserved (anthropic-skills)", shown)})
				continue
			}
			if root.Namespace != "" {
				name = root.Namespace + ":" + name
				if shown != "" {
					shown = root.Namespace + ":" + shown
				}
			}
			if prev, dup := seen[name]; dup {
				problems = append(problems, Problem{Path: p, Message: fmt.Sprintf("skill %q is shadowed by %s", name, prev)})
				continue
			}
			s := Skill{
				Name:                   name,
				Description:            scalar(fm, "description"),
				WhenToUse:              fm.Get("when_to_use"),
				Compatibility:          compatibilityOf(fm.Get("compatibility")),
				ArgumentHint:           fm.Get("argument-hint"),
				AllowedTools:           fm.List("allowed-tools"),
				DisallowedTools:        fm.List("disallowed-tools"),
				Arguments:              ArgumentNames(fm),
				Shell:                  strings.ToLower(fm.Get("shell")),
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
				Hooks:                  hooksBlock,
				Untrusted:              root.Untrusted,
			}
			if shown != "" && shown != name {
				s.Aliases = []string{shown}
				if displayName(shown) {
					s.DisplayName = shown
				}
			}
			if modelOnly {
				s.UserInvocable = false
			}
			if s.Untrusted != "" {
				s.AllowedTools, s.Hooks = nil, nil
			}
			if _, set := fm["background"]; set {
				bg := fm.Bool("background", true)
				s.Background = &bg
			}
			switch ctx := strings.ToLower(fm.Get("context")); ctx {
			case "":
			case "fork":
				s.Fork = true
			default:
				problems = append(problems, Problem{Path: p, Message: fmt.Sprintf("context: %q is not supported (only \"fork\"); the skill runs inline", ctx)})
			}
			if s.Description == "" {
				s.NoDescription = true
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

// scalar is a frontmatter value that is one string: a list is not a
// description (Claude Code 2.1.358, live: the body's first line is
// listed instead).
func scalar(fm Frontmatter, key string) string {
	if len(fm[key]) > 1 {
		return ""
	}
	return fm.Get(key)
}

// displayName reports whether a frontmatter name is shown beside the
// skill's own: letters, digits, '.', '-', '_' and ':' (Claude Code
// 2.1.358, live: "Has_Upper", "a.b", "-lead", "ünï", "a:b:c" and "123"
// are shown; names with a space, a tab, '/' or '"' are not).
func displayName(s string) bool {
	if s == "" || !displayableName(s) {
		return false
	}
	for _, r := range s {
		if !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune(".-_:", r) {
			return false
		}
	}
	return true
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
	return SkillPromptOpts(s, arguments, RenderOptions{Run: run})
}

// SkillPromptOpts is SkillPromptWith with render options (Run, Piped,
// PipedSkipped; the skill gives the rest).
func SkillPromptOpts(s Skill, arguments string, o RenderOptions) (string, error) {
	body, err := renderSkill(s, arguments, o)
	if err != nil {
		return "", err
	}
	if s.Dir == "" { // a bundled skill without files
		return fmt.Sprintf("Skill: %s\n\n", s.Name) + body, nil
	}
	return fmt.Sprintf("Skill: %s\nBase directory for this skill: %s\n\n", s.Name, s.Dir) + body, nil
}

// renderSkill is the skill's text: its own Prompt, or the rendered Body.
func renderSkill(s Skill, arguments string, o RenderOptions) (string, error) {
	if s.Prompt != nil {
		return s.Prompt(arguments), nil
	}
	o.Names, o.Vars, o.Untrusted = s.Arguments, s.Vars, s.Untrusted
	return RenderWith(s.Body, arguments, o)
}

// SkillInvocationPrompt is the prompt of a skill the user ran as
// "/name args", as Claude Code 2.1.337 writes it: the base directory
// line, a blank line and the rendered body. The name is not repeated:
// it reaches the model in the command tags of the turn (turn.submit
// {command}).
func SkillInvocationPrompt(s Skill, arguments string, run ShellFunc) (string, error) {
	return SkillInvocationPromptOpts(s, arguments, RenderOptions{Run: run})
}

// SkillInvocationPromptOpts is SkillInvocationPrompt with render
// options (see SkillPromptOpts).
func SkillInvocationPromptOpts(s Skill, arguments string, o RenderOptions) (string, error) {
	body, err := renderSkill(s, arguments, o)
	if err != nil {
		return "", err
	}
	if s.Dir == "" {
		return body, nil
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

// Skill listing limits of Claude Code 2.1.337.
const (
	// DefaultSkillListingMaxDescChars caps one skill's description in the
	// listing (setting skillListingMaxDescChars).
	DefaultSkillListingMaxDescChars = 1536
	// DefaultSkillListingBudgetFraction is the share of the context
	// window, in characters, the listing may take (setting
	// skillListingBudgetFraction).
	DefaultSkillListingBudgetFraction = 0.01
	// SkillListingCharsPerToken converts the window from tokens to
	// characters, as Claude Code does; SkillListingCharsPerTokenNew is
	// its figure for the models from Opus 4.7 on (Claude Code 2.1.358,
	// measured: 1 % of Opus 5.6's 1M window is 30000 characters, of
	// Sonnet 4.5's 200k 8000, of its 1M variant 40000).
	SkillListingCharsPerToken    = 4
	SkillListingCharsPerTokenNew = 3
	// DefaultSkillListingWindow is the window assumed when the model's is
	// unknown (tokens).
	DefaultSkillListingWindow = 200000
)

// Skill overrides (setting skillOverrides), by skill name.
const (
	OverrideOn                = "on"
	OverrideNameOnly          = "name-only"
	OverrideUserInvocableOnly = "user-invocable-only"
	OverrideOff               = "off"
)

// ApplyOverride applies a skillOverrides value to a skill: "name-only"
// lists it without its description, "user-invocable-only" hides it
// from the model (it stays /name), "off" hides it from both. Other
// values ("on", "") leave it as it is.
func (s *Skill) ApplyOverride(v string) {
	switch v {
	case OverrideNameOnly:
		s.ListNameOnly = true
	case OverrideUserInvocableOnly:
		s.DisableModelInvocation = true
	case OverrideOff:
		s.DisableModelInvocation = true
		s.UserInvocable = false
	default:
		return
	}
	s.Override = v
}

// MaxCompatibilityChars is the Agent Skills limit of a skill's
// "compatibility" text.
const MaxCompatibilityChars = 500

// compatibilityOf is a frontmatter "compatibility" value on one line,
// cut to MaxCompatibilityChars.
func compatibilityOf(v string) string {
	v = strings.Join(strings.Fields(v), " ")
	if r := []rune(v); len(r) > MaxCompatibilityChars {
		v = string(r[:MaxCompatibilityChars])
	}
	return v
}

// SkillListingBudget is the listing's budget in characters: the context
// window (tokens; <= 0 means DefaultSkillListingWindow) times
// SkillListingCharsPerToken times fraction (<= 0 means
// DefaultSkillListingBudgetFraction), at least 1.
func SkillListingBudget(windowTokens int64, fraction float64) int {
	return SkillListingBudgetOf(windowTokens, fraction, SkillListingCharsPerToken)
}

// SkillListingBudgetOf is SkillListingBudget at charsPerToken characters
// a token (<= 0 means SkillListingCharsPerToken).
func SkillListingBudgetOf(windowTokens int64, fraction float64, charsPerToken int) int {
	if charsPerToken <= 0 {
		charsPerToken = SkillListingCharsPerToken
	}
	if windowTokens <= 0 {
		windowTokens = DefaultSkillListingWindow
	}
	if fraction <= 0 {
		fraction = DefaultSkillListingBudgetFraction
	}
	b := int(math.Floor(float64(windowTokens) * float64(charsPerToken) * fraction))
	return max(1, b)
}

// ListingOptions bound the skill listing.
type ListingOptions struct {
	// MaxDescChars caps each description (<= 0 means
	// DefaultSkillListingMaxDescChars); a longer one is cut to
	// MaxDescChars-1 characters and "…".
	MaxDescChars int
	// Budget is the listing's size in characters (<= 0: no budget).
	Budget int
	// Priority ranks a skill when the listing is over budget: the
	// descriptions of the highest ranked skills are kept first (Claude
	// Code's usage score, SkillUsageScore). Nil ranks every skill the
	// same, which keeps descriptions in listing order.
	Priority func(Skill) float64
}

// SkillUsageScore is Claude Code 2.1.337's rank of a skill by its use
// (`y6r`): the number of runs times a weight that halves every seven
// days since the last one, never under 0.1. A skill never run scores 0.
func SkillUsageScore(usageCount int, lastUsed, now time.Time) float64 {
	if usageCount <= 0 {
		return 0
	}
	days := now.Sub(lastUsed).Hours() / 24
	return float64(usageCount) * math.Max(math.Pow(0.5, days/7), 0.1)
}

// SkillListing renders the skill lines of the listing as Claude Code
// 2.1.337 does (`O_o`): "- <name>: <description>" per skill the model
// may load ("- <name>" for a name-only override), joined by newlines.
// When the lines exceed the budget no skill is dropped. Bundled skills
// and name-only lines stay as they are; the other descriptions are kept
// whole by rank (`W2e`: highest Priority first, listing order among
// equals) while they fit in what is left, and the remaining skills are
// listed by name only. over reports that the budget was exceeded.
func SkillListing(skills []Skill, o ListingOptions) (listing string, over bool) {
	maxDesc := o.MaxDescChars
	if maxDesc <= 0 {
		maxDesc = DefaultSkillListingMaxDescChars
	}
	type entry struct {
		nameOnly, full string
		fixed          bool
		priority       float64
	}
	var entries []entry
	total := 0
	// A display name is shown as "<name> (<display name>)" unless it is
	// the name of another entry or a display name already shown.
	taken := map[string]bool{}
	for _, s := range skills {
		taken[s.Name] = true
	}
	for _, s := range skills {
		if s.DisableModelInvocation {
			continue
		}
		head := "- " + s.Name
		if s.DisplayName != "" && !taken[s.DisplayName] {
			taken[s.DisplayName] = true
			head += " (" + s.DisplayName + ")"
		}
		e := entry{nameOnly: head, full: head, fixed: s.ListNameOnly}
		if !s.ListNameOnly {
			e.full = head + ": " + listingDescription(s, maxDesc)
			// Claude Code never shortens a bundled skill's line.
			e.fixed = s.Scope == ScopeBundled || s.Source == SourceBundled
			if o.Priority != nil && !e.fixed {
				e.priority = o.Priority(s)
			}
		}
		entries = append(entries, e)
		total += utf8.RuneCountInString(e.full)
	}
	if len(entries) == 0 {
		return "", false
	}
	total += len(entries) - 1
	lines := make([]string, len(entries))
	for i, e := range entries {
		lines[i] = e.full
	}
	if o.Budget <= 0 || total <= o.Budget {
		return strings.Join(lines, "\n"), false
	}
	// Over budget: every skill keeps its name; the descriptions that
	// may be dropped are added by rank while they fit in what is left.
	used := len(entries) - 1
	var open []int
	for i, e := range entries {
		if e.fixed {
			used += utf8.RuneCountInString(e.full)
			continue
		}
		used += utf8.RuneCountInString(e.nameOnly)
		lines[i] = e.nameOnly
		open = append(open, i)
	}
	sort.SliceStable(open, func(a, b int) bool { return entries[open[a]].priority > entries[open[b]].priority })
	left := o.Budget - used
	for _, i := range open {
		e := entries[i]
		if cost := utf8.RuneCountInString(e.full) - utf8.RuneCountInString(e.nameOnly); cost <= left {
			lines[i] = e.full
			left -= cost
		}
	}
	return strings.Join(lines, "\n"), true
}

// listingDescription is a skill's listing text: its description, " - "
// and its when_to_use when it has one, on one line, cut to maxDesc
// characters. A bundled skill's text is listed as written: Claude Code
// 2.1.339 keeps the line breaks of claude-api's description.
func listingDescription(s Skill, maxDesc int) string {
	desc := s.Description
	if s.WhenToUse != "" {
		desc += " - " + s.WhenToUse
	}
	if s.Scope != ScopeBundled && s.Source != SourceBundled {
		desc = strings.Join(strings.Fields(desc), " ")
	}
	if r := []rune(desc); len(r) > maxDesc {
		desc = string(r[:maxDesc-1]) + "…"
	}
	return desc
}

// SkillIndexHead opens the skill listing: Claude Code 2.1.337's
// heading of the list.
const SkillIndexHead = "The following skills are available for use with the Skill tool:\n\n"

// SkillIndex renders the system-prompt section listing the skills the
// model may load ("" when there are none); see SkillListing.
func SkillIndex(skills []Skill, o ListingOptions) string {
	listing, _ := SkillListing(skills, o)
	if listing == "" {
		return ""
	}
	return SkillIndexHead + listing + "\n"
}
