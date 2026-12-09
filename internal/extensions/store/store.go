// Package store persists extension decisions (migration 0013): MCP
// project-server approvals, MCP server switches and plugin enablement.
// Every method takes a sqlite.Runner so writes can join the transaction
// that appends their durable event.
package store

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// AllServers is the server name of the "all future servers of this
// project" approval.
const AllServers = "*"

// UserScope is the plugin scope key of the user config directory.
const UserScope = "user"

// Approval is a decision about one project MCP server.
type Approval struct {
	Workspace   string
	Server      string
	Fingerprint string
	Approved    bool
	DecidedBy   string
	DecidedAt   time.Time
}

// SetApproval records (or replaces) a decision.
func SetApproval(ctx context.Context, r sqlite.Runner, a Approval) error {
	_, err := r.ExecContext(ctx, `
		INSERT INTO mcp_approvals (workspace_path, server_name, fingerprint, approved, decided_by, decided_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (workspace_path, server_name) DO UPDATE SET
			fingerprint = excluded.fingerprint, approved = excluded.approved,
			decided_by = excluded.decided_by, decided_at = excluded.decided_at`,
		a.Workspace, a.Server, a.Fingerprint, b2i(a.Approved), a.DecidedBy, a.DecidedAt.UTC().UnixNano())
	return err
}

// DeleteApproval forgets a decision (the server becomes pending again).
func DeleteApproval(ctx context.Context, r sqlite.Runner, workspace, server string) error {
	_, err := r.ExecContext(ctx, `DELETE FROM mcp_approvals WHERE workspace_path = ? AND server_name = ?`, workspace, server)
	return err
}

// Approvals returns the decisions of a workspace keyed by server name
// (AllServers included when present).
func Approvals(ctx context.Context, r sqlite.Runner, workspace string) (map[string]Approval, error) {
	rows, err := r.QueryContext(ctx, `
		SELECT server_name, fingerprint, approved, decided_by, decided_at
		FROM mcp_approvals WHERE workspace_path = ?`, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]Approval{}
	for rows.Next() {
		a := Approval{Workspace: workspace}
		var approved int
		var at int64
		if err := rows.Scan(&a.Server, &a.Fingerprint, &approved, &a.DecidedBy, &at); err != nil {
			return nil, err
		}
		a.Approved = approved != 0
		a.DecidedAt = time.Unix(0, at).UTC()
		out[a.Server] = a
	}
	return out, rows.Err()
}

// SetServerDisabled switches an MCP server off or on for a workspace.
func SetServerDisabled(ctx context.Context, r sqlite.Runner, workspace, server string, disabled bool, by string, at time.Time) error {
	_, err := r.ExecContext(ctx, `
		INSERT INTO mcp_server_states (scope_key, server_name, disabled, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT (scope_key, server_name) DO UPDATE SET
			disabled = excluded.disabled, updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		workspace, server, b2i(disabled), by, at.UTC().UnixNano())
	return err
}

// DisabledServers returns the servers switched off for a workspace.
func DisabledServers(ctx context.Context, r sqlite.Runner, workspace string) (map[string]bool, error) {
	rows, err := r.QueryContext(ctx, `SELECT server_name FROM mcp_server_states WHERE scope_key = ? AND disabled = 1`, workspace)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]bool{}
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[name] = true
	}
	return out, rows.Err()
}

// PluginState is the enablement of one plugin in one scope.
type PluginState struct {
	ScopeKey  string // UserScope or the workspace path
	Name      string
	Enabled   bool
	Digest    string // content digest reviewed when enabling
	UpdatedBy string
	UpdatedAt time.Time
}

// SetPluginState records (or replaces) a plugin's enablement.
func SetPluginState(ctx context.Context, r sqlite.Runner, s PluginState) error {
	_, err := r.ExecContext(ctx, `
		INSERT INTO plugin_states (scope_key, plugin_name, enabled, digest, updated_by, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT (scope_key, plugin_name) DO UPDATE SET
			enabled = excluded.enabled, digest = excluded.digest,
			updated_by = excluded.updated_by, updated_at = excluded.updated_at`,
		s.ScopeKey, s.Name, b2i(s.Enabled), s.Digest, s.UpdatedBy, s.UpdatedAt.UTC().UnixNano())
	return err
}

// DeletePluginState forgets a plugin's enablement (uninstall).
func DeletePluginState(ctx context.Context, r sqlite.Runner, scopeKey, name string) error {
	_, err := r.ExecContext(ctx, `DELETE FROM plugin_states WHERE scope_key = ? AND plugin_name = ?`, scopeKey, name)
	return err
}

// GetPluginState returns one plugin's state (ok=false when never set).
func GetPluginState(ctx context.Context, r sqlite.Runner, scopeKey, name string) (PluginState, bool, error) {
	s := PluginState{ScopeKey: scopeKey, Name: name}
	var enabled int
	var at int64
	err := r.QueryRowContext(ctx, `
		SELECT enabled, digest, updated_by, updated_at FROM plugin_states
		WHERE scope_key = ? AND plugin_name = ?`, scopeKey, name).Scan(&enabled, &s.Digest, &s.UpdatedBy, &at)
	if errors.Is(err, sql.ErrNoRows) {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	s.Enabled = enabled != 0
	s.UpdatedAt = time.Unix(0, at).UTC()
	return s, true, nil
}

// PluginStates returns the states of a scope keyed by plugin name.
func PluginStates(ctx context.Context, r sqlite.Runner, scopeKey string) (map[string]PluginState, error) {
	rows, err := r.QueryContext(ctx, `
		SELECT plugin_name, enabled, digest, updated_by, updated_at
		FROM plugin_states WHERE scope_key = ?`, scopeKey)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]PluginState{}
	for rows.Next() {
		s := PluginState{ScopeKey: scopeKey}
		var enabled int
		var at int64
		if err := rows.Scan(&s.Name, &enabled, &s.Digest, &s.UpdatedBy, &at); err != nil {
			return nil, err
		}
		s.Enabled = enabled != 0
		s.UpdatedAt = time.Unix(0, at).UTC()
		out[s.Name] = s
	}
	return out, rows.Err()
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}
