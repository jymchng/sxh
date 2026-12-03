package client

import (
	"context"
	"encoding/json"
)

// Typed helpers for settings profiles. See docs/protocol/profiles.md and
// docs/config.md ("Profiles").

// Scopes of the flag scope as they appear in settings.get.
const (
	// SettingsScopeFlag is the settings object a client gave the session.
	SettingsScopeFlag = "flag"
	// SettingsScopeProfile is the session's active profile.
	SettingsScopeProfile = "profile"
)

// Profile is one settings profile.
type Profile struct {
	Name        string `json:"name"`
	Scope       string `json:"scope"` // user|project
	Path        string `json:"path"`
	Description string `json:"description,omitempty"`
	Valid       bool   `json:"valid"`
	Error       string `json:"error,omitempty"`
	Shadowed    bool   `json:"shadowed,omitempty"`
	Skipped     string `json:"skipped,omitempty"`
}

// ProfileList is the result of profiles.list.
type ProfileList struct {
	SessionID     string    `json:"session_id,omitempty"`
	WorkspacePath string    `json:"workspace_path"`
	Trusted       bool      `json:"trusted"`
	Active        string    `json:"active"`
	Default       string    `json:"default"`
	Profiles      []Profile `json:"profiles"`
	UserDir       string    `json:"user_dir"`
	ProjectDir    string    `json:"project_dir,omitempty"`
}

// ProfileDetail is the result of profiles.get.
type ProfileDetail struct {
	Profile     Profile              `json:"profile"`
	Active      bool                 `json:"active"`
	Content     json.RawMessage      `json:"content"`
	Text        string               `json:"text"`
	Redacted    bool                 `json:"redacted,omitempty"`
	Diagnostics []SettingsDiagnostic `json:"diagnostics"`
	Effective   *Settings            `json:"effective"`
}

// ProfileSaveResult is the result of profiles.save.
type ProfileSaveResult struct {
	Profile Profile `json:"profile"`
	Created bool    `json:"created"`
}

// ProfilesList lists the profiles available to a session.
func (c *Client) ProfilesList(ctx context.Context, sessionID string) (*ProfileList, error) {
	var out ProfileList
	if err := c.Do(ctx, "profiles.list", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ProfilesListWorkspace lists the profiles available to a workspace path
// ("" = user profiles only).
func (c *Client) ProfilesListWorkspace(ctx context.Context, workspacePath string) (*ProfileList, error) {
	var out ProfileList
	if err := c.Do(ctx, "profiles.list", map[string]any{"workspace_path": workspacePath}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ProfilesGet returns one profile as a session resolves it; scope
// ("user" or "project") picks one file explicitly.
func (c *Client) ProfilesGet(ctx context.Context, sessionID, name, scope string) (*ProfileDetail, error) {
	var out ProfileDetail
	if err := c.Do(ctx, "profiles.get", map[string]any{"session_id": sessionID, "name": name, "scope": scope}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ProfilesGetWorkspace is ProfilesGet for a workspace path.
func (c *Client) ProfilesGetWorkspace(ctx context.Context, workspacePath, name, scope string) (*ProfileDetail, error) {
	var out ProfileDetail
	if err := c.Do(ctx, "profiles.get", map[string]any{"workspace_path": workspacePath, "name": name, "scope": scope}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ProfilesSave writes a profile (approver role on the session). content
// is the profile's JSON object.
func (c *Client) ProfilesSave(ctx context.Context, sessionID, name, scope string, content any) (*ProfileSaveResult, error) {
	var out ProfileSaveResult
	if err := c.Do(ctx, "profiles.save", map[string]any{"session_id": sessionID, "name": name, "scope": scope, "content": content}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// ProfilesDelete removes a profile (approver role on the session).
func (c *Client) ProfilesDelete(ctx context.Context, sessionID, name, scope string) error {
	return c.Do(ctx, "profiles.delete", map[string]any{"session_id": sessionID, "name": name, "scope": scope}, nil)
}
