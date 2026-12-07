package dto

import (
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/settings"
)

// Results of the settings area (docs/protocol/settings.md).

// SettingsScope is one scope file.
type SettingsScope struct {
	// Scope is managed|local|project|user.
	Scope string `json:"scope"`
	Path  string `json:"path"`
	// Exists says whether the file exists; Loaded whether its values
	// take part in the merge (project and local files of an untrusted
	// workspace do not: Skipped says why).
	Exists  bool   `json:"exists"`
	Loaded  bool   `json:"loaded"`
	Skipped string `json:"skipped,omitempty"`
	// Writable says whether settings.update accepts the scope (the
	// managed scope never, project and local only when trusted).
	Writable bool `json:"writable"`
	// Errors counts the error diagnostics of the file.
	Errors int `json:"errors"`
	// Profile and ProfileScope (user|project) name the profile of a
	// "profile" layer.
	Profile      string `json:"profile,omitempty"`
	ProfileScope string `json:"profile_scope,omitempty"`
}

// SettingsItem is one element of a list or map setting with its origin.
type SettingsItem struct {
	// Name is the entry name of a map setting (the variable of env).
	Name  string `json:"name,omitempty"`
	Value string `json:"value"`
	Scope string `json:"scope"`
	File  string `json:"file"`
}

// SettingsEntry is the effective value of one key.
type SettingsEntry struct {
	Key string `json:"key"`
	// Type is string|bool|int|enum|string_list|string_map|object.
	Type string   `json:"type"`
	Enum []string `json:"enum,omitempty"`
	// Status is applied (the daemon uses the value) or stored (validated,
	// merged and served only; Note says why).
	Status      string `json:"status"`
	Note        string `json:"note,omitempty"`
	Description string `json:"description"`
	// Set is false when no scope sets the key (Value is null).
	Set   bool `json:"set"`
	Value any  `json:"value"`
	// Scope and File say where a scalar or object value comes from:
	// managed|local|project|user, or system (the daemon configuration
	// file). Lists and maps carry the origin per element in Items.
	Scope string         `json:"scope,omitempty"`
	File  string         `json:"file,omitempty"`
	Items []SettingsItem `json:"items,omitempty"`
	// ByScope is the value each scope sets, before merging.
	ByScope map[string]any `json:"by_scope"`
	// Redacted reports that the values were hidden from this connection
	// (env, for callers below the approver role).
	Redacted bool `json:"redacted,omitempty"`
}

// SettingsView is the result of settings.get.
type SettingsView struct {
	SessionID     string `json:"session_id,omitempty"`
	WorkspacePath string `json:"workspace_path"`
	// Trusted is the workspace's trust: project and local scopes load
	// only when it is true.
	Trusted bool `json:"trusted"`
	// Profile is the session's active profile ("" = none).
	Profile string `json:"profile"`
	// Sources lists which of user, project and local load for the
	// session (all three unless it limits them with setting_sources).
	Sources []string `json:"sources"`
	// Precedence lists the layers, highest first. flag (the settings a
	// client gave the session) and profile (its active profile) form the
	// flag scope.
	Precedence  []string              `json:"precedence"`
	Scopes      []SettingsScope       `json:"scopes"`
	Settings    []SettingsEntry       `json:"settings"`
	Diagnostics []settings.Diagnostic `json:"diagnostics"`
	// ValidationErrors is Claude Code's settings error list (the data of
	// its Settings Error dialog and of the "Invalid settings" section of
	// its doctor), in its order: severity "fatal" (the file is skipped
	// entirely) or "warning" (a permission rule was dropped).
	ValidationErrors []settings.ValidationError `json:"validation_errors"`
	// ToolAliases maps the Claude Code tool names accepted in permission
	// rules to the sxh tools they stand for.
	ToolAliases map[string][]string `json:"tool_aliases"`
}

// SettingsUpdateResult is the result of settings.update.
type SettingsUpdateResult struct {
	Scope string `json:"scope"`
	Path  string `json:"path"`
	Key   string `json:"key"`
	// Changed is false when the file already had the requested content.
	Changed bool `json:"changed"`
	// Created reports that the file was created by this call.
	Created bool `json:"created"`
	// GitIgnore is set when the local file was created:
	// added|already_ignored|not_a_repository|failed.
	GitIgnore string        `json:"git_ignore,omitempty"`
	Settings  *SettingsView `json:"settings"`
}

const redactedValue = settings.RedactedValue

func settingsValue(v any) any {
	if raw, ok := v.(json.RawMessage); ok {
		return raw
	}
	return v
}

// FromSettings converts a snapshot. redactEnv hides the values of env.
func FromSettings(snap *settings.Snapshot, sessionID string, redactEnv bool) *SettingsView {
	out := &SettingsView{
		SessionID: sessionID, WorkspacePath: snap.Workspace, Trusted: snap.Trusted,
		Profile:     snap.Profile,
		Precedence:  []string{"managed", "flag", "profile", "local", "project", "user", "system", "global"},
		Scopes:      []SettingsScope{},
		Settings:    make([]SettingsEntry, 0, len(snap.Entries)),
		Diagnostics: snap.Diagnostics, ToolAliases: permissions.ToolAliases(),
	}
	if out.Diagnostics == nil {
		out.Diagnostics = []settings.Diagnostic{}
	}
	out.ValidationErrors = snap.Report().Errors
	switch snap.Sources {
	case "":
		out.Sources = []string{"user", "project", "local"}
	case settings.SourcesNone:
		out.Sources = []string{}
	default:
		out.Sources = strings.Split(snap.Sources, ",")
	}
	for _, f := range snap.Files {
		if f.Scope == settings.ScopeGlobal && !f.Exists {
			continue
		}
		sc := SettingsScope{Scope: string(f.Scope), Path: f.Path, Exists: f.Exists, Loaded: f.Loaded, Skipped: f.Skipped,
			Profile: f.Profile, ProfileScope: string(f.ProfileScope)}
		switch f.Scope {
		case settings.ScopeUser:
			sc.Writable = true
		case settings.ScopeProject, settings.ScopeLocal:
			sc.Writable = snap.Trusted
		}
		if f.Skipped == settings.SkippedBySources {
			sc.Loaded = false
		}
		if f.Loaded {
			for _, d := range f.Diagnostics {
				if d.Severity == settings.SeverityError {
					sc.Errors++
				}
			}
		}
		out.Scopes = append(out.Scopes, sc)
	}
	for _, e := range snap.Entries {
		se := SettingsEntry{
			Key: e.Key.Name, Type: string(e.Key.Type), Enum: e.Key.Enum, Status: e.Key.Status, Note: e.Key.Note,
			Description: e.Key.Description, Set: e.Set, Scope: string(e.Scope), File: e.File,
			ByScope: make(map[string]any, len(e.ByScope)),
		}
		redact := redactEnv && e.Key.Name == settings.KeyEnv
		hide := func(v any) any {
			m, ok := v.(map[string]string)
			if !redact || !ok {
				return settingsValue(v)
			}
			masked := make(map[string]string, len(m))
			for k := range m {
				masked[k] = redactedValue
			}
			return masked
		}
		if e.Set {
			se.Value = hide(e.Value)
			se.Redacted = redact
		}
		for _, it := range e.Items {
			v := it.Value
			if redact {
				v = redactedValue
			}
			se.Items = append(se.Items, SettingsItem{Name: it.Name, Value: v, Scope: string(it.Scope), File: it.File})
		}
		for sc, v := range e.ByScope {
			se.ByScope[string(sc)] = hide(v)
		}
		out.Settings = append(out.Settings, se)
	}
	return out
}
