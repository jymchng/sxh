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
	"sort"
	"strings"

	"github.com/sxh-io/sxh/internal/ccprompt"
)

// Sources of an agent definition, by decreasing precedence.
const (
	SourceProject = "project" // <workspace>/.sxh/agents or .claude/agents (trusted workspaces only)
	SourceUser    = "user"    // ~/.sxh/agents
	SourceBuiltin = "builtin"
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
	// Background always runs this agent in the background (Claude
	// Code's `background: true` frontmatter): it matters where a call may
	// run a subagent in the foreground (-p, or a nested call there).
	Background bool `json:"background,omitempty"`
	// SystemPrompt is the file body.
	SystemPrompt string `json:"system_prompt,omitempty"`
	// AppendPrompt adds SystemPrompt to the end of the main system
	// prompt instead of replacing it (Claude Code's appendSystemPrompt,
	// its built-in "claude" agent).
	AppendPrompt bool `json:"append_prompt,omitempty"`
	// Source is builtin, user or project; Path is the file ("" for builtin).
	Source string `json:"source"`
	Path   string `json:"path,omitempty"`
	// Warnings list frontmatter keys that were ignored (unknown, or not
	// supported by this daemon); the definition still loads.
	Warnings []string `json:"warnings,omitempty"`
}

// knownKeys are the frontmatter keys ParseDefinition uses.
var knownKeys = map[string]bool{
	"name": true, "description": true, "tools": true, "disallowedtools": true, "disallowed_tools": true,
	"model": true, "permissionmode": true, "permission_mode": true, "color": true, "memory": true,
	"effort": true, "experimental": true, "background": true,
}

// unsupportedKeys are keys of the agent file format that this daemon
// does not implement yet; they are reported, not silently dropped.
var unsupportedKeys = map[string]string{
	"isolation": "worktree isolation is not supported",
}

// cacheTTLRe reads cacheTtl out of the experimental map, written as a
// block (folded into one line by parseFrontmatter) or inline.
var cacheTTLRe = regexp.MustCompile(`(?i)\bcachettl\s*:\s*["']?(5m|1h)["']?\s*(?:[,}]|$)`)

var nameRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// ValidName reports whether s is a legal agent type name.
func ValidName(s string) bool { return nameRe.MatchString(s) }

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
func Builtin() []Definition {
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
		SystemPrompt:    ccprompt.ExplorePrompt, Source: SourceBuiltin,
	}, {
		Name: Plan, Description: ccprompt.PlanDescription,
		DisallowedTools: append([]string(nil), ccprompt.ReadOnlyAgentDisallowedTools...),
		SystemPrompt:    ccprompt.PlanPrompt, Source: SourceBuiltin,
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
	def.Color = fields.scalar("color")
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
	if def.Name == "" {
		return def, fmt.Errorf("frontmatter: name is required")
	}
	if !ValidName(def.Name) {
		return def, fmt.Errorf("frontmatter: invalid name %q (lowercase letters, digits, '-' and '_')", def.Name)
	}
	if def.Description == "" {
		return def, fmt.Errorf("frontmatter: description is required")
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
		raw = strings.Split(v.scalar, ",")
	}
	var out []string
	seen := map[string]bool{}
	for _, s := range raw {
		s = unquote(strings.TrimSpace(s))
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
