package state

import "encoding/json"

// ApprovalPrompt is the prompt context newer daemons attach to an approval
// (docs/protocol/permissions.md, feature permission_grants): the human
// title, risk, reason, declared effects, the grant scopes on offer and
// the modes an approval may switch to. Older daemons leave it empty and
// the prompt falls back to the tool name.
type ApprovalPrompt struct {
	Title        string          `json:"title,omitempty"`
	Risk         string          `json:"risk,omitempty"` // low | medium | high
	Reason       string          `json:"reason,omitempty"`
	Effects      []string        `json:"effects,omitempty"`
	GrantOptions []GrantOption   `json:"grant_options,omitempty"`
	ThenModes    []string        `json:"then_modes,omitempty"`
	Applied      json.RawMessage `json:"applied,omitempty"`
	// DenyOptions: the refusals offered beyond the plain one, in the
	// order to show them (auto mode's choice about reads outside the
	// working directories).
	DenyOptions []DenyOption `json:"deny_options,omitempty"`
	// AutoBlock: sxh-daemon blocks the request by itself at ExpiresAt.
	AutoBlock bool `json:"auto_block,omitempty"`
	// Escalated: the ask is more than the default question (an ask
	// rule the user wrote, a protected path, a path outside the working
	// directories, a sandbox escape); permission.requested only.
	Escalated bool `json:"escalated,omitempty"`
	// About introduces a tool that is not sxh's own (an MCP tool).
	About *ToolAbout `json:"about,omitempty"`
}

// ToolAbout is a tool's display name ("demo — Echo Text") and the
// description its server gives.
type ToolAbout struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// DefaultNo: No comes first and is selected, and no rule is
	// offered; the approval's reason says why.
	DefaultNo bool `json:"default_no,omitempty"`
	// MCPSkill: the call loads a skill an MCP server serves, approved
	// per version (OWN-045).
	MCPSkill *MCPSkillAbout `json:"mcp_skill,omitempty"`
	// Skill names the skill the call loads, one that asks.
	Skill string `json:"skill,omitempty"`
}

// MCPSkillAbout is the skill an MCP skill's prompt is about: its name,
// server, version ("sha256:…"), number of files and the server's text;
// Changed when a saved rule names another version.
type MCPSkillAbout struct {
	Name        string `json:"name"`
	Server      string `json:"server"`
	Version     string `json:"version"`
	Files       int    `json:"files"`
	Description string `json:"description,omitempty"`
	Changed     bool   `json:"changed,omitempty"`
}

// GrantOption is one way the daemon offers to answer an approval: a scope
// (once, session, workspace), the rule a grant would add, and the label
// to show. Clients offer these as given and never invent patterns.
type GrantOption struct {
	Scope string     `json:"scope"`
	Rule  *GrantRule `json:"rule,omitempty"`
	// ThenMode is the mode the answer switches to; Hint is shown dimmed
	// after the label.
	ThenMode string `json:"then_mode,omitempty"`
	Label    string `json:"label"`
	Hint     string `json:"hint,omitempty"`
}

// DenyOption is one refusal an approval offers: ID is the
// permission.deny parameter to set ("" for the plain refusal).
type DenyOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// ScopeOutsideReads is the grant scope of "keep allowing any reads
// outside the working directories"; an approval that offers it is auto
// mode's one-time choice about such reads.
const ScopeOutsideReads = "outside_reads"

// OutsideReadsChoice reports whether the approval is that choice.
func (p ApprovalPrompt) OutsideReadsChoice() bool {
	for _, g := range p.GrantOptions {
		if g.Scope == ScopeOutsideReads {
			return true
		}
	}
	return false
}

// GrantRule is the rule of a grant option.
type GrantRule struct {
	ToolPattern     string `json:"tool_pattern"`
	ResourcePattern string `json:"resource_pattern,omitempty"`
}

// RiskHigh is the risk of protected-path and destructive requests: the
// prompt focuses "No" and offers no grant.
const RiskHigh = "high"

// merge overlays the non-empty fields of n on p.
func (p ApprovalPrompt) merge(n ApprovalPrompt) ApprovalPrompt {
	if n.Title != "" {
		p.Title = n.Title
	}
	if n.Risk != "" {
		p.Risk = n.Risk
	}
	if n.Reason != "" {
		p.Reason = n.Reason
	}
	if len(n.Effects) > 0 {
		p.Effects = n.Effects
	}
	if len(n.GrantOptions) > 0 {
		p.GrantOptions = n.GrantOptions
	}
	if len(n.ThenModes) > 0 {
		p.ThenModes = n.ThenModes
	}
	if len(n.DenyOptions) > 0 {
		p.DenyOptions = n.DenyOptions
	}
	p.AutoBlock = p.AutoBlock || n.AutoBlock
	p.Escalated = p.Escalated || n.Escalated
	if n.About != nil {
		p.About = n.About
	}
	if len(n.Applied) > 0 && string(n.Applied) != "null" && string(n.Applied) != "{}" {
		p.Applied = n.Applied
	}
	return p
}

// AppliedScope decodes the scope and mode a decision applied ("" when
// none was reported).
func (a *Approval) AppliedScope() (scope, thenMode string) {
	var ap struct {
		Scope    string `json:"scope"`
		ThenMode string `json:"then_mode"`
	}
	_ = json.Unmarshal(a.Applied, &ap)
	return ap.Scope, ap.ThenMode
}
