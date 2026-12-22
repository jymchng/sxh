package dto

import (
	"encoding/json"
	"time"
)

// RuleSpec names the patterns of a permission rule.
type RuleSpec struct {
	ToolPattern     string `json:"tool_pattern"`
	ResourcePattern string `json:"resource_pattern,omitempty"`
}

// GrantOption is one way an approver may answer an approval, offered by
// the daemon with the request.
type GrantOption struct {
	Scope string    `json:"scope"` // once|session|workspace
	Rule  *RuleSpec `json:"rule,omitempty"`
	Label string    `json:"label"`
}

// ApprovalPrompt is what an approval prompt shows beyond the approval
// record. It is embedded in permission.requested, permission.list and
// permission.get.
type ApprovalPrompt struct {
	// Title is the human title: "Bash command", "Edit file", "Create
	// file", "Overwrite file", "Read file", "Fetch" or "Tool use".
	Title string `json:"title"`
	// Risk is low|medium|high. High-risk prompts should default to "No".
	Risk string `json:"risk"`
	// Reason says why the request asks.
	Reason string `json:"reason"`
	// Effects are the tool's declared effects.
	Effects []string `json:"effects"`
	// GrantOptions lists the scopes the daemon offers for this request.
	GrantOptions json.RawMessage `json:"grant_options"`
	// ThenModes lists the modes permission.approve may switch to with
	// then_mode (empty when none applies).
	ThenModes []string `json:"then_modes"`
	// DenyOptions lists the refusals offered beyond the plain one, in
	// the order to show them: {id, label}; id is the permission.deny
	// parameter to set ("" for the plain refusal). Empty for an ordinary
	// prompt.
	DenyOptions []DenyOption `json:"deny_options,omitempty"`
	// About is what the prompt says about a tool that is not sxh's own
	// (an MCP tool): {name, description}. Absent for the other tools.
	About json.RawMessage `json:"about,omitempty"`
	// AutoBlock: the daemon blocks the request by itself at expires_at
	// (a prompt that must not hold up an unattended session).
	AutoBlock bool `json:"auto_block,omitempty"`
	// Applied says what the decision applied: {scope, grant_id?,
	// then_mode?}. Empty object until decided.
	Applied json.RawMessage `json:"applied"`
}

// ApprovalView is an approval with its prompt details.
type ApprovalView struct {
	*Approval
	ApprovalPrompt
}

// Rule is one permission rule with its source.
type Rule struct {
	// ID identifies a removable rule (session and workspace grants).
	// Configuration rules have ids of the form "config:<n>" and cannot be
	// removed through the protocol.
	ID string `json:"id"`
	// Source is session|workspace|settings|config.
	Source          string `json:"source"`
	ToolPattern     string `json:"tool_pattern"`
	ResourcePattern string `json:"resource_pattern,omitempty"`
	// Rule, Scope and File describe a settings rule (source "settings"):
	// the rule as written ("Bash(npm run *)"), its settings scope
	// (user|project|local|managed) and that scope's file. Match says how
	// resource_pattern is matched: "" (glob), "path" or "domain". Such
	// rules are changed with settings.update, not permission.rules.*.
	// AutoOff: an allow rule that answers for nothing while the session
	// is in auto mode (it would let arbitrary code past the classifier).
	AutoOff bool `json:"auto_off,omitempty"`
	// NotInEffect: a rule listed but ignored, because managed settings
	// set allowManagedPermissionRulesOnly (a rule of another settings
	// file, or an allow rule of a grant or of the daemon configuration).
	NotInEffect bool   `json:"not_in_effect,omitempty"`
	Rule        string `json:"rule,omitempty"`
	Scope       string `json:"scope,omitempty"`
	File        string `json:"file,omitempty"`
	Match       string `json:"match,omitempty"`
	Effect      string `json:"effect"` // allow|ask|deny
	// ToolEffects restricts a configuration rule to tools declaring one
	// of these effects (read|write|shell|network|agent).
	ToolEffects []string `json:"tool_effects,omitempty"`
	Removable   bool     `json:"removable"`
	CreatedBy   string   `json:"created_by,omitempty"`
	// SourceApprovalID is the approval a grant was created with.
	SourceApprovalID string     `json:"source_approval_id,omitempty"`
	WorkspacePath    string     `json:"workspace_path,omitempty"`
	CreatedAt        *time.Time `json:"created_at,omitempty"`
	ExpiresAt        *time.Time `json:"expires_at,omitempty"`
}

// ProtectedPaths lists the built-in protected directory and file names:
// writes to them always ask.
type ProtectedPaths struct {
	Dirs  []string `json:"dirs"`
	Files []string `json:"files"`
}

// RulesList is the result of permission.rules.list.
type RulesList struct {
	SessionID string `json:"session_id"`
	// Mode is the session's effective permission mode; ModeSource says
	// where it comes from: session (set on the session), parent (plan
	// mode inherited from a parent session) or default (configuration).
	Mode       string `json:"mode"`
	ModeSource string `json:"mode_source"`
	// Modes lists the modes this daemon accepts; BypassAllowed says
	// whether the calling client may select bypassPermissions.
	Modes         []string `json:"modes"`
	BypassAllowed bool     `json:"bypass_allowed"`
	// DefaultEffect applies when no rule matches.
	DefaultEffect string `json:"default_effect"`
	// Rules are listed by layer: session grants, workspace grants,
	// settings rules (deny, ask, allow), configuration rules.
	Rules     []Rule         `json:"rules"`
	Protected ProtectedPaths `json:"protected"`
	// AutoMode is the state of the auto permission mode (feature
	// auto_mode).
	AutoMode *AutoMode `json:"auto_mode,omitempty"`
}

// TrustEntry is one project configuration file trusting would load.
type TrustEntry struct {
	Kind   string `json:"kind"` // instructions|permissions|hooks|mcp|commands|skills|settings
	Path   string `json:"path"`
	Detail string `json:"detail,omitempty"`
}

// Trust is the result of workspace.trust.get and workspace.trust.set.
type Trust struct {
	// Path is the canonical path the answer is about.
	Path    string `json:"path"`
	Trusted bool   `json:"trusted"`
	// Decided reports whether any decision covers the path; DecidedPath
	// is the directory it was recorded for (the path or an ancestor).
	Decided     bool       `json:"decided"`
	DecidedPath string     `json:"decided_path,omitempty"`
	DecidedBy   string     `json:"decided_by,omitempty"`
	DecidedAt   *time.Time `json:"decided_at,omitempty"`
	Inherited   bool       `json:"inherited"`
	// Required reports whether the daemon refuses sessions in untrusted
	// workspaces (config workspace.require_trust).
	Required bool `json:"required"`
	// Home: the path is the home folder of the daemon's user or contains
	// it; workspace.trust.set refuses trusted true there.
	Home bool `json:"home,omitempty"`
	// Loads lists what trusting the workspace would load.
	Loads []TrustEntry `json:"loads"`
	// RepoRoot is the git repository containing the path (its main
	// worktree's folder, or a bare repository's folder), when it is not
	// the path itself; Disclosures what the project settings
	// pre-approve (feature trust_disclosures; Claude Code's directory
	// trust prompt).
	RepoRoot    string `json:"repo_root,omitempty"`
	Disclosures any    `json:"disclosures,omitempty"`
	// Repository trust (feature repository_trust, Claude Code 2.1.341):
	// RepoTrusted reports a decision trusting the repository's root
	// (RepoRoot, or the path when it is that root); RepoHoldsHome that
	// the repository holds the home folder; RepoHigherUp the folders
	// above the path in the repository that hold skills or commands,
	// which load restricted while the repository is not trusted.
	RepoTrusted   bool     `json:"repo_trusted,omitempty"`
	RepoHoldsHome bool     `json:"repo_holds_home,omitempty"`
	RepoHigherUp  []string `json:"repo_higher_up,omitempty"`
}

// ExternalImports is the result of workspace.imports.get and
// workspace.imports.set (feature external_imports).
type ExternalImports struct {
	Path string `json:"path"`
	// Files are the files outside the folder that its instruction files
	// import, also through links and through each other.
	Files []string `json:"files"`
	// Approved: they load. Asked: the user has answered the question.
	Approved bool `json:"approved"`
	Asked    bool `json:"asked"`
}

// AutoMode is the auto permission mode as permission.rules.list reports
// it (feature auto_mode).
type AutoMode struct {
	// Available is false when the mode is turned off; DisabledBy names
	// what turns it off.
	Available  bool   `json:"available"`
	DisabledBy string `json:"disabled_by,omitempty"`
	// ClassifyAllShell: no allow rule answers for a shell command.
	// PlanUsesAuto: plan mode sends its prompts to the classifier.
	ClassifyAllShell bool `json:"classify_all_shell"`
	PlanUsesAuto     bool `json:"plan_uses_auto"`
	// Rules are the classifier's rule lists in use; Custom is true when
	// any of them is configured.
	Rules  AutoModeRules `json:"rules"`
	Custom bool          `json:"custom"`
	// Provider and Model are the configured classifier model ("" = the
	// session's).
	Provider string `json:"provider,omitempty"`
	Model    string `json:"model,omitempty"`
	// MaxConsecutiveDenials and MaxTotalDenials: after this many blocks
	// in a row, or in the session, the next blocked call asks the user.
	MaxConsecutiveDenials int `json:"max_consecutive_denials"`
	MaxTotalDenials       int `json:"max_total_denials"`
	// Sections are the four lists as configured, by name (allow,
	// soft_deny, hard_deny, environment): what a client shows and edits
	// on the Auto mode tab of /permissions.
	Sections map[string]AutoModeSection `json:"sections,omitempty"`
}

// AutoModeSection is one configured rule list of the classifier.
type AutoModeSection struct {
	// Builtin is the number of built-in entries; BuiltinOn says whether
	// they apply (no source sets the list, or one names "$defaults").
	Builtin   int  `json:"builtin"`
	BuiltinOn bool `json:"builtin_on"`
	// Control says who decides builtin_on: "empty" (nothing is
	// configured), "user" (the user settings: a client may switch it
	// with settings.update) or "other" (Source: "config", the daemon
	// configuration, or a settings scope).
	Control string `json:"control"`
	Source  string `json:"source,omitempty"`
	// Entries are the configured entries other than "$defaults".
	Entries []AutoModeEntry `json:"entries"`
	// User is the list the user settings set ("$defaults" included);
	// UserSet is false when they do not set it.
	User    []string `json:"user"`
	UserSet bool     `json:"user_set"`
	// Defaults are the built-in entries of the list.
	Defaults []string `json:"defaults"`
}

// AutoModeEntry is one configured entry: Source is "config" or the
// settings scope it comes from (only "user" entries can be edited).
type AutoModeEntry struct {
	Text   string `json:"text"`
	Source string `json:"source"`
}

// AutoModeRules are the four rule lists of the auto mode classifier.
type AutoModeRules struct {
	Allow       []string `json:"allow"`
	SoftDeny    []string `json:"soft_deny"`
	HardDeny    []string `json:"hard_deny"`
	Environment []string `json:"environment"`
}

// DenyOption is one refusal an approval offers (ApprovalPrompt.DenyOptions).
type DenyOption struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}
