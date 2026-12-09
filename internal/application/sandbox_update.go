package application

import (
	"context"
	"encoding/json"
	"os"
	"strings"

	"github.com/sxh-io/sxh/internal/settings"
)

// sandbox.update (the TUI's /sandbox, Claude Code 2.1.337's
// setSandboxSettings and `/sandbox exclude`): as there, the mode and the
// overrides are written to the project's local settings
// (.sxh/settings.local.json), and so is an exclusion, unless the sandbox
// is strict (allowUnsandboxedCommands false in the managed or --settings
// scope), when it goes to the user settings, the only scope whose
// exclusions then count. A session reads its sandbox from its merged
// settings (confFor), so the change applies from its next command.

// SandboxUpdateRequest is the input of sandbox.update. Nil fields are
// left as they are.
type SandboxUpdateRequest struct {
	SessionID        string
	Enabled          *bool
	AutoAllow        *bool
	AllowUnsandboxed *bool
	// Exclude adds a command pattern to excludedCommands ("" = none).
	Exclude string
	By      string
}

// SandboxUpdateResult is the result of sandbox.update.
type SandboxUpdateResult struct {
	// Path is the settings file written; Changed is false when it had
	// every value already.
	Path    string        `json:"path"`
	Changed bool          `json:"changed"`
	Status  SandboxStatus `json:"status"`
}

// errSandboxLocked: the managed settings set the sandbox, so the user's
// file would not decide it.
const errSandboxLocked = "Sandbox settings can't be changed here. Higher-priority settings override them."

// sandboxManaged reports whether the managed settings file has a
// "sandbox" key (Claude Code's areSandboxSettingsLockedByPolicy).
func (m *settingsModule) sandboxManaged() bool {
	path := m.store.Paths().Managed
	if path == "" {
		return false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	var top map[string]json.RawMessage
	if json.Unmarshal(raw, &top) != nil {
		return false
	}
	_, ok := top["sandbox"]
	return ok
}

// SandboxUpdate writes the sandbox keys of a session's settings.
func (s *Services) SandboxUpdate(ctx context.Context, req SandboxUpdateRequest) (SandboxUpdateResult, error) {
	sh, st := s.shellMod(), s.settingsMod()
	if sh == nil || sh.sb == nil || st == nil {
		return SandboxUpdateResult{}, NewCodedError(codeUnavailable, "unavailable", "the shell and settings areas are not loaded in this daemon")
	}
	sess, err := s.SessionGet(ctx, req.SessionID)
	if err != nil {
		return SandboxUpdateResult{}, err
	}
	snap := st.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath)
	if req.Exclude != "" && sh.confFor(ctx, sess.ID).AllowManagedExcludedCommandsOnly {
		// Claude Code's managed_only refusal
		// (sandbox.allowManagedExcludedCommandsOnly).
		return SandboxUpdateResult{}, NewCodedError(codeDenied, `Can't exclude "`+req.Exclude+`". Your admin manages this list. Ask them to add it.`, map[string]any{"reason": "managed_only"})
	}
	if st.sandboxManaged() || sandboxLocked(snap) {
		return SandboxUpdateResult{}, NewCodedError(codeDenied, errSandboxLocked, map[string]any{"reason": "managed"})
	}
	type write struct {
		key, op string
		value   any
		scope   settings.Scope
	}
	var writes []write
	if req.Enabled != nil {
		writes = append(writes, write{"sandbox.enabled", "set", *req.Enabled, settings.ScopeLocal})
	}
	if req.AutoAllow != nil {
		writes = append(writes, write{"sandbox.autoAllowBashIfSandboxed", "set", *req.AutoAllow, settings.ScopeLocal})
	}
	if req.AllowUnsandboxed != nil {
		writes = append(writes, write{"sandbox.allowUnsandboxedCommands", "set", *req.AllowUnsandboxed, settings.ScopeLocal})
	}
	if req.Exclude != "" {
		// Claude Code's $rr: the pattern is added once, to the local
		// settings, or to the user settings under the strict sandbox.
		scope := settings.ScopeLocal
		if sandboxStrict(snap) {
			if !sourceOn(snap.Sources, "user") {
				return SandboxUpdateResult{}, NewCodedError(codeDenied, `Can't exclude "`+req.Exclude+`": this session's sandbox policy limits exclusions to trusted settings (managed policy, a --settings file, user settings), and user settings are turned off here (--setting-sources), so there is no settings file where the exclusion would take effect. Re-enable user settings, or add it to the managed or --settings configuration.`, map[string]any{"reason": "user_settings_disabled"})
			}
			scope = settings.ScopeUser
		}
		writes = append(writes, write{"sandbox.excludedCommands", "add", []string{req.Exclude}, scope})
	}
	out := SandboxUpdateResult{Path: settings.LocalPath(sess.WorkspacePath)}
	for _, w := range writes {
		raw, _ := json.Marshal(w.value)
		res, _, err := s.SettingsUpdate(ctx, SettingsUpdateRequest{
			SessionID: req.SessionID, Scope: string(w.scope), Key: w.key, Op: w.op, Value: raw, By: req.By,
		})
		if err != nil {
			return out, err
		}
		out.Path = res.Path
		out.Changed = out.Changed || res.Changed
	}
	if len(writes) > 0 {
		s.log.Info("sandbox: updated", "file", out.Path, "by", req.By, "session", req.SessionID)
	}
	status, err := s.SandboxStatus(ctx, req.SessionID)
	if err != nil {
		return out, err
	}
	out.Status = status
	return out, nil
}

// sandboxLocked is Claude Code's areSandboxSettingsLockedByPolicy: a
// scope above the local settings (managed, --settings) sets the mode or
// the overrides, so a local change would not decide them.
func sandboxLocked(snap *settings.Snapshot) bool {
	if snap == nil {
		return false
	}
	for _, k := range []string{"sandbox.enabled", "sandbox.autoAllowBashIfSandboxed", "sandbox.allowUnsandboxedCommands"} {
		if e := snap.Entry(k); e != nil {
			for _, sc := range []settings.Scope{settings.ScopeManaged, settings.ScopeFlag} {
				if _, ok := e.ByScope[sc]; ok {
					return true
				}
			}
		}
	}
	return false
}

// sourceOn reports whether a setting-sources limit ("" = all) loads a
// source ("user", "project", "local").
func sourceOn(sources, name string) bool {
	if sources == "" {
		return true
	}
	for _, s := range strings.Split(sources, ",") {
		if strings.TrimSpace(s) == name {
			return true
		}
	}
	return false
}
