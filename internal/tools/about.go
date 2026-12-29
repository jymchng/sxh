package tools

import (
	"context"
	"encoding/json"
)

// About is what a permission prompt says about a tool that is not sxh's
// own: Claude Code 2.1.339 shows, for an MCP tool,
//
//	demo — Echo Text Tool: (MCP)
//	…
//	About the demo — Echo Text Tool:
//	│ Echoes the given text back to the caller.
//
// Name is "<server> — <tool title>"; Description is the server's text
// about the tool ("" leaves the About block out).
type About struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// DefaultNo: the prompt offers No, selected, then Yes, and no rule
	// (Claude Code's defaultToNo with suppressAlwaysAllowRule); the
	// approval's reason stands under the description.
	DefaultNo bool `json:"default_no,omitempty"`
	// MCPSkill is set on a Skill call of a skill an MCP server serves
	// (Claude Code's metadata.mcpSkill): an approval is for this version
	// only.
	MCPSkill *MCPSkill `json:"mcp_skill,omitempty"`
	// Skill names the skill a Skill call loads when running it is asked
	// for: one with allowed-tools, hooks or the like (feature
	// skill_prompts). Description is the skill's.
	Skill string `json:"skill,omitempty"`
	// SkillNames are the names of the skill a Skill call loads, however
	// the call named it: its folder's name (SkillCanonical) and its
	// frontmatter name. A deny or ask rule on any of them covers the
	// call; an allow rule counts on the canonical name or the name the
	// call gave (permissions, skill_names.go). Not part of a prompt.
	// SkillForks: the skill runs in a subagent ("context: fork"); auto
	// mode reviews its start as it reviews an Agent call. Not part of a
	// prompt.
	SkillForks     bool     `json:"-"`
	SkillNames     []string `json:"-"`
	SkillCanonical string   `json:"-"`
}

// ForPrompt reports whether a says anything a prompt shows.
func (a *About) ForPrompt() bool {
	return a != nil && (a.Name != "" || a.Description != "" || a.DefaultNo || a.MCPSkill != nil || a.Skill != "")
}

// MCPSkill is what a permission prompt says about a skill an MCP server
// serves (Claude Code 2.1.337 `Gfa`, `pQt`).
type MCPSkill struct {
	// Name is the skill's name in the session ("<server>:<skill>").
	Name string `json:"name"`
	// Server is the MCP server's name; URI the SKILL.md address.
	Server string `json:"server"`
	URI    string `json:"uri,omitempty"`
	// Version is mcp.SkillVersion: "sha256:<64 hex digits>".
	Version string `json:"version"`
	// Files counts the skill's files.
	Files int `json:"files"`
	// Description is the server's text about the skill.
	Description string `json:"description,omitempty"`
	// ServerRule is the server-wide rule that may allow its skills
	// ("mcp__<server>__*" in Skill(…)), "" when the server's
	// definition may not have one (Claude Code `Wfa`).
	ServerRule string `json:"server_rule,omitempty"`
	// Source is the server's source as Claude Code's relay names it
	// ("user", "project", "local", "plugin", "dynamic", ...).
	Source string `json:"source,omitempty"`
	// Changed (set by the permission check): a saved rule names
	// another version of this skill.
	Changed bool `json:"changed,omitempty"`
}

// Abouter is implemented by tools a prompt introduces (MCP tools).
type Abouter interface {
	PromptAbout() About
}

// CallAbouter is implemented by tools whose prompt introduction depends
// on the call (the Skill tool on a skill an MCP server serves). ctx
// carries the call (CallFrom).
type CallAbouter interface {
	CallAbout(ctx context.Context, input json.RawMessage) *About
}

// AboutFor returns what the prompt says about one call of t.
func AboutFor(ctx context.Context, t Tool, input json.RawMessage) *About {
	if ca, ok := t.(CallAbouter); ok {
		if ab := ca.CallAbout(ctx, input); ab != nil {
			return ab
		}
	}
	return AboutOf(t)
}

// AboutOf returns what the prompt says about t (nil for most tools).
func AboutOf(t Tool) *About {
	a, ok := t.(Abouter)
	if !ok {
		return nil
	}
	ab := a.PromptAbout()
	if ab.Name == "" {
		return nil
	}
	return &ab
}
