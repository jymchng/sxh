// Package agents holds the daemon-side subagent building blocks that do
// not depend on the application layer: agent definition files
// (frontmatter + system prompt), their discovery with the workspace trust
// gate, the model-visible completion notice of a child, and the session
// tree shape. The application module (internal/application/agents.go)
// wires them to sessions, turns and events.
package agents

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/frontyaml"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/ccprompt"
)

// Sources of an agent definition, by decreasing precedence (the
// session's --agents JSON, SourceFlag, ranks between managed and
// project; plugin agents between user and built-in).
const (
	SourceManaged = "managed" // <managed settings folder>/.claude/agents, every workspace
	SourceProject = "project" // <workspace>/.sxh/agents or .claude/agents (trusted workspaces only)
	SourceUser    = "user"    // ~/.sxh/agents
	SourceBuiltin = "builtin"
	// SourceRegistered: a type a plugin registered ($.agent.register).
	SourceRegistered = "registered"
)

// GeneralPurpose is the name of the built-in default agent type.
const GeneralPurpose = "general-purpose"

// Fork is the Agent tool's subagent_type that forks the calling agent:
// the child inherits the caller's whole conversation, model and effort
// (Claude Code 2.1.337's "fork").
const Fork = "fork"

// MaxDefinitionBytes bounds one definition file.
const MaxDefinitionBytes = 256 << 10

// Definition is one agent type a `task` tool call can select.
type Definition struct {
	// Name is the subagent_type value (lowercase letters, digits, "-", "_").
	Name string `json:"name"`
	// Hooks is the frontmatter's "hooks" (Claude Code's hooks object, as
	// JSON): they run in the agent's sessions, Stop as SubagentStop.
	Hooks json.RawMessage `json:"hooks,omitempty"`
	// Description tells the model when to delegate to this agent.
	Description string `json:"description"`
	// Tools is the allow-list of tool names; empty means every tool the
	// child session would otherwise have.
	Tools []string `json:"tools,omitempty"`
	// DisallowedTools are removed from the child's tools (after Tools).
	DisallowedTools []string `json:"disallowed_tools,omitempty"`
	// Model overrides the inherited model ("" or "inherit": inherit).
	Model string `json:"model,omitempty"`
	// PermissionMode overrides the inherited permission mode ("" inherits).
	PermissionMode string `json:"permission_mode,omitempty"`
	// Color is carried for clients (row tint); the daemon does not use it.
	Color string `json:"color,omitempty"`
	// Effort is the child's effort level ("" = the default, AGENT-19).
	Effort string `json:"effort,omitempty"`
	// Memory gives every run of this agent type its own memory scope
	// (agent): "user" (one directory for every project), "project" or
	// "local" (one directory per project). "" = no agent scope; the run
	// still has the user and project memory of its workspace.
	Memory string `json:"memory,omitempty"`
	// CacheTTL is the prompt cache lifetime of the agent's requests
	// ("5m", "1h"; "" = the default), Claude Code's experimental.cacheTtl:
	// it applies when neither CLAUDE_CODE_SUBAGENT_PROMPT_CACHE_TTL nor
	// the subagentPromptCacheTtl setting is set.
	CacheTTL string `json:"cache_ttl,omitempty"`
	// MaxTurns caps the model calls of each run (Claude Code's
	// maxTurns; 0 = no cap).
	MaxTurns int `json:"max_turns,omitempty"`
	// AutoCompactWindow lowers the window the subagent compacts at
	// (Claude Code's autoCompactWindow, at least 100000; 0 = inherit).
	AutoCompactWindow int `json:"auto_compact_window,omitempty"`
	// Skills are preloaded into the subagent's context (Claude Code's
	// skills; the first 32 apply).
	Skills []string `json:"skills,omitempty"`
	// MCPServers are the agent's own MCP servers: names of configured
	// servers or inline configurations ({"name": {config}}), as JSON
	// (Claude Code's mcpServers; not for plugin agents).
	MCPServers json.RawMessage `json:"mcp_servers,omitempty"`
	// InitialPrompt is submitted as the first user turn when the agent
	// is the main-thread agent (Claude Code's initialPrompt; not for
	// plugin agents).
	InitialPrompt string `json:"initial_prompt,omitempty"`
	// OmitClaudeMd runs the agent as a subagent without the user,
	// project and local instruction files (Claude Code's omitClaudeMd).
	OmitClaudeMd bool `json:"omit_claude_md,omitempty"`
	// Isolation is "worktree" (each run in a new git worktree) or
	// "remote" (Claude Code's isolation; "" = none).
	Isolation string `json:"isolation,omitempty"`
	// Foreground runs this agent in the foreground unless the call asks
	// for the background (the built-in web-fetch agent: "It runs in the
	// foreground and its report comes back as this tool's result").
	Foreground bool `json:"foreground,omitempty"`
	// Background always runs this agent in the background (Claude
	// Code's `background: true` frontmatter): it matters where a call may
	// run a subagent in the foreground (-p, or a nested call there).
	Background bool `json:"background,omitempty"`
	// SystemPrompt is the file body.
	SystemPrompt string `json:"system_prompt,omitempty"`
	// AppendPrompt: as a terminal session's main agent (setting "agent"),
	// SystemPrompt follows the default system prompt instead of replacing
	// it (Claude Code's built-in "claude" agent). A subagent of the type
	// gets the ordinary subagent prompt (2.1.354, live).
	AppendPrompt bool `json:"append_prompt,omitempty"`
	// Source is builtin, user or project; Path is the file ("" for builtin).
	Source string `json:"source"`
	Path   string `json:"path,omitempty"`
	// Warnings list frontmatter keys that were ignored (unknown, or not
	// supported by this daemon); the definition still loads.
	Warnings []string `json:"warnings,omitempty"`
}

// knownKeys are the frontmatter keys ParseDefinition uses (Claude Code
// 2.1.337's agent file keys, lowercased).
var knownKeys = map[string]bool{
	"name": true, "description": true, "tools": true, "disallowedtools": true, "disallowed_tools": true,
	"model": true, "permissionmode": true, "permission_mode": true, "color": true, "memory": true,
	"effort": true, "experimental": true, "background": true, "maxturns": true, "autocompactwindow": true,
	"skills": true, "mcpservers": true, "hooks": true, "initialprompt": true, "omitclaudemd": true,
	"isolation": true,
}

// unsupportedKeys are keys of the agent file format that this daemon
// does not implement; they are reported, not silently dropped.
var unsupportedKeys = map[string]string{}

// Colors are Claude Code's agent colours (definition `color`).
var Colors = []string{"red", "blue", "green", "yellow", "purple", "orange", "pink", "cyan"}

// ValidColor reports whether c is one of Colors.
func ValidColor(c string) bool { return slices.Contains(Colors, c) }

// MinAutoCompactWindow is the smallest autoCompactWindow (Claude Code's
// 100000).
const MinAutoCompactWindow = 100000

// MaxPreloadedSkills is how many of an agent's skills are preloaded.
const MaxPreloadedSkills = 32

// cacheTTLRe reads cacheTtl out of the experimental map, written as a
// block (folded into one line by parseFrontmatter) or inline.
var cacheTTLRe = regexp.MustCompile(`(?i)\bcachettl\s*:\s*["']?(5m|1h)["']?\s*(?:[,}]|$)`)

// MaxNameLength is the longest agent name (Claude Code's 256).
const MaxNameLength = 256

// ValidName reports whether s is a legal agent type name, by Claude
// Code's rule: not empty, at most 256 characters, not starting with "-",
// no ":" (reserved for plugin namespacing), no control character.
func ValidName(s string) bool { return nameProblem(s) == "" }

// nameProblem is Claude Code's text for an invalid name ("" = valid).
func nameProblem(s string) string {
	switch {
	case strings.TrimSpace(s) == "":
		return `Missing required "name" field in frontmatter`
	case strings.HasPrefix(s, "-"):
		return `Invalid "name": names must not start with "-"`
	case utf8.RuneCountInString(s) > MaxNameLength:
		return fmt.Sprintf(`Invalid "name": names must be at most %d characters`, MaxNameLength)
	case strings.ContainsAny(s, ":\uff1a\ufe55"):
		return `Invalid "name": names must not contain ":" (reserved for plugin namespacing)`
	case strings.ContainsFunc(s, unicode.IsControl):
		return `Invalid "name": names must not contain control characters`
	}
	return ""
}

// Built-in agent type names besides GeneralPurpose (Claude Code
// 2.1.337's read-only agents and its claude, claude-code-guide and
// statusline-setup agents).
const (
	Explore    = "Explore"
	Plan       = "Plan"
	Claude     = ccprompt.ClaudeAgentName
	Guide      = ccprompt.GuideAgentName
	Statusline = ccprompt.StatuslineAgentName
)

// Builtin returns the built-in definitions: Claude Code 2.1.337's
// general-purpose, Explore, Plan, statusline-setup, claude-code-guide and
// claude, with its descriptions and prompts (internal/ccprompt). The
// guide's and statusline-setup's prompts are built when one is started
// (the user's setup, sxh's settings folder); their models "haiku" and
// "sonnet" are resolved then (application.builtinAgentModel).
func Builtin() []Definition { return BuiltinFor(Builtins{}) }

// WebFetch is the built-in agent that reads web pages for a caller
// without a WebFetch tool of its own.
const WebFetch = "web-fetch"

// Builtins are the switches of the built-in agents (Claude Code
// 2.1.337, bundle `WQe`).
type Builtins struct {
	// None leaves out every built-in agent
	// (CLAUDE_AGENT_SDK_DISABLE_BUILTIN_AGENTS in a non-interactive
	// session).
	None bool
	// NoExplorePlan leaves out Explore and Plan
	// (CLAUDE_CODE_DISABLE_EXPLORE_PLAN_AGENTS).
	NoExplorePlan bool
	// WebFetch adds the web-fetch agent (CLAUDE_CODE_WEB_FETCH_AGENT).
	WebFetch bool
	// WebFetchCacheMinutes is WebFetch's cache lifetime, for the
	// web-fetch agent's description (0: 15).
	WebFetchCacheMinutes int
}

// GuideWithoutSearchTools is claude-code-guide as listed to a session
// without Glob and Grep: Claude Code 2.1.351 gives it Bash instead (the
// spawned agent gets the same: application.builtinAgent).
func GuideWithoutSearchTools(d Definition) Definition {
	d.Tools = []string{"Bash", "Read", "WebFetch", "WebSearch"}
	return d
}

// BuiltinFor returns the built-in agents the switches leave.
func BuiltinFor(b Builtins) []Definition {
	if b.None {
		return nil
	}
	var out []Definition
	for _, d := range builtinAll() {
		if b.NoExplorePlan && (d.Name == Explore || d.Name == Plan) {
			continue
		}
		out = append(out, d)
	}
	if b.WebFetch {
		minutes := b.WebFetchCacheMinutes
		if minutes <= 0 {
			minutes = 15
		}
		// Bundle `dMn`: tools [WebFetch], colour blue, maxTurns 15,
		// omitClaudeMd, model "haiku" (the small fast model) where it
		// applies; it runs in the foreground.
		out = append(out, Definition{
			Name: WebFetch, Description: ccprompt.WebFetchAgentDescription(minutes),
			Tools: []string{"WebFetch"}, Model: "haiku", Color: "blue", MaxTurns: 15, OmitClaudeMd: true,
			Foreground: true, SystemPrompt: ccprompt.WebFetchAgentPrompt, Source: SourceBuiltin,
		})
	}
	return out
}

func builtinAll() []Definition {
	return []Definition{{
		Name: GeneralPurpose, Description: ccprompt.GeneralPurposeDescription,
		SystemPrompt: ccprompt.GeneralPurposePrompt, Source: SourceBuiltin,
	}, {
		Name: Statusline, Description: ccprompt.StatuslineDescription,
		Tools: []string{"Read", "Edit"}, Model: "sonnet", Color: "orange",
		SystemPrompt: ccprompt.StatuslinePrompt("~/.sxh"), Source: SourceBuiltin,
	}, {
		Name: Explore, Description: ccprompt.ExploreDescription,
		DisallowedTools: append([]string(nil), ccprompt.ReadOnlyAgentDisallowedTools...),
		SystemPrompt:    ccprompt.ExplorePrompt, Source: SourceBuiltin, OmitClaudeMd: true,
	}, {
		Name: Plan, Description: ccprompt.PlanDescription,
		DisallowedTools: append([]string(nil), ccprompt.ReadOnlyAgentDisallowedTools...),
		SystemPrompt:    ccprompt.PlanPrompt, Source: SourceBuiltin, OmitClaudeMd: true,
	}, {
		Name: Guide, Description: ccprompt.GuideDescription(true),
		Tools: []string{"Glob", "Grep", "Read", "WebFetch", "WebSearch"}, Model: "haiku", PermissionMode: "dontAsk",
		SystemPrompt: ccprompt.GuidePrompt(ccprompt.GuideContext{SearchTools: true}), Source: SourceBuiltin,
	}, {
		Name: Claude, Description: ccprompt.ClaudeAgentDescription,
		SystemPrompt: ccprompt.ClaudeAgentPrompt, AppendPrompt: true, Source: SourceBuiltin,
	}}
}

// ParseDefinition parses a Markdown agent file: YAML-style frontmatter
// between two `---` lines, then the system prompt. Supported frontmatter
// keys: name, description (required), tools (comma list, [a, b] or a
// block list), disallowedTools, model, permissionMode (or
// permission_mode), color. Other keys do not stop the file from loading
// (files written for other tools still load); they are listed in
// Warnings.
func ParseDefinition(data []byte) (Definition, error) {
	var def Definition
	if len(data) > MaxDefinitionBytes {
		return def, fmt.Errorf("agent definition exceeds %d bytes", MaxDefinitionBytes)
	}
	data = bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))
	lines := strings.Split(strings.ReplaceAll(string(data), "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimRight(lines[0], " \t") != "---" {
		return def, fmt.Errorf("missing frontmatter (file must start with ---)")
	}
	end := -1
	for i := 1; i < len(lines); i++ {
		if strings.TrimRight(lines[i], " \t") == "---" {
			end = i
			break
		}
	}
	if end < 0 {
		return def, fmt.Errorf("unterminated frontmatter")
	}
	head := strings.Join(lines[1:end], "\n")
	hooksBlock, err := frontyaml.Block("---\n"+head+"\n---\n", "hooks")
	if err != nil {
		return def, err
	}
	def.Hooks = hooksBlock
	fields, err := parseFrontmatter(frontyaml.StripKey(head, "hooks"))
	if err != nil {
		return def, err
	}
	def.Name = fields.scalar("name")
	def.Description = fields.scalar("description")
	def.Model = fields.scalar("model")
	if strings.EqualFold(def.Model, "inherit") {
		def.Model = ""
	}
	def.PermissionMode = fields.scalar("permissionmode")
	if def.PermissionMode == "" {
		def.PermissionMode = fields.scalar("permission_mode")
	}
	// (a quote left open does not turn a narrower mode into no mode)
	def.PermissionMode = strings.Trim(def.PermissionMode, "\"' \t")
	def.Description = strings.ReplaceAll(def.Description, `\n`, "\n")
	switch c := fields.scalar("color"); {
	case c == "":
	case ValidColor(c):
		def.Color = c
	default:
		def.Warnings = append(def.Warnings, fmt.Sprintf("frontmatter key \"color\" ignored: %q is not one of %s", c, strings.Join(Colors, ", ")))
	}
	def.Effort = strings.ToLower(fields.scalar("effort"))
	switch mem := strings.ToLower(fields.scalar("memory")); mem {
	case "", "none", "false":
	case "user", "project", "local":
		def.Memory = mem
	default:
		def.Warnings = append(def.Warnings, fmt.Sprintf("frontmatter key \"memory\" ignored: %q is not user, project or local", mem))
	}
	if exp := fields.scalar("experimental"); exp != "" {
		if m := cacheTTLRe.FindStringSubmatch(exp); m != nil {
			def.CacheTTL = strings.ToLower(m[1])
		} else {
			def.Warnings = append(def.Warnings, fmt.Sprintf("frontmatter key \"experimental\" ignored: %q holds no cacheTtl of 5m or 1h", exp))
		}
	}
	switch bg := strings.ToLower(fields.scalar("background")); bg {
	case "", "false", "no":
	case "true", "yes":
		def.Background = true
	default:
		def.Warnings = append(def.Warnings, fmt.Sprintf("frontmatter key \"background\" ignored: %q is not true or false", bg))
	}
	if v := fields.scalar("maxturns"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			def.MaxTurns = n
		} else {
			def.Warnings = append(def.Warnings, fmt.Sprintf("invalid maxTurns '%s'. Must be a positive integer.", v))
		}
	}
	if v := fields.scalar("autocompactwindow"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= MinAutoCompactWindow {
			def.AutoCompactWindow = n
		} else {
			def.Warnings = append(def.Warnings, fmt.Sprintf("invalid autoCompactWindow '%s'. Must be an integer of at least %d.", v, MinAutoCompactWindow))
		}
	}
	def.Skills = fields.list("skills")
	def.InitialPrompt = strings.TrimSpace(fields.scalar("initialprompt"))
	switch v := strings.ToLower(fields.scalar("omitclaudemd")); v {
	case "", "false":
	case "true":
		def.OmitClaudeMd = true
	default:
		def.Warnings = append(def.Warnings, fmt.Sprintf("frontmatter key \"omitClaudeMd\" ignored: %q is not true or false", v))
	}
	switch v := fields.scalar("isolation"); v {
	case "":
	case "worktree", "remote":
		def.Isolation = v
	default:
		def.Warnings = append(def.Warnings, fmt.Sprintf("invalid isolation value '%s'. Valid options: worktree, remote", v))
	}
	// hooks are read above (frontyaml.Block); mcpServers is nested too.
	if fields["mcpservers"].scalar != "" || fields["mcpservers"].isList {
		nested, err := nestedKeys(strings.Join(lines[1:end], "\n"))
		if err != nil {
			def.Warnings = append(def.Warnings, "frontmatter key \"mcpServers\" ignored: "+err.Error())
		} else {
			def.MCPServers = nested.mcpServers
			def.Warnings = append(def.Warnings, nested.warnings...)
		}
	}
	def.Tools = fields.list("tools")
	def.DisallowedTools = fields.list("disallowedtools")
	if def.DisallowedTools == nil {
		def.DisallowedTools = fields.list("disallowed_tools")
	}
	keys := make([]string, 0, len(fields))
	for k := range fields {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		switch {
		case knownKeys[k]:
		case unsupportedKeys[k] != "":
			def.Warnings = append(def.Warnings, fmt.Sprintf("frontmatter key %q ignored: %s", k, unsupportedKeys[k]))
		default:
			def.Warnings = append(def.Warnings, fmt.Sprintf("unknown frontmatter key %q ignored", k))
		}
	}
	def.SystemPrompt = strings.TrimSpace(strings.Join(lines[end+1:], "\n"))
	if p := nameProblem(def.Name); p != "" {
		return def, fmt.Errorf("%s", p)
	}
	if def.Description == "" {
		return def, fmt.Errorf(`Missing required "description" field in frontmatter`)
	}
	return def, nil
}

// ParsePluginDefinition parses a plugin's agent file as Claude Code
// 2.1.337 loads it (plugin agent loader `fe`, live 2.1.346 probe
// captures/cc-2.1.346/skill-fork): leniently, where ParseDefinition
// refuses the file. A frontmatter that is missing or does not parse
// counts as empty and the rest of the file is the prompt (the whole file
// without frontmatter); a missing or invalid name is the file's name
// without ".md" (`Qli`); a missing description is "Agent from <plugin>
// plugin". Only a file over the size limit is refused. plugin.validate
// still reports the problems (it parses with ParseDefinition).
func ParsePluginDefinition(data []byte, fileName, plugin string) (Definition, error) {
	def, err := ParseDefinition(data)
	if err == nil {
		return def, nil
	}
	if len(data) > MaxDefinitionBytes {
		return def, err
	}
	fallback := strings.TrimSuffix(fileName, ".md")
	switch {
	case err.Error() == nameProblem(def.Name) || err.Error() == `Missing required "description" field in frontmatter`:
		// The frontmatter parsed; only the name or the description is
		// missing or invalid.
	default:
		body := strings.ReplaceAll(string(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))), "\r\n", "\n")
		lines := strings.Split(body, "\n")
		if len(lines) > 0 && strings.TrimRight(lines[0], " \t") == "---" {
			for i := 1; i < len(lines); i++ {
				if strings.TrimRight(lines[i], " \t") == "---" {
					body = strings.Join(lines[i+1:], "\n")
					break
				}
			}
		}
		kept, kerr := brokenRestrictions(data)
		if kerr != nil {
			return def, kerr
		}
		def = Definition{SystemPrompt: strings.TrimSpace(body), Tools: kept.Tools, DisallowedTools: kept.DisallowedTools,
			PermissionMode: kept.PermissionMode, Hooks: kept.Hooks, Isolation: kept.Isolation, MaxTurns: kept.MaxTurns}
	}
	if nameProblem(def.Name) != "" {
		def.Name = fallback
	}
	if def.Description == "" {
		def.Description = "Agent from " + plugin + " plugin"
	}
	return def, nil
}

type frontValue struct {
	scalar string
	items  []string
	isList bool
}

type frontmatter map[string]frontValue

func (f frontmatter) scalar(key string) string {
	v := f[key]
	if v.isList {
		return strings.Join(v.items, ", ")
	}
	return v.scalar
}

func (f frontmatter) list(key string) []string {
	v, ok := f[key]
	if !ok {
		return nil
	}
	var raw []string
	if v.isList {
		raw = v.items
	} else {
		// A list left open or closed twice ("[Bash, Write") still names
		// its items: a missing bracket does not let a tool through.
		raw = splitTopLevel(strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(v.scalar), "["), "]"))
	}
	var out []string
	seen := map[string]bool{}
	for _, s := range raw {
		s = strings.Trim(unquote(strings.TrimSpace(s)), `"'`)
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// parseFrontmatter reads the small YAML subset agent files use: top-level
// `key: value` scalars (plain, quoted, or folded/literal blocks), inline
// lists `[a, b]` and block lists of `- item`. Keys are lowercased.
func parseFrontmatter(src string) (frontmatter, error) {
	out := frontmatter{}
	sc := bufio.NewScanner(strings.NewReader(src))
	sc.Buffer(make([]byte, 0, 64<<10), MaxDefinitionBytes+1)
	var key string // current key, collecting continuation lines
	var block bool // key holds a `|` / `>` block scalar
	var blockLines []string
	flush := func() {
		if key != "" && block {
			out[key] = frontValue{scalar: strings.TrimSpace(strings.Join(blockLines, " "))}
		}
		key, block, blockLines = "", false, nil
	}
	line := 0
	for sc.Scan() {
		line++
		raw := strings.TrimRight(sc.Text(), " \t")
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		indented := raw[0] == ' ' || raw[0] == '\t'
		if indented || strings.HasPrefix(trimmed, "- ") || trimmed == "-" {
			if key == "" {
				return nil, fmt.Errorf("frontmatter line %d: unexpected continuation", line)
			}
			if block {
				blockLines = append(blockLines, trimmed)
				continue
			}
			if strings.HasPrefix(trimmed, "-") {
				v := out[key]
				v.isList = true
				if item := unquote(strings.TrimSpace(strings.TrimPrefix(trimmed, "-"))); item != "" {
					v.items = append(v.items, item)
				}
				out[key] = v
				continue
			}
			// A plain multi-line scalar: fold into the value.
			v := out[key]
			v.scalar = strings.TrimSpace(v.scalar + " " + trimmed)
			out[key] = v
			continue
		}
		flush()
		idx := strings.Index(raw, ":")
		if idx <= 0 {
			return nil, fmt.Errorf("frontmatter line %d: expected `key: value`", line)
		}
		key = strings.ToLower(strings.TrimSpace(raw[:idx]))
		val := strings.TrimSpace(raw[idx+1:])
		switch {
		case val == "|" || val == ">" || val == "|-" || val == ">-":
			block = true
		case strings.HasPrefix(val, "[") && strings.HasSuffix(val, "]"):
			inner := strings.TrimSpace(val[1 : len(val)-1])
			v := frontValue{isList: true}
			if inner != "" {
				for _, p := range strings.Split(inner, ",") {
					if p = unquote(strings.TrimSpace(p)); p != "" {
						v.items = append(v.items, p)
					}
				}
			}
			out[key] = v
		default:
			out[key] = frontValue{scalar: unquote(stripComment(val))}
		}
	}
	flush()
	if err := sc.Err(); err != nil {
		return nil, fmt.Errorf("frontmatter: %w", err)
	}
	return out, nil
}

// stripComment removes a trailing ` # comment` from an unquoted scalar.
func stripComment(s string) string {
	if s == "" || s[0] == '"' || s[0] == '\'' {
		return s
	}
	if i := strings.Index(s, " #"); i >= 0 {
		return strings.TrimSpace(s[:i])
	}
	return s
}

func unquote(s string) string {
	if len(s) >= 2 {
		if s[0] == '"' && s[len(s)-1] == '"' {
			return strings.NewReplacer(`\"`, `"`, `\\`, `\`, `\n`, "\n").Replace(s[1 : len(s)-1])
		}
		if s[0] == '\'' && s[len(s)-1] == '\'' {
			return strings.ReplaceAll(s[1:len(s)-1], "''", "'")
		}
	}
	return s
}

// splitTopLevel splits a comma list, leaving commas inside parentheses
// alone (`Agent(worker, researcher), Read`).
func splitTopLevel(s string) []string {
	var out []string
	depth, start := 0, 0
	for i, r := range s {
		switch r {
		case '(':
			depth++
		case ')':
			if depth > 0 {
				depth--
			}
		case ',':
			if depth == 0 {
				out = append(out, s[start:i])
				start = i + 1
			}
		}
	}
	return append(out, s[start:])
}

// ToolEntry splits a `tools` entry into its tool name and the rule
// content in parentheses (`Agent(worker, researcher)` is "Agent" and
// "worker, researcher").
func ToolEntry(entry string) (name, content string) {
	entry = strings.TrimSpace(entry)
	if i := strings.IndexByte(entry, '('); i > 0 && strings.HasSuffix(entry, ")") {
		return strings.TrimSpace(entry[:i]), strings.TrimSpace(entry[i+1 : len(entry)-1])
	}
	return entry, ""
}

// AllowedAgentTypes returns the agent types a main-thread agent's
// `tools` list lets it launch, as Claude Code 2.1.337 reads
// `Agent(worker, researcher)`: the types of every Agent(...) entry
// (nil when no entry names types: every type is allowed). "Task" is the
// Agent tool's old name.
func AllowedAgentTypes(tools []string) []string {
	var out []string
	for _, t := range tools {
		name, content := ToolEntry(t)
		if (name != "Agent" && name != "Task") || content == "" {
			continue
		}
		for _, typ := range strings.Split(content, ",") {
			if typ = strings.TrimSpace(typ); typ != "" {
				out = append(out, typ)
			}
		}
	}
	return out
}

// restrictionKeys are the frontmatter keys that narrow what an agent may
// do (lower case, as parseFrontmatter keys them).
var restrictionKeys = map[string]bool{
	"tools": true, "disallowedtools": true, "disallowed_tools": true,
	"permissionmode": true, "permission_mode": true, "isolation": true, "maxturns": true, "hooks": true,
}

// brokenRestrictions is what stays of a plugin agent's frontmatter that
// does not parse: the keys that narrow the agent, read from their own
// lines. Claude Code 2.1.337 drops the whole frontmatter of such a file;
// sxh does not lift a restriction its author wrote because another line
// is malformed (docs/differences-from-cc.md). A file whose restriction
// lines cannot be read either is refused.
func brokenRestrictions(data []byte) (Definition, error) {
	var def Definition
	lines := strings.Split(strings.ReplaceAll(string(bytes.TrimPrefix(data, []byte("\xef\xbb\xbf"))), "\r\n", "\n"), "\n")
	if len(lines) == 0 || strings.TrimRight(lines[0], " \t") != "---" {
		return def, nil // no frontmatter at all: nothing was written
	}
	var kept []string
	keep := false
	for _, l := range lines[1:] {
		if strings.TrimRight(l, " \t") == "---" {
			break
		}
		t := strings.TrimSpace(l)
		if t == "" {
			continue
		}
		if l[0] != ' ' && l[0] != '\t' && !strings.HasPrefix(t, "-") {
			k, _, _ := strings.Cut(l, ":")
			keep = restrictionKeys[strings.ToLower(strings.TrimSpace(k))]
		}
		if keep {
			kept = append(kept, l)
		}
	}
	if len(kept) == 0 {
		return def, nil
	}
	head := strings.Join(kept, "\n")
	hooks, err := frontyaml.Block("---\n"+head+"\n---\n", "hooks")
	if err != nil {
		return def, fmt.Errorf("the frontmatter does not parse and its hooks cannot be read: %w", err)
	}
	fields, err := parseFrontmatter(frontyaml.StripKey(head, "hooks"))
	if err != nil {
		return def, fmt.Errorf("the frontmatter does not parse and its restrictions cannot be read: %w", err)
	}
	def.Hooks = hooks
	def.Tools = fields.list("tools")
	if def.DisallowedTools = fields.list("disallowedtools"); def.DisallowedTools == nil {
		def.DisallowedTools = fields.list("disallowed_tools")
	}
	if def.PermissionMode = fields.scalar("permissionmode"); def.PermissionMode == "" {
		def.PermissionMode = fields.scalar("permission_mode")
	}
	def.PermissionMode = strings.Trim(def.PermissionMode, "\"' \t")
	if v := fields.scalar("isolation"); v == "worktree" || v == "remote" {
		def.Isolation = v
	}
	if n, err := strconv.Atoi(fields.scalar("maxturns")); err == nil && n > 0 {
		def.MaxTurns = n
	}
	return def, nil
}
