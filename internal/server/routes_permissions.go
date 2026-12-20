package server

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/permission"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/permissions/automode"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Capability strings of the permissions area (docs/protocol/permissions.md).
const (
	FeaturePermissionModes   = "permission_modes"
	FeaturePermissionGrants  = "permission_grants"
	FeaturePermissionRules   = "permission_rules"
	FeaturePermissionBlocked = "permission_blocked"
	// FeaturePermissionBlockedRetry: permission.blocked.retry (approve
	// calls auto mode blocked for a retry, as Claude Code's /permissions).
	FeaturePermissionBlockedRetry = "permission_blocked_retry"
	// FeaturePermissionBlockedCard: permission.blocked carries
	// after_turn_card for a shell command the after-turn card asks about,
	// and permission.blocked.retry takes scope (once, session, always):
	// the card's answers (Claude Code 2.1.351).
	FeaturePermissionBlockedCard = "permission_blocked_card"
	// FeatureAutoMode: the "auto" permission mode (a classifier answers
	// in place of the permission prompt), session.create {interactive},
	// permission.rules.list {auto_mode} and permission.blocked source
	// "classifier" (docs/protocol/permissions.md, Auto mode).
	FeatureAutoMode = "auto_mode"
	// FeatureAutoModeUnchecked: permission.blocked carries
	// auto_mode_unchecked ("no_check_in_session" | "no_verdict") for a
	// call auto mode refused without a safety check.
	FeatureAutoModeUnchecked = "auto_mode_unchecked"
	// FeatureAutoModeRules: permission.rules.list {auto_mode.sections}
	// (the classifier's lists as configured, for the Auto mode tab of
	// /permissions) and permission.auto_mode.critique.
	FeatureAutoModeRules = "auto_mode_rules"
	// FeatureAutoDefaultNudge: an interactive session the user's
	// settings started in manual, accept edits or plan mode carries
	// metadata auto_default_nudge (that mode), for Claude Code 2.1.341's
	// "Make auto mode your default permission mode?".
	FeatureAutoDefaultNudge = "auto_default_nudge"
	// FeatureOutsideReadsChoice: auto mode's one-time choice about reads
	// outside the working directories (grant scope "outside_reads",
	// deny_options, permission.deny {block_outside_reads}), the
	// permissions.blockReadsOutsideWorkingDirectories setting, and
	// auto_block on approvals the daemon blocks at their deadline.
	FeatureOutsideReadsChoice = "permission_outside_reads_choice"
	// FeatureSettingsPolicy: the daemon applies
	// permissions.blockWritesOutsideWorkingDirectories,
	// permissions.denyInsteadOfPrompting and
	// allowManagedPermissionRulesOnly; rules carry not_in_effect.
	FeatureSettingsPolicy = "permission_settings_policy"
	// FeatureToolPathsOutside: the file tools take any path; one outside
	// the working directories is decided by the permission policy
	// (verdict source "working_dirs") instead of refused.
	FeatureToolPathsOutside = "tool_paths_outside"
	// FeatureToolReadBeforeWrite: Edit and Write refuse an
	// existing file the session has not read, or that changed since,
	// before any permission prompt (Claude Code's Edit and Write).
	FeatureToolReadBeforeWrite = "tool_read_before_write"
	// FeatureToolGrep: Grep takes Claude Code Grep's input and
	// gives its output (pattern, output_mode, context lines, head_limit).
	FeatureToolGrep = "tool_grep"
	// FeatureToolRead: Read is Claude Code's Read (numbered lines,
	// its limits and texts, images, PDFs, notebooks).
	FeatureToolRead = "tool_read"
	// FeatureToolGlob: Glob is Claude Code's Glob.
	FeatureToolGlob = "tool_glob"
	// FeatureToolNotebookEdit: NotebookEdit (Claude Code's NotebookEdit).
	FeatureToolNotebookEdit = "tool_notebook_edit"
)

func init() {
	RegisterRoutes("permissions", permissionRoutes)
	RegisterFeatures(FeaturePermissionModes, FeaturePermissionGrants, FeaturePermissionRules, FeaturePermissionBlocked, FeaturePermissionBlockedRetry, FeaturePermissionBlockedCard, FeatureAutoMode, FeatureAutoModeUnchecked, FeatureAutoModeRules, FeatureAutoDefaultNudge, FeatureOutsideReadsChoice, FeatureSettingsPolicy, FeatureToolPathsOutside, FeatureToolReadBeforeWrite, FeatureToolGrep, FeatureToolRead, FeatureToolGlob, FeatureToolNotebookEdit)
}

// permissionRoutes declares approvals (permission.list/get/approve/deny),
// rules and grants (permission.rules.*) and recent policy denials
// (permission.blocked.list).
func permissionRoutes(s *Server) []RouteSpec {
	app := s.app
	apr := attachment.Approver
	return []RouteSpec{
		{Method: methods.PermissionList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				State     string `json:"state"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.State != "" {
				if _, err := permission.ParseState(p.State); err != nil {
					return nil, jsonrpc.InvalidParams(err.Error())
				}
				p.State = strings.ToUpper(p.State)
			}
			list, err := app.ApprovalsList(ctx, p.SessionID, p.State)
			if err != nil {
				return nil, jsonrpc.InternalError(err.Error())
			}
			out := make([]*dto.ApprovalView, 0, len(list))
			for _, a := range list {
				out = append(out, approvalView(a, app.ApprovalDetail(ctx, a.ID)))
			}
			return map[string]any{"approvals": out}, nil
		}},
		{Method: methods.PermissionGet, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				ApprovalID string `json:"approval_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			a, err := app.ApprovalGet(ctx, p.ApprovalID)
			if err != nil {
				return nil, appErr(err)
			}
			return approvalView(a, app.ApprovalDetail(ctx, a.ID)), nil
		}},
		{Method: methods.PermissionApprove, Role: apr, Session: SessionFromApproval, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				ApprovalID string        `json:"approval_id"`
				Note       string        `json:"note"`
				Scope      string        `json:"scope"`
				Rule       *dto.RuleSpec `json:"rule"`
				ThenMode   string        `json:"then_mode"`
				// UpdatedInput replaces the call's input (feature
				// approval_updated_input).
				UpdatedInput json.RawMessage `json:"updated_input"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if len(p.UpdatedInput) > 0 && string(p.UpdatedInput) != "null" {
				var obj map[string]json.RawMessage
				if json.Unmarshal(p.UpdatedInput, &obj) != nil || obj == nil {
					return nil, jsonrpc.InvalidParams("updated_input must be a JSON object")
				}
			} else {
				p.UpdatedInput = nil
			}
			d := application.ApprovalDecision{Approved: true, Note: p.Note, Scope: p.Scope, ThenMode: p.ThenMode, UpdatedInput: p.UpdatedInput}
			if p.Rule != nil {
				d.Rule = &permissions.RuleSpec{ToolPattern: p.Rule.ToolPattern, ResourcePattern: p.Rule.ResourcePattern}
			}
			a, detail, err := app.ApprovalDecideWith(ctx, p.ApprovalID, clientOf(ctx), d)
			if err != nil {
				return nil, appErr(err)
			}
			return approvalView(a, detail), nil
		}},
		{Method: methods.PermissionDeny, Role: apr, Session: SessionFromApproval, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				ApprovalID string `json:"approval_id"`
				Note       string `json:"note"`
				// BlockOutsideReads answers the choice about reads
				// outside the working directories with "block from now
				// on" (deny_options).
				BlockOutsideReads bool `json:"block_outside_reads"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			a, detail, err := app.ApprovalDecideWith(ctx, p.ApprovalID, clientOf(ctx), application.ApprovalDecision{Note: p.Note, BlockOutsideReads: p.BlockOutsideReads})
			if err != nil {
				return nil, appErr(err)
			}
			return approvalView(a, detail), nil
		}},

		{Method: methods.PermissionRulesList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			v, err := app.PermissionRules(ctx, p.SessionID, ClientIDFrom(ctx))
			if err != nil {
				return nil, appErr(err)
			}
			return rulesListDTO(v), nil
		}},
		{Method: methods.PermissionRulesAdd, Role: apr, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID       string `json:"session_id"`
				Scope           string `json:"scope"`
				ToolPattern     string `json:"tool_pattern"`
				ResourcePattern string `json:"resource_pattern"`
				Effect          string `json:"effect"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			g, err := app.PermissionRuleAdd(ctx, p.SessionID, p.Scope,
				permissions.RuleSpec{ToolPattern: p.ToolPattern, ResourcePattern: p.ResourcePattern}, p.Effect, clientOf(ctx))
			if err != nil {
				return nil, appErr(err)
			}
			return map[string]any{"rule": grantRuleDTO(g)}, nil
		}},
		{Method: methods.PermissionRulesRemove, Role: apr, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				RuleID    string `json:"rule_id"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.RuleID == "" {
				return nil, jsonrpc.InvalidParams("rule_id is required")
			}
			g, err := app.PermissionRuleRemove(ctx, p.SessionID, p.RuleID, clientOf(ctx))
			if err != nil {
				return nil, appErr(err)
			}
			return map[string]any{"removed": true, "rule": grantRuleDTO(g)}, nil
		}},
		{Method: methods.PermissionBlockedList, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				Limit     int    `json:"limit"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			list, err := app.PermissionBlocked(ctx, p.SessionID, p.Limit)
			if err != nil {
				return nil, appErr(err)
			}
			out := make([]map[string]any, 0, len(list))
			for _, b := range list {
				m := map[string]any{}
				_ = json.Unmarshal(b.Payload, &m)
				m["sequence"] = b.Sequence
				m["occurred_at"] = b.OccurredAt
				out = append(out, m)
			}
			return map[string]any{"blocked": out}, nil
		}},
		{Method: methods.PermissionAutoModeCritique, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Model string `json:"model"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			res, err := app.AutoModeCritique(ctx, p.Model)
			if err != nil {
				return nil, jsonrpc.InternalError(err.Error())
			}
			return map[string]any{"custom": res.Custom, "text": res.Text, "model": res.Model}, nil
		}},
		{Method: methods.PermissionAutoModeRules, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			info := app.AutoModeRulesInfo(ctx)
			rules := func(r automode.Rules) dto.AutoModeRules {
				list := func(in []string) []string {
					if in == nil {
						return []string{}
					}
					return in
				}
				return dto.AutoModeRules{Allow: list(r.Allow), SoftDeny: list(r.SoftDeny), HardDeny: list(r.HardDeny), Environment: list(r.Environment)}
			}
			return map[string]any{"defaults": rules(info.Defaults), "config": rules(info.Config), "custom": info.Custom}, nil
		}},
		{Method: methods.PermissionAutoModeReset, Transport: attachment.Admin, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Apply bool `json:"apply"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			res, err := app.AutoModeReset(ctx, p.Apply)
			if err != nil {
				return nil, appErr(err)
			}
			return res, nil
		}},
		{Method: methods.PermissionBlockedRetry, Role: apr, Session: SessionParam, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID      string  `json:"session_id"`
				Sequences      []int64 `json:"sequences"`
				Retry          bool    `json:"retry"`
				Scope          string  `json:"scope"`
				ChildSessionID string  `json:"child_session_id"`
				IdempotencyKey string  `json:"idempotency_key"`
			}
			if err := DecodeParams(params, &p); err != nil {
				return nil, err
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			if p.Scope != "" {
				// An answer of the after-turn card (feature
				// permission_blocked_card): one command.
				if len(p.Sequences) != 1 {
					return nil, jsonrpc.InvalidParams("an after-turn card answer (scope) takes exactly one sequence")
				}
				res, err := app.PermissionBlockedRetryCard(ctx, p.SessionID, p.Sequences[0], p.Scope, p.ChildSessionID, p.IdempotencyKey)
				if err != nil {
					return nil, appErr(err)
				}
				return res, nil
			}
			res, err := app.PermissionBlockedRetry(ctx, p.SessionID, p.Sequences, p.Retry, p.IdempotencyKey)
			if err != nil {
				return nil, appErr(err)
			}
			return res, nil
		}},
	}
}

// approvalView joins an approval with its prompt details.
func approvalView(p *permission.Request, d *sqlite.ApprovalDetail) *dto.ApprovalView {
	v := &dto.ApprovalView{Approval: dto.FromApproval(p), ApprovalPrompt: dto.ApprovalPrompt{
		Effects: []string{}, GrantOptions: json.RawMessage("[]"), ThenModes: []string{}, Applied: json.RawMessage("{}"),
	}}
	if d == nil {
		return v
	}
	v.Title, v.Risk, v.Reason = d.Title, d.Risk, d.Reason
	if d.Effects != nil {
		v.Effects = d.Effects
	}
	if len(d.GrantOptions) > 0 && json.Valid(d.GrantOptions) {
		v.GrantOptions = d.GrantOptions
	}
	if len(d.Applied) > 0 && json.Valid(d.Applied) {
		v.Applied = d.Applied
	}
	v.ThenModes = permissions.ThenModes(p.Tool, d)
	v.About = d.About
	v.AutoBlock = p.State == permission.Pending && d.AutoBlock
	for _, o := range permissions.DenyOptions(d) {
		v.DenyOptions = append(v.DenyOptions, dto.DenyOption{ID: o.ID, Label: o.Label})
	}
	return v
}

func grantRuleDTO(g *sqlite.Grant) dto.Rule {
	created := g.CreatedAt
	return dto.Rule{
		ID: g.ID, Source: g.Scope, ToolPattern: g.ToolPattern, ResourcePattern: g.ResourcePattern,
		Effect: g.Effect, Removable: true, CreatedBy: g.CreatedBy, SourceApprovalID: g.SourceApprovalID,
		WorkspacePath: g.WorkspacePath, CreatedAt: &created, ExpiresAt: g.ExpiresAt,
	}
}

func rulesListDTO(v *application.PermissionRulesView) dto.RulesList {
	dirs, files := permissions.ProtectedPaths()
	out := dto.RulesList{
		SessionID: v.SessionID, Mode: string(v.Mode), ModeSource: v.ModeSource, Modes: v.Modes,
		BypassAllowed: v.BypassAllowed, DefaultEffect: string(v.DefaultEffect),
		Rules: make([]dto.Rule, 0, len(v.Rules)), Protected: dto.ProtectedPaths{Dirs: dirs, Files: files},
	}
	if am := v.AutoMode; am != nil {
		list := func(in []string) []string {
			if in == nil {
				return []string{}
			}
			return in
		}
		out.AutoMode = &dto.AutoMode{
			Available: am.Available, DisabledBy: am.DisabledBy,
			ClassifyAllShell: am.ClassifyAllShell, PlanUsesAuto: am.PlanUsesAuto,
			Rules: dto.AutoModeRules{Allow: list(am.Rules.Allow), SoftDeny: list(am.Rules.SoftDeny),
				HardDeny: list(am.Rules.HardDeny), Environment: list(am.Rules.Environment)},
			Custom: am.Custom, Provider: am.Provider, Model: am.Model,
			MaxConsecutiveDenials: permissions.MaxConsecutiveDenials, MaxTotalDenials: permissions.MaxTotalDenials,
			Sections: map[string]dto.AutoModeSection{},
		}
		defaults := automode.Defaults()
		for name, sec := range am.Sections {
			d := dto.AutoModeSection{Builtin: sec.Builtin, BuiltinOn: sec.BuiltinOn, Control: sec.Control, Source: sec.Source,
				Entries: make([]dto.AutoModeEntry, 0, len(sec.Entries)), User: list(sec.User), UserSet: sec.UserSet,
				Defaults: list(defaults.Section(name))}
			for _, e := range sec.Entries {
				d.Entries = append(d.Entries, dto.AutoModeEntry{Text: e.Text, Source: e.Source})
			}
			out.AutoMode.Sections[name] = d
		}
	}
	for _, r := range v.Rules {
		autoOff := v.Mode == permissions.ModeAuto && permissions.OffInAutoMode(r, v.AutoMode != nil && v.AutoMode.ClassifyAllShell)
		if g, ok := v.Grants[r.ID]; ok {
			d := grantRuleDTO(g)
			d.AutoOff = autoOff
			d.NotInEffect = r.NotInEffect
			out.Rules = append(out.Rules, d)
			continue
		}
		out.Rules = append(out.Rules, dto.Rule{
			AutoOff: autoOff, NotInEffect: r.NotInEffect,
			ID: r.ID, Source: string(r.Source), ToolPattern: r.ToolPattern, ResourcePattern: r.ResourcePattern,
			Effect: string(r.Effect), ToolEffects: r.ToolEffects,
			Rule: r.Text, Scope: r.Scope, File: r.File, Match: r.Match,
		})
	}
	return out
}
