package dto

import (
	"encoding/json"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/settings"
)

// Profile is one settings profile (docs/protocol/profiles.md).
type Profile struct {
	Name string `json:"name"`
	// Scope is user or project.
	Scope       string `json:"scope"`
	Path        string `json:"path"`
	Description string `json:"description,omitempty"`
	// Valid is false when the file has errors; Error is the first.
	Valid bool   `json:"valid"`
	Error string `json:"error,omitempty"`
	// Shadowed: a user profile hidden by a project profile of the same
	// name. Skipped: why a project profile cannot be used (untrusted
	// workspace).
	Shadowed bool   `json:"shadowed,omitempty"`
	Skipped  string `json:"skipped,omitempty"`
}

// FromProfile converts a profile description.
func FromProfile(p settings.ProfileInfo) Profile {
	return Profile{Name: p.Name, Scope: string(p.Scope), Path: p.Path, Description: p.Description,
		Valid: p.Valid, Error: p.Error, Shadowed: p.Shadowed, Skipped: p.Skipped}
}

// ProfileList is the result of profiles.list.
type ProfileList struct {
	SessionID     string `json:"session_id,omitempty"`
	WorkspacePath string `json:"workspace_path"`
	Trusted       bool   `json:"trusted"`
	// Active is the session's active profile, Default the defaultProfile
	// setting ("" = none).
	Active     string    `json:"active"`
	Default    string    `json:"default"`
	Profiles   []Profile `json:"profiles"`
	UserDir    string    `json:"user_dir"`
	ProjectDir string    `json:"project_dir,omitempty"`
}

// FromProfileList converts a profile listing.
func FromProfileList(l *application.ProfileList, sessionID string) *ProfileList {
	out := &ProfileList{SessionID: sessionID, WorkspacePath: l.Workspace, Trusted: l.Trusted, Active: l.Active,
		Default: l.Default, UserDir: l.UserDir, ProjectDir: l.ProjectDir, Profiles: make([]Profile, 0, len(l.Profiles))}
	for _, p := range l.Profiles {
		out.Profiles = append(out.Profiles, FromProfile(p))
	}
	return out
}

// ProfileDetail is the result of profiles.get.
type ProfileDetail struct {
	Profile Profile `json:"profile"`
	Active  bool    `json:"active"`
	// Content is the profile's JSON object (null when the file is not
	// valid JSON; Text has the file as stored either way).
	Content json.RawMessage `json:"content"`
	Text    string          `json:"text"`
	// Redacted reports that the values of env were hidden (connections
	// below the controller role).
	Redacted    bool                  `json:"redacted,omitempty"`
	Diagnostics []settings.Diagnostic `json:"diagnostics"`
	// Effective is what settings.get would return with this profile
	// active.
	Effective *SettingsView `json:"effective"`
}

// FromProfileDetail converts a profile. redactEnv hides the values of
// env in the content and the effective settings.
func FromProfileDetail(d *application.ProfileDetail, sessionID string, redactEnv bool) *ProfileDetail {
	out := &ProfileDetail{Profile: FromProfile(d.Info), Active: d.Active, Content: json.RawMessage("null"),
		Diagnostics: d.Info.File.Diagnostics, Effective: FromSettings(d.Effective, sessionID, redactEnv)}
	if out.Diagnostics == nil {
		out.Diagnostics = []settings.Diagnostic{}
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(d.Content, &obj) != nil || obj == nil {
		if !redactEnv {
			out.Text = string(d.Content)
		}
		out.Redacted = redactEnv
		return out
	}
	if _, has := obj[settings.KeyEnv]; has && redactEnv {
		var env map[string]json.RawMessage
		if json.Unmarshal(obj[settings.KeyEnv], &env) == nil {
			masked := make(map[string]string, len(env))
			for k := range env {
				masked[k] = redactedValue
			}
			obj[settings.KeyEnv], _ = json.Marshal(masked)
		} else {
			obj[settings.KeyEnv] = json.RawMessage(`"` + redactedValue + `"`)
		}
		out.Redacted = true
		out.Content, _ = json.Marshal(obj)
		out.Text = string(out.Content)
		return out
	}
	out.Content, out.Text = json.RawMessage(d.Content), string(d.Content)
	return out
}
