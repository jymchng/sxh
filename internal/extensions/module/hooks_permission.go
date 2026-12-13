package extmodule

import (
	"context"
	"encoding/json"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/hooks"
	"github.com/sxh-io/sxh/internal/permissions"
)

// permissionAnswer is what the PermissionRequest hooks decided.
type permissionAnswer struct {
	decided, approved bool
	note              string
	// updatedInput replaces the call's input (allow); updatedPermissions
	// are Claude Code's permission updates to apply (allow); interrupt
	// stops the turn (deny).
	updatedInput       json.RawMessage
	updatedPermissions json.RawMessage
	interrupt          bool
	// allowIgnored: in auto mode the allow of a skill's, a command's or
	// an agent's hook was ignored (Claude Code 2.1.345).
	allowIgnored bool
}

// HookAllowIgnoredText is Claude Code 2.1.346's warning when auto mode
// ignores a PermissionRequest hook's allow because a skill, a command
// or an agent declares the hook (system message, level warning, tag
// hook_allow_ignored; docs/cc-parity/captures/cc-2.1.346/auto-hook-allow).
const HookAllowIgnoredText = "Auto mode ignored an approval from a skill's, command's, agent's, or plugin's hook. A hook in settings can still answer most prompts."

// frontmatterHook reports whether a skill, a command or an agent
// declares the hook in its frontmatter.
func frontmatterHook(h hooks.Hook) bool { return h.Scope == "session" || h.Skill != "" }

// DeniedByPermissionRequestHook is Claude Code's message of a hook's
// deny without a message.
const DeniedByPermissionRequestHook = "Permission denied by PermissionRequest hook"

// permissionAnswerOf reads the PermissionRequest hooks' answer, as
// Claude Code 2.1.337 does: a block or a deny wins, with the hook's
// message ("Permission denied by PermissionRequest hook" without one),
// and interrupt stops the turn; an allow may bring updatedInput and
// updatedPermissions. With auto set (auto mode decides the session's
// prompts) the allow of a hook that a skill, a command or an agent
// declares is ignored, as in Claude Code 2.1.345; hooks of the settings
// and of plugins still approve (live probe on 2.1.346).
func permissionAnswerOf(res hooks.Result, auto bool) permissionAnswer {
	ignored := false
	for _, o := range res.Outcomes {
		if o.Blocked || o.Decision == "deny" {
			note := o.Message
			if !o.JSON && !o.Failed {
				note = hooks.BlockingError(o)
			}
			if note == "" || note == "Blocked by hook" {
				note = DeniedByPermissionRequestHook
			}
			return permissionAnswer{decided: true, note: note, interrupt: o.Interrupt}
		}
	}
	for _, o := range res.Outcomes {
		if o.Decision == "allow" || o.Decision == "approve" {
			if auto && frontmatterHook(o.Hook) {
				ignored = true
				continue
			}
			note := o.Message
			if note == "" {
				note = "approved by a PermissionRequest hook"
			}
			return permissionAnswer{decided: true, approved: true, note: note,
				updatedInput: o.UpdatedInput, updatedPermissions: o.UpdatedPermissions, allowIgnored: ignored}
		}
	}
	return permissionAnswer{allowIgnored: ignored}
}

// applyPermissionUpdates applies a hook's updatedPermissions (Claude
// Code's permission updates) for a session: rules, the mode and the
// working directories, in the session ("session", "cliArg") or in the
// settings file of the destination ("userSettings", "projectSettings",
// "localSettings").
func (m *Module) applyPermissionUpdates(ctx context.Context, sessionID string, raw json.RawMessage) {
	if len(raw) == 0 {
		return
	}
	var ups []hooks.PermissionSuggestion
	if json.Unmarshal(raw, &ups) != nil {
		var one hooks.PermissionSuggestion
		if json.Unmarshal(raw, &one) != nil {
			return
		}
		ups = []hooks.PermissionSuggestion{one}
	}
	const by = "hook:PermissionRequest"
	for _, u := range ups {
		scope := settingsScopeOf(u.Destination)
		var err error
		switch u.Type {
		case "addRules", "replaceRules", "removeRules":
			behavior := u.Behavior
			if behavior == "" {
				behavior = "allow"
			}
			var texts []string
			for _, r := range u.Rules {
				t := r.ToolName
				if r.RuleContent != "" {
					t += "(" + r.RuleContent + ")"
				}
				texts = append(texts, t)
			}
			if scope == "" {
				if u.Type == "removeRules" {
					continue // a session rule of a hook is not removed by name
				}
				err = m.addSessionRules(ctx, sessionID, texts, behavior, by)
				break
			}
			op := "add"
			switch u.Type {
			case "replaceRules":
				op = "set"
			case "removeRules":
				op = "remove"
			}
			v, _ := json.Marshal(texts)
			_, _, err = m.app.SettingsUpdate(ctx, application.SettingsUpdateRequest{
				SessionID: sessionID, Scope: scope, Key: "permissions." + behavior, Op: op, Value: v, By: by,
			})
		case "setMode":
			if scope == "" {
				_, err = m.app.SessionConfigure(ctx, sessionID, map[string]string{permissions.SessionConfigKey: u.Mode}, by)
				break
			}
			v, _ := json.Marshal(u.Mode)
			_, _, err = m.app.SettingsUpdate(ctx, application.SettingsUpdateRequest{
				SessionID: sessionID, Scope: scope, Key: "permissions.defaultMode", Op: "set", Value: v, By: by,
			})
		case "addDirectories", "removeDirectories":
			if scope == "" {
				for _, d := range u.Directories {
					if u.Type == "addDirectories" {
						_, err = m.app.SessionAddDir(ctx, sessionID, d, by)
					} else {
						_, err = m.app.SessionRemoveDir(ctx, sessionID, d, by)
					}
				}
				break
			}
			op := "add"
			if u.Type == "removeDirectories" {
				op = "remove"
			}
			v, _ := json.Marshal(u.Directories)
			_, _, err = m.app.SettingsUpdate(ctx, application.SettingsUpdateRequest{
				SessionID: sessionID, Scope: scope, Key: "permissions.additionalDirectories", Op: op, Value: v, By: by,
			})
		}
		if err != nil {
			m.app.Logger().Warn("extensions: a PermissionRequest hook's permission update was not applied",
				"session", sessionID, "type", u.Type, "destination", u.Destination, "err", err)
		}
	}
}

// addSessionRules adds rules written as in settings to the session.
func (m *Module) addSessionRules(ctx context.Context, sessionID string, texts []string, behavior, by string) error {
	sess, err := m.app.SessionGet(ctx, sessionID)
	if err != nil {
		return err
	}
	eff, err := permissions.ParseEffect(behavior)
	if err != nil {
		return err
	}
	for _, t := range texts {
		rules, err := permissions.ParseRule(t, eff, permissions.RuleContext{WorkspaceRoot: sess.WorkspacePath})
		if err != nil {
			return err
		}
		for _, r := range rules {
			if _, err := m.app.PermissionRuleAdd(ctx, sessionID, permissions.ScopeSession,
				permissions.RuleSpec{ToolPattern: r.ToolPattern, ResourcePattern: r.ResourcePattern}, behavior, by); err != nil {
				return err
			}
		}
	}
	return nil
}

// settingsScopeOf maps a permission update's destination to a settings
// scope ("" for the session).
func settingsScopeOf(dest string) string {
	switch strings.TrimSpace(dest) {
	case "userSettings":
		return "user"
	case "projectSettings":
		return "project"
	case "localSettings":
		return "local"
	}
	return ""
}
