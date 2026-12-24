package permissions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Grants are durable rules created by approvers: with an approval
// ("don't ask again", permission.approve scope session|workspace) or
// directly (permission.rules.add). A session grant lasts as long as its
// session; a workspace grant applies to every session of the same
// workspace path and survives restarts.

// ErrUnknownGrant is returned for unknown or foreign grant ids.
var ErrUnknownGrant = errors.New("permissions: unknown rule")

// ErrInvalidGrant marks a grant that cannot be stored.
var ErrInvalidGrant = errors.New("permissions: invalid rule")

// GrantSpec describes a grant to create.
type GrantSpec struct {
	// Scope is session or workspace.
	Scope string
	// SessionID is the session the grant is created through (and, for a
	// session grant, the session it applies to); WorkspacePath is that
	// session's workspace.
	SessionID        string
	WorkspacePath    string
	ToolPattern      string
	ResourcePattern  string
	Effect           Effect
	CreatedBy        string
	SourceApprovalID string
}

func grantRule(g *sqlite.Grant) PolicyRule {
	src := SourceSession
	if g.Scope == sqlite.GrantScopeWorkspace {
		src = SourceWorkspace
	}
	return withDomain(PolicyRule{ID: g.ID, Source: src, ToolPattern: g.ToolPattern, ResourcePattern: g.ResourcePattern, Effect: Effect(g.Effect)})
}

// withDomain reads a "domain:host" grant pattern as a web host rule.
func withDomain(r PolicyRule) PolicyRule {
	if host, ok := strings.CutPrefix(r.ResourcePattern, domainGrantPrefix); ok && host != "" && r.Match == "" {
		r.Match, r.ResourcePattern = MatchDomain, host
	}
	return r
}

func grantPayload(g *sqlite.Grant, eventSession string, extra map[string]any) json.RawMessage {
	m := map[string]any{
		"grant_id":           g.ID,
		"scope":              g.Scope,
		"session_id":         eventSession,
		"workspace_path":     g.WorkspacePath,
		"tool_pattern":       g.ToolPattern,
		"resource_pattern":   g.ResourcePattern,
		"effect":             g.Effect,
		"created_by":         g.CreatedBy,
		"source_approval_id": g.SourceApprovalID,
		"created_at":         g.CreatedAt.UnixNano(),
	}
	for k, v := range extra {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		return json.RawMessage("{}")
	}
	return b
}

// validateGrant checks a spec. An allow rule must name its tool with at
// least one literal character: a rule allowing every tool is what
// bypassPermissions is for, and that mode has its own guard.
func validateGrant(spec GrantSpec) error {
	switch spec.Scope {
	case ScopeSession:
		if spec.SessionID == "" {
			return fmt.Errorf("%w: a session rule needs a session", ErrInvalidGrant)
		}
	case ScopeWorkspace:
		if spec.WorkspacePath == "" {
			return fmt.Errorf("%w: a workspace rule needs a workspace path", ErrInvalidGrant)
		}
	default:
		return fmt.Errorf("%w: scope must be session or workspace", ErrInvalidGrant)
	}
	if err := ValidateRule(PolicyRule{ToolPattern: spec.ToolPattern, ResourcePattern: spec.ResourcePattern, Effect: spec.Effect}); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidGrant, err)
	}
	if spec.Effect == Allow {
		if _, literals := rankPattern(spec.ToolPattern); literals == 0 {
			return fmt.Errorf("%w: an allow rule must name a tool (use the bypassPermissions mode to allow everything)", ErrInvalidGrant)
		}
	}
	return nil
}

// insertGrantTx stores the grant described by spec and appends
// permission.grant_added to the spec's session, inside the caller's
// transaction. An identical active grant is reused (created=false, no
// event).
func (s *Service) insertGrantTx(ctx context.Context, tx *sqlite.Tx, spec GrantSpec) (g *sqlite.Grant, created bool, err error) {
	if err := validateGrant(spec); err != nil {
		return nil, false, err
	}
	g = &sqlite.Grant{
		ID: domain.NewID("grt"), Scope: spec.Scope,
		ToolPattern: spec.ToolPattern, ResourcePattern: spec.ResourcePattern, Effect: string(spec.Effect),
		CreatedBy: spec.CreatedBy, SourceApprovalID: spec.SourceApprovalID,
	}
	if spec.Scope == ScopeSession {
		g.SessionID = spec.SessionID
	} else {
		g.WorkspacePath = spec.WorkspacePath
	}
	repo := sqlite.GrantRepo{}
	if existing, err := repo.FindTx(ctx, tx, g); err != nil {
		return nil, false, err
	} else if existing != nil {
		return existing, false, nil
	}
	if err := repo.InsertTx(ctx, tx, g); err != nil {
		return nil, false, err
	}
	if spec.SessionID != "" {
		if _, err := s.repos.Events.AppendTx(ctx, tx, spec.SessionID, events.NewEvent{
			Type: event.PermissionGrantAdded, Version: 1, Payload: grantPayload(g, spec.SessionID, nil),
		}); err != nil {
			return nil, false, err
		}
	}
	return g, true, nil
}

// wakeDispatcher nudges the outbox dispatcher after a transaction in
// which the service appended durable events itself.
func (s *Service) wakeDispatcher() {
	if w, ok := s.broker.(interface{ Wake() }); ok {
		w.Wake()
	}
}

// AddGrant creates a grant (permission.rules.add) with its
// permission.grant_added event in one transaction.
func (s *Service) AddGrant(ctx context.Context, spec GrantSpec) (*sqlite.Grant, error) {
	var g *sqlite.Grant
	err := s.db.WithTx(ctx, func(tx *sqlite.Tx) (err error) {
		g, _, err = s.insertGrantTx(ctx, tx, spec)
		return err
	})
	if err != nil {
		return nil, err
	}
	s.wakeDispatcher()
	return g, nil
}

// RemoveGrant deletes a grant that applies to the given session (one of
// its session grants, or a workspace grant of its workspace) with a
// permission.grant_removed event on that session. Any other id is
// ErrUnknownGrant, so a client cannot remove rules of sessions it is not
// attached to.
func (s *Service) RemoveGrant(ctx context.Context, sessionID, workspacePath, grantID, by string) (*sqlite.Grant, error) {
	var g *sqlite.Grant
	err := s.db.WithTx(ctx, func(tx *sqlite.Tx) (err error) {
		repo := sqlite.GrantRepo{}
		g, err = repo.GetTx(ctx, tx, grantID)
		if err != nil {
			return err
		}
		owned := (g.Scope == sqlite.GrantScopeSession && g.SessionID == sessionID) ||
			(g.Scope == sqlite.GrantScopeWorkspace && g.WorkspacePath == workspacePath)
		if !owned {
			return sqlite.ErrNotFound
		}
		if err := repo.DeleteTx(ctx, tx, grantID); err != nil {
			return err
		}
		_, err = s.repos.Events.AppendTx(ctx, tx, sessionID, events.NewEvent{
			Type: event.PermissionGrantRemoved, Version: 1,
			Payload: grantPayload(g, sessionID, map[string]any{"removed_by": by}),
		})
		return err
	})
	if errors.Is(err, sqlite.ErrNotFound) {
		return nil, ErrUnknownGrant
	}
	if err != nil {
		return nil, err
	}
	s.wakeDispatcher()
	return g, nil
}

// ConfigRuleID is the id of the n-th compiled configuration rule.
func ConfigRuleID(n int) string { return "config:" + strconv.Itoa(n) }

// RuleSetFor loads the rule layers that apply to a session: its session
// grants, the workspace grants of its workspace path, and the
// configuration rules. It also returns the grants (for listing).
func (s *Service) RuleSetFor(ctx context.Context, r sqlite.Runner, sessionID, workspacePath string) (RuleSet, []*sqlite.Grant, error) {
	rs := RuleSet{Default: s.engine.DefaultEffect(), Config: s.engine.PolicyRules()}
	v := s.settingsFor(ctx, sessionID, workspacePath)
	if len(v.Rules) > 0 {
		rs.Settings = v.Rules
	}
	if sessionID == "" {
		if v.ManagedRulesOnly {
			rs = managedRulesOnly(rs)
		}
		return rs, nil, nil
	}
	grants, err := sqlite.GrantRepo{}.ActiveForTx(ctx, r, sessionID, workspacePath)
	if err != nil {
		return rs, nil, err
	}
	for _, g := range grants {
		if g.Scope == sqlite.GrantScopeSession {
			rs.Session = append(rs.Session, grantRule(g))
		} else {
			rs.Workspace = append(rs.Workspace, grantRule(g))
		}
	}
	if v.ManagedRulesOnly {
		rs = managedRulesOnly(rs)
	}
	// After the filter: these rules carry their own mark.
	rs.Session = append(rs.Session, commandGrants(ctx, workspacePath, v.ManagedRulesOnly)...)
	return rs, grants, nil
}

type commandGrantsKey struct{}

type commandGrantsValue struct{ allowed, trusted []string }

// WithCommandGrants marks ctx as running a command's or skill's own
// shell commands: its allowed-tools are allow rules of the session for
// the calls made under ctx, as Claude Code adds them as an
// allowed_tools permission layer while it renders the command
// (/security-review's git commands). Managed-rules-only drops them: see
// WithTrustedCommandGrants for the ones that stay.
func WithCommandGrants(ctx context.Context, allowed []string) context.Context {
	return WithTrustedCommandGrants(ctx, allowed, nil)
}

// WithTrustedCommandGrants is WithCommandGrants where trusted names
// those of allowed that stay in effect under
// allowManagedPermissionRulesOnly: the allowed-tools of a command or
// skill from the managed folder, sxh itself or a managed or official
// plugin (command_rules.go).
func WithTrustedCommandGrants(ctx context.Context, allowed, trusted []string) context.Context {
	return context.WithValue(ctx, commandGrantsKey{}, commandGrantsValue{allowed: allowed, trusted: trusted})
}

func commandGrants(ctx context.Context, workspacePath string, managedOnly bool) []PolicyRule {
	g, _ := ctx.Value(commandGrantsKey{}).(commandGrantsValue)
	var out []PolicyRule
	for _, text := range g.allowed {
		rules, err := ParseRule(text, Allow, RuleContext{WorkspaceRoot: workspacePath})
		if err != nil {
			continue
		}
		for i := range rules {
			rules[i].Source, rules[i].ID = SourceSession, "allowed-tools:"+text
			rules[i].NotInEffect = managedOnly && !slices.Contains(g.trusted, text)
		}
		out = append(out, rules...)
	}
	return out
}
