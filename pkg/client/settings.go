package client

import (
	"context"
	"encoding/json"
)

// Typed helpers for the layered settings files. See
// docs/protocol/settings.md and docs/config.md.

// Settings scopes.
const (
	SettingsScopeManaged = "managed"
	SettingsScopeLocal   = "local"
	SettingsScopeProject = "project"
	SettingsScopeUser    = "user"
	// SettingsScopeSystem is the daemon configuration file (read-only
	// here; it appears as the origin of values).
	SettingsScopeSystem = "system"
)

// Settings update operations.
const (
	SettingsOpSet    = "set"
	SettingsOpUnset  = "unset"
	SettingsOpAdd    = "add"
	SettingsOpRemove = "remove"
)

// EventSettingsChanged is the ephemeral event sent to the sessions of a
// workspace when one of its settings files changes.
const EventSettingsChanged = "settings.changed"

// SettingsScopeFile is one scope file.
type SettingsScopeFile struct {
	Scope    string `json:"scope"`
	Path     string `json:"path"`
	Exists   bool   `json:"exists"`
	Loaded   bool   `json:"loaded"`
	Skipped  string `json:"skipped,omitempty"`
	Writable bool   `json:"writable"`
	Errors   int    `json:"errors"`
	// Profile and ProfileScope name the profile of a "profile" layer.
	Profile      string `json:"profile,omitempty"`
	ProfileScope string `json:"profile_scope,omitempty"`
}

// SettingsItem is one element of a list or map setting with its origin.
type SettingsItem struct {
	Name  string `json:"name,omitempty"`
	Value string `json:"value"`
	Scope string `json:"scope"`
	File  string `json:"file"`
}

// SettingsEntry is the effective value of one key.
type SettingsEntry struct {
	Key         string   `json:"key"`
	Type        string   `json:"type"`
	Enum        []string `json:"enum,omitempty"`
	Status      string   `json:"status"`
	Note        string   `json:"note,omitempty"`
	Description string   `json:"description"`
	Set         bool     `json:"set"`
	// Value is the merged JSON value (null when unset).
	Value   json.RawMessage            `json:"value"`
	Scope   string                     `json:"scope,omitempty"`
	File    string                     `json:"file,omitempty"`
	Items   []SettingsItem             `json:"items,omitempty"`
	ByScope map[string]json.RawMessage `json:"by_scope"`
	// Redacted reports hidden values (env on an observer connection).
	Redacted bool `json:"redacted,omitempty"`
}

// SettingsDiagnostic is one problem of a settings file.
type SettingsDiagnostic struct {
	Scope    string `json:"scope"`
	File     string `json:"file"`
	Line     int    `json:"line,omitempty"`
	Column   int    `json:"column,omitempty"`
	Key      string `json:"key,omitempty"`
	Severity string `json:"severity"` // error|warning
	Message  string `json:"message"`
}

// Settings is the result of settings.get.
type Settings struct {
	SessionID     string `json:"session_id,omitempty"`
	WorkspacePath string `json:"workspace_path"`
	Trusted       bool   `json:"trusted"`
	// Profile is the session's active profile ("" = none).
	Profile string `json:"profile"`
	// Sources lists which of user, project and local load.
	Sources     []string             `json:"sources"`
	Precedence  []string             `json:"precedence"`
	Scopes      []SettingsScopeFile  `json:"scopes"`
	Settings    []SettingsEntry      `json:"settings"`
	Diagnostics []SettingsDiagnostic `json:"diagnostics"`
	ToolAliases map[string][]string  `json:"tool_aliases"`
}

// Entry returns the entry of a key (nil when the daemon does not know
// it).
func (s *Settings) Entry(key string) *SettingsEntry {
	for i := range s.Settings {
		if s.Settings[i].Key == key {
			return &s.Settings[i]
		}
	}
	return nil
}

// SettingsUpdateResult is the result of settings.update.
type SettingsUpdateResult struct {
	Scope     string    `json:"scope"`
	Path      string    `json:"path"`
	Key       string    `json:"key"`
	Changed   bool      `json:"changed"`
	Created   bool      `json:"created"`
	GitIgnore string    `json:"git_ignore,omitempty"`
	Settings  *Settings `json:"settings"`
}

// SettingsChangedPayload is the payload of settings.changed.
type SettingsChangedPayload struct {
	SessionID     string   `json:"session_id"`
	WorkspacePath string   `json:"workspace_path"`
	Scopes        []string `json:"scopes"`
	Files         []string `json:"files"`
	Keys          []string `json:"keys"`
	Errors        int      `json:"errors"`
	// Reason is file (edited on disk), update (settings.update), trust
	// (the workspace's trust changed) or profile (the session switched
	// its profile or its inline settings).
	Reason string `json:"reason"`
	// Profile is the session's active profile after the change.
	Profile string `json:"profile"`
	By      string `json:"by,omitempty"`
}

// SettingsGet returns the effective settings of a session's workspace.
func (c *Client) SettingsGet(ctx context.Context, sessionID string) (*Settings, error) {
	var out Settings
	if err := c.Do(ctx, "settings.get", map[string]any{"session_id": sessionID}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SettingsGetWorkspace returns the effective settings of a workspace
// path ("" = the user and managed scopes only).
func (c *Client) SettingsGetWorkspace(ctx context.Context, workspacePath string) (*Settings, error) {
	var out Settings
	if err := c.Do(ctx, "settings.get", map[string]any{"workspace_path": workspacePath}, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

// SettingsUpdate writes one key of a scope file through a session of the
// workspace (approver role). op is set, unset, add or remove; value is
// any JSON-encodable value (ignored by unset). A map entry is addressed
// as "env.NAME".
func (c *Client) SettingsUpdate(ctx context.Context, sessionID, scope, key, op string, value any) (*SettingsUpdateResult, error) {
	params := map[string]any{"session_id": sessionID, "scope": scope, "key": key, "op": op}
	if value != nil {
		params["value"] = value
	}
	var out SettingsUpdateResult
	if err := c.Do(ctx, "settings.update", params, &out); err != nil {
		return nil, err
	}
	return &out, nil
}
