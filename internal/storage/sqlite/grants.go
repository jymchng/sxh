package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Grant scopes.
const (
	GrantScopeSession   = "session"
	GrantScopeWorkspace = "workspace"
)

// Grant is one durable permission rule created by an approver (migration
// 0003). Session grants name a session; workspace grants name a workspace
// path.
type Grant struct {
	ID               string
	Scope            string
	SessionID        string
	WorkspacePath    string
	ToolPattern      string
	ResourcePattern  string
	Effect           string
	CreatedBy        string
	SourceApprovalID string
	CreatedAt        time.Time
	ExpiresAt        *time.Time
}

// GrantRepo persists permission grants. It is stateless: use GrantRepo{}.
type GrantRepo struct{}

const grantCols = `id, scope, session_id, workspace_path, tool_pattern, resource_pattern, effect, created_by, source_approval_id, created_at, expires_at`

// InsertTx stores a grant.
func (GrantRepo) InsertTx(ctx context.Context, r Runner, g *Grant) error {
	if g.CreatedAt.IsZero() {
		g.CreatedAt = now()
	}
	_, err := r.ExecContext(ctx, `INSERT INTO permission_grants (`+grantCols+`) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		g.ID, g.Scope, g.SessionID, g.WorkspacePath, g.ToolPattern, g.ResourcePattern, g.Effect,
		g.CreatedBy, g.SourceApprovalID, nano(g.CreatedAt), nullNano(g.ExpiresAt))
	if err != nil {
		return fmt.Errorf("sqlite: insert grant %s: %w", g.ID, err)
	}
	return nil
}

// GetTx loads one grant.
func (GrantRepo) GetTx(ctx context.Context, r Runner, id string) (*Grant, error) {
	return scanGrant(r.QueryRowContext(ctx, `SELECT `+grantCols+` FROM permission_grants WHERE id=?`, id))
}

// DeleteTx removes a grant.
func (GrantRepo) DeleteTx(ctx context.Context, r Runner, id string) error {
	res, err := r.ExecContext(ctx, `DELETE FROM permission_grants WHERE id=?`, id)
	if err != nil {
		return fmt.Errorf("sqlite: delete grant %s: %w", id, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrNotFound
	}
	return nil
}

// FindTx returns an unexpired grant identical to g in scope, owner,
// patterns and effect (nil when there is none), so the same rule is not
// stored twice.
func (GrantRepo) FindTx(ctx context.Context, r Runner, g *Grant) (*Grant, error) {
	found, err := scanGrant(r.QueryRowContext(ctx, `SELECT `+grantCols+` FROM permission_grants
		WHERE scope=? AND session_id=? AND workspace_path=? AND tool_pattern=? AND resource_pattern=? AND effect=?
		AND (expires_at IS NULL OR expires_at > ?) ORDER BY created_at LIMIT 1`,
		g.Scope, g.SessionID, g.WorkspacePath, g.ToolPattern, g.ResourcePattern, g.Effect, nano(now())))
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	return found, err
}

// ActiveForTx lists the unexpired grants that apply to a session: its
// session grants and the workspace grants of workspacePath, oldest first.
func (GrantRepo) ActiveForTx(ctx context.Context, r Runner, sessionID, workspacePath string) ([]*Grant, error) {
	rows, err := r.QueryContext(ctx, `SELECT `+grantCols+` FROM permission_grants
		WHERE ((scope='session' AND session_id=?) OR (scope='workspace' AND workspace_path=?))
		AND (expires_at IS NULL OR expires_at > ?) ORDER BY created_at, id`,
		sessionID, workspacePath, nano(now()))
	if err != nil {
		return nil, fmt.Errorf("sqlite: list grants: %w", err)
	}
	defer rows.Close()
	var out []*Grant
	for rows.Next() {
		g, err := scanGrant(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, g)
	}
	return out, rows.Err()
}

// DeleteSessionTx removes every session grant of a session (the session
// is being deleted). It returns the number removed.
func (GrantRepo) DeleteSessionTx(ctx context.Context, r Runner, sessionID string) (int64, error) {
	res, err := r.ExecContext(ctx, `DELETE FROM permission_grants WHERE scope='session' AND session_id=?`, sessionID)
	if err != nil {
		return 0, fmt.Errorf("sqlite: delete session grants: %w", err)
	}
	n, _ := res.RowsAffected()
	return n, nil
}

func scanGrant(rs rowScanner) (*Grant, error) {
	var (
		g       Grant
		created int64
		exp     sql.NullInt64
	)
	err := rs.Scan(&g.ID, &g.Scope, &g.SessionID, &g.WorkspacePath, &g.ToolPattern, &g.ResourcePattern,
		&g.Effect, &g.CreatedBy, &g.SourceApprovalID, &created, &exp)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: scan grant: %w", err)
	}
	g.CreatedAt = fromNano(created)
	g.ExpiresAt = timeFromNullNano(exp)
	return &g, nil
}

// ApprovalDetail is what an approval prompt shows beyond the approval row
// (migration 0003): title, risk, the reason it asks, the tool's effects,
// the grant options offered, and after a decision what was applied.
type ApprovalDetail struct {
	ApprovalID   string
	Title        string
	Risk         string
	Reason       string
	Effects      []string
	GrantOptions json.RawMessage // JSON array
	Applied      json.RawMessage // JSON object, "{}" until decided
	// About is the JSON object {name, description} a prompt shows about
	// a tool that is not sxh's own (an MCP tool); empty otherwise.
	About json.RawMessage
	// AutoBlock is not stored: the permission service sets it on the
	// details of a pending approval it blocks by itself at the deadline
	// (a pending approval does not outlive the daemon process).
	AutoBlock bool
}

// ApprovalDetailRepo persists approval details. Stateless.
type ApprovalDetailRepo struct{}

func rawOr(raw json.RawMessage, def string) string {
	if len(raw) == 0 || !json.Valid(raw) {
		return def
	}
	return string(raw)
}

// PutTx stores (or replaces) the details of an approval.
func (ApprovalDetailRepo) PutTx(ctx context.Context, r Runner, d *ApprovalDetail) error {
	effects := d.Effects
	if effects == nil {
		effects = []string{}
	}
	fx, err := json.Marshal(effects)
	if err != nil {
		return err
	}
	_, err = r.ExecContext(ctx, `INSERT INTO approval_details (approval_id, title, risk, reason, effects, grant_options, applied, about)
		VALUES(?,?,?,?,?,?,?,?)
		ON CONFLICT(approval_id) DO UPDATE SET title=excluded.title, risk=excluded.risk, reason=excluded.reason,
			effects=excluded.effects, grant_options=excluded.grant_options, applied=excluded.applied, about=excluded.about`,
		d.ApprovalID, d.Title, d.Risk, d.Reason, string(fx), rawOr(d.GrantOptions, "[]"), rawOr(d.Applied, "{}"), rawOr(d.About, ""))
	if err != nil {
		return fmt.Errorf("sqlite: put approval detail %s: %w", d.ApprovalID, err)
	}
	return nil
}

// SetAppliedTx records what a decision applied (scope, grant, mode).
func (ApprovalDetailRepo) SetAppliedTx(ctx context.Context, r Runner, approvalID string, applied json.RawMessage) error {
	_, err := r.ExecContext(ctx, `INSERT INTO approval_details (approval_id, applied) VALUES(?,?)
		ON CONFLICT(approval_id) DO UPDATE SET applied=excluded.applied`, approvalID, rawOr(applied, "{}"))
	if err != nil {
		return fmt.Errorf("sqlite: set approval applied %s: %w", approvalID, err)
	}
	return nil
}

// GetTx loads the details of an approval; an approval without a row
// (created before migration 0003) yields empty details, not an error.
func (ApprovalDetailRepo) GetTx(ctx context.Context, r Runner, approvalID string) (*ApprovalDetail, error) {
	d := &ApprovalDetail{ApprovalID: approvalID, Effects: []string{}, GrantOptions: json.RawMessage("[]"), Applied: json.RawMessage("{}")}
	var fx, opts, applied, about string
	err := r.QueryRowContext(ctx, `SELECT title, risk, reason, effects, grant_options, applied, about FROM approval_details WHERE approval_id=?`,
		approvalID).Scan(&d.Title, &d.Risk, &d.Reason, &fx, &opts, &applied, &about)
	if errors.Is(err, sql.ErrNoRows) {
		return d, nil
	}
	if err != nil {
		return nil, fmt.Errorf("sqlite: get approval detail %s: %w", approvalID, err)
	}
	_ = json.Unmarshal([]byte(fx), &d.Effects)
	if d.Effects == nil {
		d.Effects = []string{}
	}
	d.GrantOptions = json.RawMessage(rawOr(json.RawMessage(opts), "[]"))
	d.Applied = json.RawMessage(rawOr(json.RawMessage(applied), "{}"))
	if about != "" && json.Valid([]byte(about)) {
		d.About = json.RawMessage(about)
	}
	return d, nil
}
