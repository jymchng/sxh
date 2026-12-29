package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/teams"
)

// The permissions module wires the permission modes, the
// permission_mode validator (bypassPermissions needs an admin attachment
// or permissions.allow_bypass), the configured default mode and the
// plan-mode system-prompt section. The policy itself is enforced by the
// permissions service in Check, for every tool call. Protocol routes live
// in internal/server/routes_permissions.go.

func init() {
	RegisterModule("permissions", func() Module { return &permissionsModule{} })
}

// Error code of a request refused by policy (jsonrpc CodeDenied).
const codeDenied = -32004

type permissionsModule struct{}

func (permissionsModule) Name() string { return "permissions" }

func (permissionsModule) Init(s *Services) error {
	mode, err := permissions.ParseMode(s.cfg.Permissions.DefaultMode)
	if err != nil {
		return err
	}
	s.perms.SetDefaultMode(mode)
	for _, m := range permissions.Modes() {
		s.RegisterPermissionMode(string(m))
	}
	s.RegisterConfigValidator(ConfigPermissionMode, s.validatePermissionMode)
	s.RegisterConfigValidator(ConfigPlanModeInstructions, func(_ context.Context, c ConfigCheck) error {
		if len(c.Value) > maxSystemPrompt {
			return fmt.Errorf("plan_mode_instructions exceeds %d bytes", maxSystemPrompt)
		}
		return nil
	})
	// A launch that makes bypassPermissions available without starting
	// in it (--allow-dangerously-skip-permissions) says so with this key:
	// plan mode then runs without prompts, as in Claude Code. It is only
	// ever set, and only by a caller that may select the mode.
	s.RegisterConfigValidator(permissions.ConfigBypassStarted, func(ctx context.Context, c ConfigCheck) error {
		if c.Value != "true" {
			return fmt.Errorf(`%s can only be set to "true"`, permissions.ConfigBypassStarted)
		}
		if caller, _ := CallerFrom(ctx); !s.BypassAllowed(caller.Role) {
			return NewCodedError(codeDenied, "denied",
				"bypassPermissions requires an admin attachment or the permissions.allow_bypass configuration")
		}
		return nil
	})
	s.RegisterConfigValidator(ConfigPlanModeRequired, func(_ context.Context, c ConfigCheck) error {
		switch c.Value {
		case "", "true", "false":
			return nil
		}
		return fmt.Errorf(`plan_mode_required must be "true" or "false"`)
	})
	s.AddHooks(&agent.Hooks{Notices: []agent.Notice{
		{Kind: NoticePlanMode, Order: agent.NoticeOrderPlanMode, Build: s.planModeNotice},
		{Kind: NoticePlanReference, Order: agent.NoticeOrderPlanReference, Build: s.planReferenceNotice},
	}})
	s.wirePermissionSettings()
	return nil
}

func (permissionsModule) Recover(context.Context) error { return nil }
func (permissionsModule) Close(context.Context) error   { return nil }

// BypassAllowed reports whether a caller attached with role may select
// bypassPermissions: always with permissions.allow_bypass, otherwise
// only an admin attachment.
func (s *Services) BypassAllowed(role attachment.Role) bool {
	return s.cfg.Permissions.AllowBypass || role == attachment.Admin
}

// validatePermissionMode guards bypassPermissions. The core validator
// already rejects unknown modes.
func (s *Services) validatePermissionMode(ctx context.Context, c ConfigCheck) error {
	if c.Value != string(permissions.ModePlan) && c.Effective(ConfigPlanModeRequired) == "true" && c.Session != nil {
		if mode, _, err := s.PermissionMode(ctx, c.Session.ID); err == nil && mode == permissions.ModePlan {
			return NewCodedError(codeDenied, "denied", "plan mode is required before implementation: present a plan with ExitPlanMode and have it approved")
		}
	}
	if c.Value != string(permissions.ModeBypass) {
		return nil
	}
	caller, _ := CallerFrom(ctx)
	if s.BypassAllowed(caller.Role) {
		return nil
	}
	return NewCodedError(codeDenied, "denied",
		"bypassPermissions requires an admin attachment or the permissions.allow_bypass configuration")
}

// NoticePlanReference is the kind of the plan file reference given after
// a compaction (Claude Code's plan_file_reference).
const NoticePlanReference = "plan_file_reference"

// planReferenceNotice gives the session's plan file after a compaction,
// as Claude Code does, once per compaction (the state is its id).
func (s *Services) planReferenceNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	path, exists := s.planFileOf(info.SessionID)
	if !exists || path == "" {
		return "", announced, nil
	}
	id, _ := s.LatestCompaction(ctx, info.SessionID)
	if id == "" || id == announced {
		return "", announced, nil
	}
	content, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(content)) == "" {
		return "", announced, nil
	}
	return "A plan file exists from plan mode at: " + path + "\n\nPlan contents:\n\n" + string(content) +
		"\n\nIf this plan is relevant to the current work and not already complete, continue working on it.", id, nil
}

// NoticePlanMode is the kind of the plan-mode reminders (Claude Code's
// plan_mode, plan_mode_reentry and plan_mode_exit attachments).
const NoticePlanMode = "plan_mode"

// Claude Code's plan-mode reminder cadence (bundle bXo): a reminder
// after every planTurnsBetween user prompts, the full one every
// planFullEvery reminders, the short one between.
const (
	planTurnsBetween = 5
	planFullEvery    = 5
)

// planModeNotice gives Claude Code's plan-mode reminders: the full one
// when the session enters plan mode (after the re-entry text when an
// earlier planning left a plan file), then one every five user prompts,
// and the exit text when the session leaves plan mode. Its state is
// "plan <reminders> <turn of the last one>" while planning, "exited"
// after.
func (s *Services) planModeNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	mode, source, err := s.PermissionMode(ctx, info.SessionID)
	if err != nil {
		return "", announced, nil
	}
	fields := strings.Fields(announced)
	planning := len(fields) == 3 && fields[0] == "plan"
	path, exists := s.planFileOf(info.SessionID)
	if mode != permissions.ModePlan {
		// The exit text follows a turn in plan mode, or any change from
		// plan mode since the last one (ConfigPlanExits; state
		// "exited <count>").
		exits := ""
		if sess, err := s.SessionGet(ctx, info.SessionID); err == nil {
			exits = sess.Config[permissions.ConfigPlanExits]
		}
		seen := ""
		if len(fields) == 2 && fields[0] == "exited" {
			seen = fields[1]
		}
		if planning || (exits != "" && exits != seen) {
			state := "exited"
			if exits != "" {
				state += " " + exits
			}
			return permissions.PlanModeExit(path, exists), state, nil
		}
		return "", announced, nil
	}
	sub := source == permissions.ModeSourceParent
	exitOffered := s.exitPlanOffered(ctx, info.SessionID)
	workflow := ""
	if sess, err := s.SessionGet(ctx, info.SessionID); err == nil {
		workflow = sess.Config[ConfigPlanModeInstructions]
		sub = sub || sess.ParentSessionID != ""
	}
	full := func() string {
		switch {
		case sub && path != "":
			return permissions.PlanModeSubagentFile(path, exists)
		case sub:
			return permissions.PlanModeSubagentInstructions
		}
		return permissions.PlanModeInstructionsFor(path, exists, workflow, exitOffered)
	}
	if !planning {
		text := full()
		if len(fields) > 0 && fields[0] == "exited" && exists && !sub {
			text = permissions.PlanModeReentry(path) + "\n\n" + text
		}
		return text, "plan 1 " + info.TurnID, nil
	}
	if info.Iteration > 1 || fields[2] == info.TurnID {
		return "", announced, nil
	}
	turns, err := s.TurnList(ctx, info.SessionID, planTurnsBetween+1)
	if err != nil {
		return "", announced, nil
	}
	since := 0
	for _, t := range turns {
		if t.ID == fields[2] {
			break
		}
		if src := t.Metadata["source"]; src == "" || src == SourceUser {
			since++
		}
	}
	if since < planTurnsBetween {
		return "", announced, nil
	}
	n, _ := strconv.Atoi(fields[1])
	n++
	state := "plan " + strconv.Itoa(n) + " " + info.TurnID
	if n%planFullEvery == 1 || sub {
		return full(), state, nil
	}
	return permissions.PlanModeSparseFor(path, exitOffered), state, nil
}

// exitPlanOffered reports whether the session is offered ExitPlanMode.
// A non-interactive session ("sxh -p", or a subagent of one) is not,
// unless a permission prompt tool answers it and there are no channels
// (the extensions module's filterNobodyAnswers, Claude Code's qtr).
// Claude Code 2.1.347 then tells the model to give its plan in the
// reply rather than look for the tool (D347-36).
func (s *Services) exitPlanOffered(ctx context.Context, sessionID string) bool {
	nonInteractive, promptTool, channels := false, "", false
	for depth, id := 0, sessionID; id != "" && depth < 16; depth++ {
		sess, err := s.SessionGet(ctx, id)
		if err != nil {
			break
		}
		nonInteractive = nonInteractive || sess.Config[ConfigNonInteractive] == "true"
		channels = channels || strings.Trim(sess.Config[configMCPChannels], " \n,") != ""
		if promptTool == "" {
			promptTool = sess.Config[configPermissionPromptTool]
		}
		id = sess.ParentSessionID
	}
	return !nonInteractive || (promptTool != "" && !channels)
}

// NobodyAnswers reports a session whose plan approval nobody can give: a
// non-interactive one (or a subagent of one) without a permission prompt
// tool.
func (s *Services) NobodyAnswers(ctx context.Context, sessionID string) bool {
	return !s.exitPlanOffered(ctx, sessionID)
}

// configMCPChannels is the extensions module's mcp_channels key
// (--channels).
const configMCPChannels = "mcp_channels"

// Session configuration of Claude Code's plan-mode flags (feature
// "plan_mode_flags").
const (
	// ConfigPlanModeInstructions replaces the workflow part of the
	// plan-mode instructions (--plan-mode-instructions); the read-only
	// preamble, the plan file information and the ExitPlanMode footer stay.
	ConfigPlanModeInstructions = "plan_mode_instructions"
	// ConfigPlanModeRequired ("true", --plan-mode-required): while the
	// session is in plan mode it leaves it only through an approved
	// plan (ExitPlanMode); session.configure cannot switch it out.
	ConfigPlanModeRequired = "plan_mode_required"
)

// PermissionMode returns the effective permission mode of a session and
// where it comes from (session, parent or default).
func (s *Services) PermissionMode(ctx context.Context, sessionID string) (permissions.Mode, string, error) {
	sess, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sessionID)
	if err != nil {
		if errors.Is(err, sqlite.ErrNotFound) {
			return "", "", ErrNotFound
		}
		return "", "", err
	}
	m, src := s.perms.ModeOf(ctx, s.db.SQL(), sess)
	return m, src, nil
}

// SetPermissionModeTx sets a session's permission_mode inside tx and
// appends session.config_changed {session_id, changed: {permission_mode},
// by}. Callers run it serialized with the session actor (RunInSession)
// so it cannot race other session updates. Setting the current value is
// a no-op without an event.
func (s *Services) SetPermissionModeTx(ctx context.Context, tx *sqlite.Tx, sessionID, mode, by string) error {
	parsed, err := permissions.ParseMode(mode)
	if err != nil {
		return err
	}
	mode = string(parsed) // "manual" is stored as "default"
	sess, err := s.repos.Sessions.GetTx(ctx, tx, sessionID)
	if err != nil {
		return err
	}
	if sess.Status.Terminal() {
		return fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
	}
	if sess.Config[ConfigPermissionMode] == mode {
		return nil
	}
	if sess.Config == nil {
		sess.Config = map[string]string{}
	}
	prev := sess.Config[ConfigPermissionMode]
	sess.Config[ConfigPermissionMode] = mode
	changed := map[string]any{ConfigPermissionMode: mode}
	if sess.Config[ConfigTeammate] != "" && by != teams.LeadName {
		// As session.configure does (configure.go).
		mode = teammateModePicked(sess.Config, prev, mode, changed)
		if parsed, err = permissions.ParseMode(mode); err != nil {
			return err
		}
		if len(changed) == 0 {
			return nil
		}
	}
	permissions.NotePlanExit(sess.Config, prev, parsed, changed)
	// Bypass makes plan mode run without prompts from here on; plan mode
	// the model entered keeps its prompts (permissions.ModeSideEffects).
	permissions.ModeSideEffects(sess.Config, parsed, by, changed)
	sess.Touch()
	if err := s.repos.Sessions.UpdateTx(ctx, tx, sess); err != nil {
		return err
	}
	if by == "" {
		by = "system"
	}
	_, err = s.repos.Events.AppendTx(ctx, tx, sessionID, events.NewEvent{
		Type: event.SessionConfigChanged, Version: 1,
		Payload: marshalPayload(map[string]any{
			"session_id": sessionID, "changed": changed, "by": by,
		}),
	})
	return err
}

// ApprovalDecision is an authorised answer to an approval
// (permission.approve / permission.deny).
type ApprovalDecision struct {
	Approved bool
	Note     string
	// Scope is once (default), session or workspace.
	Scope string
	// Rule overrides the rule the daemon offered for Scope.
	Rule *permissions.RuleSpec
	// ThenMode switches the session's permission mode (acceptEdits or
	// default) atomically with the approval.
	ThenMode string
	// BlockOutsideReads (a refusal of the choice about reads outside the
	// working directories): write
	// permissions.blockReadsOutsideWorkingDirectories to the user
	// settings.
	BlockOutsideReads bool
	// UpdatedInput (an approval only, a JSON object) is the input the
	// tool runs with instead of the model's: Claude Code's updatedInput.
	UpdatedInput json.RawMessage
}

// ApprovalDecideWith applies an authorised decision: the approval, its
// grant (scope session|workspace) and the mode change (then_mode) are
// committed in one transaction. Invalid scope, rule or mode is
// ErrInvalidConfig (invalid params); a decided approval is ErrConflict.
func (s *Services) ApprovalDecideWith(ctx context.Context, id, by string, d ApprovalDecision) (*permission.Request, *sqlite.ApprovalDetail, error) {
	switch d.ThenMode {
	case "", string(permissions.ModeAcceptEdits), string(permissions.ModeDefault), string(permissions.ModeAuto):
	default:
		return nil, nil, fmt.Errorf("%w: then_mode must be acceptEdits, default or auto", ErrInvalidConfig)
	}
	cur, err := s.perms.Get(ctx, id)
	if err != nil {
		return nil, nil, ErrNotFound
	}
	if d.ThenMode == string(permissions.ModeAuto) && !s.perms.OffersThenMode(ctx, id, d.ThenMode) {
		return nil, nil, fmt.Errorf("%w: this request does not offer the switch to auto mode", ErrInvalidConfig)
	}
	// The answer of the prompt that changes what is asked later (Claude
	// Code's permission update): rules written to the project's local
	// settings file, a directory added to the session's working
	// directories, a mode switch that comes with it.
	if d.Approved && cur.State == permission.Pending && d.Scope != "" && d.Scope != permissions.ScopeOnce && d.Rule == nil {
		if opt := s.perms.OfferedOption(ctx, id, d.Scope); opt != nil {
			if err := s.applyGrantOption(ctx, cur, opt, by); err != nil {
				return nil, nil, err
			}
			if opt.ThenMode != "" && d.ThenMode == "" {
				d.ThenMode = opt.ThenMode
			}
		}
	}
	opts := permissions.DecideOptions{Approved: d.Approved, Note: d.Note, Scope: d.Scope, Rule: d.Rule, ThenMode: d.ThenMode, UpdatedInput: d.UpdatedInput}
	if d.BlockOutsideReads {
		if d.Approved || cur.State != permission.Pending || !s.perms.OffersOutsideReads(ctx, id) {
			return nil, nil, fmt.Errorf("%w: block_outside_reads answers the choice about reads outside the working directories", ErrInvalidConfig)
		}
		// As Claude Code: the read is refused either way; when the user
		// settings cannot be written the file tools are fenced for this
		// session only, and the model is told to say so.
		opts.BlockOutsideReads = true
		_, _, werr := s.SettingsUpdate(ctx, SettingsUpdateRequest{SessionID: cur.SessionID, Scope: string(settings.ScopeUser),
			Key: settings.KeyBlockOutsideReads, Op: string(settings.OpSet), Value: json.RawMessage("true"), By: by})
		if werr != nil {
			s.perms.BlockOutsideReadsFor(cur.SessionID)
			opts.BlockNote = fmt.Sprintf(" Tell the user: the setting could not be saved to user settings (%v); the file tools are fenced for this session only.", werr)
		}
	}
	if d.ThenMode != "" {
		mode := d.ThenMode
		opts.InTx = func(ctx context.Context, tx *sqlite.Tx, p *permission.Request) error {
			return s.SetPermissionModeTx(ctx, tx, p.SessionID, mode, by)
		}
	}
	decide := func(ctx context.Context) (any, error) { return s.perms.DecideWith(ctx, id, by, opts) }
	var out any
	if d.ThenMode != "" {
		// The mode change writes the session row: serialize it with the
		// session actor.
		out, err = s.RunInSession(ctx, cur.SessionID, decide)
	} else {
		out, err = decide(ctx)
	}
	if err != nil {
		switch {
		case errors.Is(err, permissions.ErrUnknownApproval), errors.Is(err, sqlite.ErrNotFound):
			return nil, nil, ErrNotFound
		case errors.Is(err, permissions.ErrAlreadyResolved):
			return nil, nil, fmt.Errorf("%w: %v", ErrConflict, err)
		case errors.Is(err, permissions.ErrInvalidDecision), errors.Is(err, permissions.ErrInvalidGrant):
			return nil, nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
		}
		return nil, nil, err
	}
	p := out.(*permission.Request)
	detail, _ := s.perms.Detail(ctx, p.ID)
	return p, detail, nil
}

// applyGrantOption does what an answer of a prompt promises beyond the
// approval itself: it writes the answer's rules to permissions.allow of
// the project's local settings file (.sxh/settings.local.json; Claude
// Code's destination localSettings) and adds its directory to the
// session's working directories. A rule that cannot be saved fails the
// decision: the prompt stays open and says why.
func (s *Services) applyGrantOption(ctx context.Context, p *permission.Request, opt *permissions.GrantOption, by string) error {
	if len(opt.SettingsRules) > 0 {
		raw, err := json.Marshal(opt.SettingsRules)
		if err != nil {
			return err
		}
		// "Allow this version" of an MCP skill saves to the user
		// settings (Claude Code's destination userSettings).
		scope := settings.ScopeLocal
		if opt.Scope == permissions.ScopeUser {
			scope = settings.ScopeUser
		}
		if _, _, err := s.SettingsUpdate(ctx, SettingsUpdateRequest{SessionID: p.SessionID, Scope: string(scope),
			Key: settings.KeyAllow, Op: string(settings.OpAdd), Value: raw, By: by}); err != nil {
			return err
		}
		s.log.Info("permissions: rule saved to the settings", "scope", string(scope), "rules", opt.SettingsRules, "by", by, "session", p.SessionID)
	}
	if opt.AddDir != "" {
		// A directory that is a working directory already (Claude Code
		// offers the answer for a write inside them too) adds nothing.
		if _, err := s.SessionAddDir(ctx, p.SessionID, opt.AddDir, by); err != nil {
			s.log.Info("permissions: directory not added", "dir", opt.AddDir, "error", err.Error(), "session", p.SessionID)
		}
	}
	return nil
}

// ApprovalDetail returns the prompt details of an approval (nil when the
// approval predates them).
func (s *Services) ApprovalDetail(ctx context.Context, id string) *sqlite.ApprovalDetail {
	d, err := s.perms.Detail(ctx, id)
	if err != nil {
		return nil
	}
	return d
}

// PermissionRulesView is what permission.rules.list reports.
type PermissionRulesView struct {
	SessionID     string
	WorkspacePath string
	Mode          permissions.Mode
	ModeSource    string
	Modes         []string
	BypassAllowed bool
	DefaultEffect permissions.Effect
	// Rules are in evaluation order: session grants, workspace grants,
	// configuration rules. Grants maps a grant rule id to its record.
	Rules  []permissions.PolicyRule
	Grants map[string]*sqlite.Grant
	// AutoMode is the auto mode state (nil without the auto mode module).
	AutoMode *AutoModeView
}

// PermissionRules lists the mode and every rule that applies to a
// session, with their sources. clientID (may be empty) is the caller,
// for BypassAllowed.
func (s *Services) PermissionRules(ctx context.Context, sessionID, clientID string) (*PermissionRulesView, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	mode, src := s.perms.ModeOf(ctx, s.db.SQL(), sess)
	rs, grants, err := s.perms.RuleSetFor(ctx, s.db.SQL(), sess.ID, sess.WorkspacePath)
	if err != nil {
		return nil, err
	}
	v := &PermissionRulesView{
		SessionID: sess.ID, WorkspacePath: sess.WorkspacePath, Mode: mode, ModeSource: src,
		Modes: s.PermissionModes(), DefaultEffect: rs.Default, Rules: rs.All(),
		Grants: make(map[string]*sqlite.Grant, len(grants)),
	}
	for _, g := range grants {
		v.Grants[g.ID] = g
	}
	var role attachment.Role
	if clientID != "" {
		if att, err := s.AttachmentFor(ctx, sess.ID, clientID); err == nil {
			role = att.Role
		}
	}
	v.BypassAllowed = s.BypassAllowed(role)
	if s.autoMode() != nil {
		am := s.AutoModeState(ctx, sess)
		v.AutoMode = &am
	}
	return v, nil
}

// PermissionRuleAdd creates a session or workspace rule through a
// session (permission.rules.add). Invalid rules are ErrInvalidConfig.
func (s *Services) PermissionRuleAdd(ctx context.Context, sessionID, scope string, rule permissions.RuleSpec, effect, by string) (*sqlite.Grant, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	eff, err := permissions.ParseEffect(effect)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	g, err := s.perms.AddGrant(ctx, permissions.GrantSpec{
		Scope: scope, SessionID: sess.ID, WorkspacePath: sess.WorkspacePath,
		ToolPattern: rule.ToolPattern, ResourcePattern: rule.ResourcePattern, Effect: eff, CreatedBy: by,
	})
	if errors.Is(err, permissions.ErrInvalidGrant) {
		return nil, fmt.Errorf("%w: %v", ErrInvalidConfig, err)
	}
	return g, err
}

// PermissionRuleRemove deletes a grant that applies to the session
// (permission.rules.remove). Unknown, foreign and configuration rules
// are ErrNotFound.
func (s *Services) PermissionRuleRemove(ctx context.Context, sessionID, ruleID, by string) (*sqlite.Grant, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	g, err := s.perms.RemoveGrant(ctx, sess.ID, sess.WorkspacePath, ruleID, by)
	if errors.Is(err, permissions.ErrUnknownGrant) {
		return nil, fmt.Errorf("%w: rule %s", ErrNotFound, ruleID)
	}
	return g, err
}

// PermissionBlocked lists a session's most recent policy denials
// (permission.blocked events), newest first.
func (s *Services) PermissionBlocked(ctx context.Context, sessionID string, limit int) ([]permissions.Blocked, error) {
	if _, err := s.SessionGet(ctx, sessionID); err != nil {
		return nil, err
	}
	return s.perms.RecentBlocked(ctx, sessionID, limit)
}
