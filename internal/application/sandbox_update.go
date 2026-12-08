package application

import (
	"context"
	"encoding/json"
	"os"

	"github.com/sxh-io/sxh/internal/settings"
)

// sandbox.update (the TUI's /sandbox, Claude Code 2.1.337's
// setSandboxSettings and `/sandbox exclude`): it writes sandbox keys to
// the user settings, the file sxh-daemon reads the sandbox from (it is a
// daemon-level key: docs/daemon-settings.md), and applies them to the
// sandbox in force without a restart. Claude Code writes the mode to the
// local settings of the project and, when its sandbox policy only trusts
// the user's settings, exclusions to the user settings; sxh's sandbox
// always reads the user's, so every change goes there.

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

// SandboxUpdate writes the sandbox keys and applies them.
func (s *Services) SandboxUpdate(ctx context.Context, req SandboxUpdateRequest) (SandboxUpdateResult, error) {
	sh, st := s.shellMod(), s.settingsMod()
	if sh == nil || sh.sb == nil || st == nil {
		return SandboxUpdateResult{}, NewCodedError(codeUnavailable, "unavailable", "the shell and settings areas are not loaded in this daemon")
	}
	if st.sandboxManaged() {
		return SandboxUpdateResult{}, NewCodedError(codeDenied, errSandboxLocked, map[string]any{"reason": "managed"})
	}
	type write struct {
		key, op string
		value   any
	}
	var writes []write
	if req.Enabled != nil {
		writes = append(writes, write{"sandbox.enabled", "set", *req.Enabled})
	}
	if req.AutoAllow != nil {
		writes = append(writes, write{"sandbox.autoAllowBashIfSandboxed", "set", *req.AutoAllow})
	}
	if req.AllowUnsandboxed != nil {
		writes = append(writes, write{"sandbox.allowUnsandboxedCommands", "set", *req.AllowUnsandboxed})
	}
	if req.Exclude != "" {
		// Claude Code's $rr: the pattern is added once.
		writes = append(writes, write{"sandbox.excludedCommands", "add", []string{req.Exclude}})
	}
	out := SandboxUpdateResult{Path: st.store.Paths().User}
	for _, w := range writes {
		raw, _ := json.Marshal(w.value)
		res, _, err := s.SettingsUpdate(ctx, SettingsUpdateRequest{
			SessionID: req.SessionID, Scope: string(settings.ScopeUser), Key: w.key, Op: w.op, Value: raw, By: req.By,
		})
		if err != nil {
			return out, err
		}
		out.Path = res.Path
		out.Changed = out.Changed || res.Changed
	}
	sb := sh.sb
	sb.cfgMu.Lock()
	if req.Enabled != nil {
		sb.cfg.Enabled = *req.Enabled
	}
	if req.AutoAllow != nil {
		sb.cfg.AutoAllow = *req.AutoAllow
	}
	if req.AllowUnsandboxed != nil {
		v := *req.AllowUnsandboxed
		sb.cfg.AllowUnsandboxedCommands = &v
	}
	if req.Exclude != "" && !sandboxHas(sb.cfg.ExcludedCommands, req.Exclude) {
		sb.cfg.ExcludedCommands = append(append([]string(nil), sb.cfg.ExcludedCommands...), req.Exclude)
	}
	sb.cfgMu.Unlock()
	if len(writes) > 0 {
		s.log.Info("sandbox: updated", "file", out.Path, "by", req.By, "session", req.SessionID)
	}
	status, err := s.SandboxStatus(ctx, "")
	if err != nil {
		return out, err
	}
	out.Status = status
	return out, nil
}

func sandboxHas(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
