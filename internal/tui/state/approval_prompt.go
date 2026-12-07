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
	// AutoBlock: sxh-daemon blocks the request by itself at ExpiresAt.
	AutoBlock bool `json:"auto_block,omitempty"`
}

// GrantOption is one way the daemon offers to answer an approval: a scope
// (once, session, workspace), the rule a grant would add, and the label
// to show. Clients offer these as given and never invent patterns.
type GrantOption struct {
	Scope string     `json:"scope"`
	Rule  *GrantRule `json:"rule,omitempty"`
	Label string     `json:"label"`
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
	p.AutoBlock = p.AutoBlock || n.AutoBlock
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
