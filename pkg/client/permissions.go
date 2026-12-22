package client

import (
	"context"
	"encoding/json"
	"time"
)

// Typed helpers for permissions, modes, grants, rules and workspace
// trust. See docs/protocol/permissions.md.

// Permission modes (session config key "permission_mode").
const (
	ModeDefault           = "default"
	ModeAcceptEdits       = "acceptEdits"
	ModePlan              = "plan"
	ModeDontAsk           = "dontAsk"
	ModeBypassPermissions = "bypassPermissions"
	// ModeAuto: a classifier answers in place of the permission prompt
	// (feature auto_mode).
	ModeAuto = "auto"
)

// Grant scopes of permission.approve and permission.rules.add.
const (
	ScopeOnce      = "once"
	ScopeSession   = "session"
	ScopeWorkspace = "workspace"
	ScopeLocal     = "local"
	// ScopeUser saves the answer's rule to the user settings (an MCP
	// skill's "Allow this version").
	ScopeUser = "user"
)

// RuleSpec names the patterns of a permission rule.
type RuleSpec struct {
	ToolPattern     string `json:"tool_pattern"`
	ResourcePattern string `json:"resource_pattern,omitempty"`
}

// GrantOption is one way the daemon offers to answer an approval.
type GrantOption struct {
	// Scope is once, session or local (the rule is written to the
	// project's local settings file).
	Scope string    `json:"scope"`
	Rule  *RuleSpec `json:"rule,omitempty"`
	// SettingsRules are the rules a local answer writes to
	// permissions.allow; AddDir the directory a session answer adds to
	// the working directories; ThenMode the mode the answer switches to.
	SettingsRules []string `json:"settings_rules,omitempty"`
	AddDir        string   `json:"add_dir,omitempty"`
	ThenMode      string   `json:"then_mode,omitempty"`
	Label         string   `json:"label"`
	// Hint is shown dimmed after the label.
	Hint string `json:"hint,omitempty"`
}

// ToolAbout introduces a tool in its permission prompt.
type ToolAbout struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	// DefaultNo: No comes first and is selected, and no rule is
	// offered; the approval's reason says why.
	DefaultNo bool `json:"default_no,omitempty"`
	// MCPSkill is set on a Skill call of a skill an MCP server serves:
	// an approval is for this version only (feature
	// mcp_skill_versions).
	MCPSkill *MCPSkillAbout `json:"mcp_skill,omitempty"`
}

// MCPSkillAbout is the MCP skill a prompt is about.
type MCPSkillAbout struct {
	Name        string `json:"name"`
	Server      string `json:"server"`
	URI         string `json:"uri,omitempty"`
	Version     string `json:"version"`
	Files       int    `json:"files"`
	Description string `json:"description,omitempty"`
	ServerRule  string `json:"server_rule,omitempty"`
	Source      string `json:"source,omitempty"`
	Changed     bool   `json:"changed,omitempty"`
}

// Approval is an approval request with its prompt details.
type Approval struct {
	ID             string          `json:"id"`
	SessionID      string          `json:"session_id"`
	TurnID         string          `json:"turn_id"`
	Tool           string          `json:"tool"`
	Operation      string          `json:"operation"`
	Resource       string          `json:"resource"`
	State          string          `json:"state"` // PENDING|APPROVED|DENIED|EXPIRED|CANCELLED
	RequestedBy    string          `json:"requested_by"`
	ResolvedBy     string          `json:"resolved_by,omitempty"`
	ResolutionNote string          `json:"resolution_note,omitempty"`
	CreatedAt      time.Time       `json:"created_at"`
	UpdatedAt      time.Time       `json:"updated_at"`
	ResolvedAt     *time.Time      `json:"resolved_at,omitempty"`
	ExpiresAt      time.Time       `json:"expires_at"`
	CallID         string          `json:"call_id,omitempty"`
	Input          json.RawMessage `json:"input"`
	Summary        string          `json:"summary,omitempty"`
	// Title is "Bash command", "Edit file", "Create file", "Overwrite
	// file", "Read file", "Fetch" or "Tool use".
	Title string `json:"title"`
	// Risk is low|medium|high; a high-risk prompt should focus "No".
	Risk         string        `json:"risk"`
	Reason       string        `json:"reason"`
	Effects      []string      `json:"effects"`
	GrantOptions []GrantOption `json:"grant_options"`
	ThenModes    []string      `json:"then_modes"`
	// DenyOptions lists the refusals offered beyond the plain one, in
	// the order to show them (auto mode's choice about reads outside
	// the working directories). AutoBlock: the daemon blocks the request
	// by itself at ExpiresAt.
	DenyOptions []DenyOption `json:"deny_options,omitempty"`
	AutoBlock   bool         `json:"auto_block,omitempty"`
	// About is what the prompt says about a tool that is not sxh's own
	// (an MCP tool): its display name and the server's description.
	About *ToolAbout `json:"about,omitempty"`
	// Applied is what the decision applied: {scope, grant_id?, rule?,
	// then_mode?}; empty before a decision.
	Applied json.RawMessage `json:"applied"`
}

// ApprovalListOptions filters permission.list.
type ApprovalListOptions struct {
	SessionID string `json:"session_id,omitempty"`
	State     string `json:"state,omitempty"`
}

// PermissionList lists approvals.
func (c *Client) PermissionList(ctx context.Context, opts ApprovalListOptions) ([]Approval, error) {
	var out struct {
		Approvals []Approval `json:"approvals"`
	}
	if err := c.Do(ctx, "permission.list", opts, &out); err != nil {
		return nil, err
	}
	return out.Approvals, nil
}

// PermissionGet loads one approval.
func (c *Client) PermissionGet(ctx context.Context, approvalID string) (*Approval, error) {
	var out Approval
	if err := c.Do(ctx, "permission.get", map[string]any{"approval_id": approvalID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DenyOption is one refusal an approval offers: ID names the
// permission.deny parameter to set ("" for the plain refusal).
type DenyOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

// ScopeOutsideReads answers auto mode's choice about reads outside the
// working directories with "keep allowing"; DenyBlockOutsideReads is the
// deny option that blocks them from now on.
const (
	ScopeOutsideReads     = "outside_reads"
	DenyBlockOutsideReads = "block_outside_reads"
)

// ApproveOptions are the optional fields of permission.approve.
type ApproveOptions struct {
	Note string `json:"note,omitempty"`
	// Scope is once (default), session or workspace (a grant is created),
	// or outside_reads where the approval offers it.
	Scope string `json:"scope,omitempty"`
	// Rule overrides the rule the daemon offered for Scope.
	Rule *RuleSpec `json:"rule,omitempty"`
	// ThenMode switches the session's mode (acceptEdits|default) in the
	// same transaction.
	ThenMode string `json:"then_mode,omitempty"`
	// UpdatedInput replaces the call's input (feature
	// approval_updated_input): Claude Code's updatedInput.
	UpdatedInput json.RawMessage `json:"updated_input,omitempty"`
}

// PermissionApprove approves a pending request (approver role).
func (c *Client) PermissionApprove(ctx context.Context, approvalID string, opts ApproveOptions) (*Approval, error) {
	params := struct {
		ApprovalID string `json:"approval_id"`
		ApproveOptions
	}{approvalID, opts}
	var out Approval
	if err := c.Do(ctx, "permission.approve", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PermissionDeny denies a pending request (approver role); note reaches
// the model.
func (c *Client) PermissionDeny(ctx context.Context, approvalID, note string) (*Approval, error) {
	var out Approval
	if err := c.Do(ctx, "permission.deny", map[string]any{"approval_id": approvalID, "note": note}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// DenyOptions are the optional fields of permission.deny.
type DenyOptions struct {
	Note string `json:"note,omitempty"`
	// BlockOutsideReads chooses the deny option block_outside_reads.
	BlockOutsideReads bool `json:"block_outside_reads,omitempty"`
}

// PermissionDenyWith denies a pending request with one of the refusals
// it offers (Approval.DenyOptions).
func (c *Client) PermissionDenyWith(ctx context.Context, approvalID string, opts DenyOptions) (*Approval, error) {
	params := struct {
		ApprovalID string `json:"approval_id"`
		DenyOptions
	}{approvalID, opts}
	var out Approval
	if err := c.Do(ctx, "permission.deny", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// Rule is one permission rule with its source.
type Rule struct {
	ID              string `json:"id"`
	Source          string `json:"source"` // session|workspace|settings|config
	ToolPattern     string `json:"tool_pattern"`
	ResourcePattern string `json:"resource_pattern,omitempty"`
	// Rule, Scope, File and Match describe a settings rule (source
	// "settings"): the rule as written, its settings scope and file, and
	// how resource_pattern is matched ("", "path" or "domain"). Change
	// such rules with SettingsUpdate.
	Rule             string     `json:"rule,omitempty"`
	Scope            string     `json:"scope,omitempty"`
	File             string     `json:"file,omitempty"`
	Match            string     `json:"match,omitempty"`
	Effect           string     `json:"effect"` // allow|ask|deny
	ToolEffects      []string   `json:"tool_effects,omitempty"`
	Removable        bool       `json:"removable"`
	CreatedBy        string     `json:"created_by,omitempty"`
	SourceApprovalID string     `json:"source_approval_id,omitempty"`
	WorkspacePath    string     `json:"workspace_path,omitempty"`
	CreatedAt        *time.Time `json:"created_at,omitempty"`
	ExpiresAt        *time.Time `json:"expires_at,omitempty"`
}

// Rules is the result of permission.rules.list.
type Rules struct {
	SessionID     string   `json:"session_id"`
	Mode          string   `json:"mode"`
	ModeSource    string   `json:"mode_source"` // session|parent|default
	Modes         []string `json:"modes"`
	BypassAllowed bool     `json:"bypass_allowed"`
	DefaultEffect string   `json:"default_effect"`
	Rules         []Rule   `json:"rules"`
	Protected     struct {
		Dirs  []string `json:"dirs"`
		Files []string `json:"files"`
	} `json:"protected"`
}

// PermissionRules lists a session's mode and rules (evaluation order).
func (c *Client) PermissionRules(ctx context.Context, sessionID string) (*Rules, error) {
	var out Rules
	if err := c.Do(ctx, "permission.rules.list", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// PermissionRuleAdd adds a session or workspace rule (approver role).
func (c *Client) PermissionRuleAdd(ctx context.Context, sessionID, scope string, rule RuleSpec, effect string) (*Rule, error) {
	params := map[string]any{
		"session_id": sessionID, "scope": scope, "tool_pattern": rule.ToolPattern,
		"resource_pattern": rule.ResourcePattern, "effect": effect,
	}
	var out struct {
		Rule Rule `json:"rule"`
	}
	if err := c.Do(ctx, "permission.rules.add", params, &out); err != nil {
		return nil, err
	}
	return &out.Rule, nil
}

// PermissionRuleRemove removes a session or workspace rule (approver
// role).
func (c *Client) PermissionRuleRemove(ctx context.Context, sessionID, ruleID string) (*Rule, error) {
	var out struct {
		Rule Rule `json:"rule"`
	}
	if err := c.Do(ctx, "permission.rules.remove", map[string]any{"session_id": sessionID, "rule_id": ruleID}, &out); err != nil {
		return nil, err
	}
	return &out.Rule, nil
}

// Blocked is one recent policy denial (permission.blocked event).
type Blocked struct {
	Sequence   int64    `json:"sequence"`
	OccurredAt int64    `json:"occurred_at"` // Unix nanoseconds
	SessionID  string   `json:"session_id"`
	TurnID     string   `json:"turn_id"`
	CallID     string   `json:"call_id"`
	Tool       string   `json:"tool"`
	Resource   string   `json:"resource"`
	Summary    string   `json:"summary"`
	Title      string   `json:"title"`
	Reason     string   `json:"reason"`
	Source     string   `json:"source"` // session|workspace|config|mode|protected|default|classifier
	RuleID     string   `json:"rule_id"`
	Mode       string   `json:"mode"`
	Risk       string   `json:"risk"`
	Effects    []string `json:"effects"`
	// HookEvent and Command name the hook of a hook's denial (source
	// "hook").
	HookEvent string `json:"hook_event,omitempty"`
	Command   string `json:"command,omitempty"`
}

// PermissionBlocked lists a session's recent policy denials, newest
// first (limit <= 0: 50).
func (c *Client) PermissionBlocked(ctx context.Context, sessionID string, limit int) ([]Blocked, error) {
	var out struct {
		Blocked []Blocked `json:"blocked"`
	}
	if err := c.Do(ctx, "permission.blocked.list", map[string]any{"session_id": sessionID, "limit": limit}, &out); err != nil {
		return nil, err
	}
	return out.Blocked, nil
}

// BlockedRetry is the outcome of PermissionBlockedRetry.
type BlockedRetry struct {
	Calls        []string `json:"calls"`
	AtNextPrompt bool     `json:"at_next_prompt"`
	TurnID       string   `json:"turn_id"`
	ItemID       string   `json:"item_id"`
}

// PermissionBlockedRetry approves calls the auto mode classifier blocked
// (sequences from PermissionBlocked) for a retry: the model is told it
// may retry the exact calls and the classifier reviews them again; no
// rule is added. With retry and an idle session a turn starts at once.
// Approver role.
func (c *Client) PermissionBlockedRetry(ctx context.Context, sessionID string, sequences []int64, retry bool) (*BlockedRetry, error) {
	var out BlockedRetry
	if err := c.Do(ctx, "permission.blocked.retry", map[string]any{"session_id": sessionID, "sequences": sequences, "retry": retry}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// TrustEntry is one project configuration file trusting would load.
type TrustEntry struct {
	Kind   string `json:"kind"`
	Path   string `json:"path"`
	Detail string `json:"detail,omitempty"`
}

// Trust is a workspace trust status.
type Trust struct {
	Path        string       `json:"path"`
	Trusted     bool         `json:"trusted"`
	Decided     bool         `json:"decided"`
	DecidedPath string       `json:"decided_path,omitempty"`
	DecidedBy   string       `json:"decided_by,omitempty"`
	DecidedAt   *time.Time   `json:"decided_at,omitempty"`
	Inherited   bool         `json:"inherited"`
	Required    bool         `json:"required"`
	Home        bool         `json:"home,omitempty"` // the home folder: a Yes is never recorded
	Loads       []TrustEntry `json:"loads"`
}

// WorkspaceTrustGet returns the trust status of a directory and what
// trusting it would load.
func (c *Client) WorkspaceTrustGet(ctx context.Context, path string) (*Trust, error) {
	var out Trust
	if err := c.Do(ctx, "workspace.trust.get", map[string]any{"path": path}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// WorkspaceTrustSet records a trust decision for a directory (admin
// connection).
func (c *Client) WorkspaceTrustSet(ctx context.Context, path string, trusted bool) (*Trust, error) {
	var out Trust
	if err := c.Do(ctx, "workspace.trust.set", map[string]any{"path": path, "trusted": trusted}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ExternalImports are the files outside a folder that its instruction
// files import, and whether the user lets them load.
type ExternalImports struct {
	Path     string   `json:"path"`
	Files    []string `json:"files"`
	Approved bool     `json:"approved"`
	Asked    bool     `json:"asked"`
}

// WorkspaceImportsGet returns the external imports of a folder (feature
// external_imports).
func (c *Client) WorkspaceImportsGet(ctx context.Context, path string) (*ExternalImports, error) {
	var out ExternalImports
	if err := c.Do(ctx, "workspace.imports.get", map[string]any{"path": path}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// WorkspaceImportsSet records whether a folder's external imports load
// (admin connection).
func (c *Client) WorkspaceImportsSet(ctx context.Context, path string, approved bool) (*ExternalImports, error) {
	var out ExternalImports
	if err := c.Do(ctx, "workspace.imports.set", map[string]any{"path": path, "approved": approved}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// CodeUntrustedWorkspace is the error code of session.create on an
// untrusted workspace (workspace.require_trust); data is {path}.
const CodeUntrustedWorkspace = -32006

// IsUntrustedWorkspace reports a session.create refused because the
// workspace is not trusted.
func IsUntrustedWorkspace(err error) bool { return hasCode(err, CodeUntrustedWorkspace) }
