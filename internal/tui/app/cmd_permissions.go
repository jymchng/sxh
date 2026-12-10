package app

import (
	"encoding/json"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// /permissions (CMD-09, PERM-13; capture tui/27): the rules the daemon
// applies to this session, by effect, with add and remove for approvers.
// The rules live in sxh-daemon (permission.rules.list/add/remove); the client
// never edits settings files (PERM-12).
func init() {
	commands.Register(&commands.Command{
		Name:        "permissions",
		Aliases:     []string{"allowed-tools"},
		Description: "Manage allow and deny tool permission rules",
		Gate:        string(daemonlink.GatePermissionRules),
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := h.(host).m
			d := dialogs.NewPermissions(dialogs.PermissionsOptions{
				CanEdit: m.o.Role.CanApprove(), Role: string(m.o.Role), Workspace: m.s.Info().WorkspacePath,
				AutoMode:     m.gate(string(daemonlink.GateAutoMode)),
				BlockedRetry: m.gate(string(daemonlink.GatePermissionBlockedRetry)),
				MidTurn:      func() bool { return m.s.ActiveTurn() != nil },
				Editor:       autoEditorName(),
				Home:         m.o.Term.Home,
			})
			return tea.Batch(m.Push(d), m.loadRules(), m.loadBlocked(), m.loadPermDirs())
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case rulesMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				r := msg.(rulesMsg)
				d, ok := m.dlg.Get("permissions").(*dialogs.Permissions)
				if !ok {
					return nil
				}
				if r.err != nil {
					d.SetError("permission.rules.list failed: " + r.err.Error())
					return nil
				}
				d.SetRules(r.list, r.rev)
				return nil
			}
		case blockedMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				if d, ok := m.dlg.Get("permissions").(*dialogs.Permissions); ok && msg.(blockedMsg).err == nil {
					d.SetBlocked(msg.(blockedMsg).list)
				}
				return nil
			}
		case ruleEditMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				r := msg.(ruleEditMsg)
				d, ok := m.dlg.Get("permissions").(*dialogs.Permissions)
				if !ok {
					return nil
				}
				d.Done()
				if r.err != nil {
					if r.failed != "" {
						d.Changed(r.failed)
					} else {
						d.SetError(r.op + " failed: " + errText(r.err))
					}
					return m.loadRules()
				}
				d.Changed(r.done)
				return tea.Batch(m.loadRules(), m.loadPermDirs())
			}
		case dialogs.BlockedRetryIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.blockedRetry(msg.(dialogs.BlockedRetryIntent)) }
		case blockedRetryMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				r := msg.(blockedRetryMsg)
				if r.err != nil {
					m.toast("Could not approve the blocked call: "+errText(r.err), 6*time.Second)
					return nil
				}
				if r.itemID != "" && m.s.Item(r.itemID) == nil {
					// Recorded behind the running turn: shown until it lands.
					st := feature[localRecords](m, "local_command")
					st.recs = append(st.recs, &localRecord{itemID: r.itemID, cmd: localCommand{
						Command: "permissions", Retry: &transcript.RetryGrant{Calls: r.calls, AtNextPrompt: r.atNextPrompt},
					}})
				}
				return nil
			}
		case dialogs.RulesRefreshIntent:
			return func(m *Model, _ tea.Msg) tea.Cmd { return tea.Batch(m.loadRules(), m.loadBlocked()) }
		case dialogs.RuleAddIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				d := msg.(dialogs.RuleAddIntent)
				// Claude Code's line: "Added allow rule X" (a rule saved
				// to settings), with " for this session only, not saved
				// to settings" for a session grant.
				done := "Added " + d.Effect + " rule " + d.Rule
				switch {
				case (d.Scope == "local" || d.Scope == "project" || d.Scope == "user") && m.gate(string(daemonlink.GateSettings)):
					return m.ruleEdit("settings.update", map[string]any{"session_id": m.s.ID(), "scope": d.Scope,
						"key": "permissions." + d.Effect, "op": "add", "value": []string{d.Rule}}, done, "")
				case d.Scope != "session":
					d.Scope = "workspace" // no settings support: a workspace grant
				default:
					done += " for this session only, not saved to settings"
				}
				params := map[string]any{"session_id": m.s.ID(), "scope": d.Scope, "tool_pattern": d.ToolPattern, "effect": d.Effect}
				if d.ResourcePattern != "" {
					params["resource_pattern"] = d.ResourcePattern
				}
				return m.ruleEdit("permission.rules.add", params, done, "")
			}
		case dialogs.RuleRemoveIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				d := msg.(dialogs.RuleRemoveIntent)
				done := "Deleted " + d.Effect + " rule " + d.Rule
				failed := "Could not delete " + d.Rule + " — the rule is unchanged"
				if d.Scope != "" {
					return m.ruleEdit("settings.update", map[string]any{"session_id": m.s.ID(), "scope": d.Scope,
						"key": "permissions." + d.Effect, "op": "remove", "value": []string{d.Rule}}, done, failed)
				}
				return m.ruleEdit("permission.rules.remove", map[string]any{"session_id": m.s.ID(), "rule_id": d.RuleID}, done, failed)
			}
		case dialogs.DirAddIntent:
			return func(m *Model, _ tea.Msg) tea.Cmd { return m.permAddDir() }
		case dialogs.DirRemoveIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				p := msg.(dialogs.DirRemoveIntent).Path
				return m.ruleEdit("session.remove_dir", map[string]any{"session_id": m.s.ID(), "path": p},
					"Removed directory "+m.showPath(p)+" from workspace", "")
			}
		case permDirsMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				if d, ok := m.dlg.Get("permissions").(*dialogs.Permissions); ok && msg.(permDirsMsg).err == nil {
					r := msg.(permDirsMsg).roots
					d.SetDirs(r.Primary, r.Roots)
				}
				return nil
			}
		}
		return nil
	})
}

type rulesMsg struct {
	list dialogs.RulesList
	rev  int64
	err  error
}

type blockedMsg struct {
	list []dialogs.BlockedEntry
	err  error
}

type blockedRetryMsg struct {
	calls        []string
	atNextPrompt bool
	itemID       string
	err          error
}

// blockedRetry sends the marks of the Recently blocked tab
// (permission.blocked.retry): the model is told it may retry the exact
// calls, at once for a retry on an idle session.
func (m *Model) blockedRetry(in dialogs.BlockedRetryIntent) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	call := func(seqs []int64, retry bool) tea.Cmd {
		if len(seqs) == 0 {
			return nil
		}
		key := newIdemKey()
		return func() tea.Msg {
			var out struct {
				Calls        []string `json:"calls"`
				AtNextPrompt bool     `json:"at_next_prompt"`
				ItemID       string   `json:"item_id"`
			}
			err := link.Call(ctx, "permission.blocked.retry", map[string]any{
				"session_id": sid, "sequences": seqs, "retry": retry, "idempotency_key": key}, &out)
			return blockedRetryMsg{calls: out.Calls, atNextPrompt: out.AtNextPrompt, itemID: out.ItemID, err: err}
		}
	}
	return tea.Batch(call(in.Approve, false), call(in.Retry, true))
}

type ruleEditMsg struct {
	op, done, failed string
	err              error
}

type permDirsMsg struct {
	roots workspaceRoots
	err   error
}

// loadPermDirs reads the working directories for the Workspace tab
// (workspace.roots).
func (m *Model) loadPermDirs() tea.Cmd {
	if !m.gate(string(daemonlink.GateRoots)) {
		return nil
	}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		var r workspaceRoots
		err := link.Call(ctx, "workspace.roots", map[string]any{"session_id": sid}, &r)
		return permDirsMsg{roots: r, err: err}
	}
}

const permAddDirID = "permissions-add-dir"

// permAddDir is the Workspace tab's "Add directory…": Claude Code's "Add
// directory to workspace" field, then "Yes, for this session", "Yes, and
// remember this directory" (local settings) or "No". The change joins
// the /permissions record ("Added directory X to workspace for this
// session" / "… and saved to local settings").
func (m *Model) permAddDir() tea.Cmd {
	if !m.gate(string(daemonlink.GateRoots)) {
		m.toast("Adding a working directory needs daemon support (workspace_roots)", 4*time.Second)
		return nil
	}
	var in *kit.Input
	in = &kit.Input{
		InputID: permAddDirID, Heading: "Add directory to workspace",
		Help:        []string{"  " + kit.Dim(m.env(), "sxh will be able to read files in this directory and make edits when accept edits is on.")},
		Label:       "Directory path: ",
		Placeholder: "../other-project",
		Hint:        "enter to add · esc to cancel",
		Stay:        true,
		Suggest:     m.dirSuggestions,
	}
	in.Submit = func(v string) tea.Cmd {
		if strings.TrimSpace(v) == "" {
			in.Err = "Give a directory path."
			return nil
		}
		path := m.resolveDir(v)
		return call(m, "session.add_dir", map[string]any{"session_id": m.sid(), "path": path, "check": true}, func(m *Model, r workspaceRoots, err error) tea.Cmd {
			if err != nil || r.Added == "" {
				in.Err = m.addDirOutcome(path, r, err)
				return nil
			}
			abs := r.Added
			opts := []dialogs.Option{
				{Label: "Yes, for this session", Value: "session"},
				{Label: "Yes, and remember this directory", Value: "remember"},
				{Label: "No", Value: "no"},
			}
			menu := &kit.Menu{
				PaneID: permAddDirID + "-ask", Heading: "Add directory to workspace",
				Subtitle: []string{"  " + m.env().Theme.Render(theme.Suggestion, m.showPath(abs))},
				Sel:      dialogs.NewSelect(opts),
				Hint:     "enter to select · esc to cancel",
				Cancel:   func() tea.Cmd { return dialogs.Close(permAddDirID+"-ask", "") },
			}
			menu.Choose = func(o dialogs.Option) tea.Cmd {
				closeCmd := dialogs.Close(permAddDirID+"-ask", "")
				if o.Value == "no" {
					return closeCmd
				}
				remember := o.Value == "remember"
				return tea.Batch(closeCmd, call(m, "session.add_dir", map[string]any{"session_id": m.sid(), "path": abs}, func(m *Model, _ workspaceRoots, err error) tea.Cmd {
					d, ok := m.dlg.Get("permissions").(*dialogs.Permissions)
					if err != nil {
						if ok {
							d.SetError("session.add_dir failed: " + errText(err))
						}
						return nil
					}
					line := "Added directory " + m.showPath(abs) + " to workspace for this session"
					done := func(line string) tea.Cmd {
						if ok {
							d.Changed(line)
						}
						return m.loadPermDirs()
					}
					if !remember {
						return done(line)
					}
					return call(m, "settings.update", map[string]any{"session_id": m.sid(), "scope": "local",
						"key": "permissions.additionalDirectories", "op": "add", "value": []string{abs}}, func(m *Model, _ json.RawMessage, err error) tea.Cmd {
						if err != nil {
							return done(line)
						}
						return done("Added directory " + m.showPath(abs) + " to workspace and saved to local settings")
					})
				}))
			}
			return tea.Batch(dialogs.Close(permAddDirID, ""), m.Push(menu))
		})
	}
	return m.Push(in)
}

func (m *Model) loadRules() tea.Cmd {
	link, ctx, sid, rev := m.o.Link, m.ctx, m.s.ID(), state.RulesRev(m.s)
	return func() tea.Msg {
		var l dialogs.RulesList
		err := link.Call(ctx, "permission.rules.list", map[string]any{"session_id": sid}, &l)
		return rulesMsg{list: l, rev: rev, err: err}
	}
}

// loadBlocked reads the recently blocked list (PERM-14,
// permission.blocked.list) when the daemon serves it.
func (m *Model) loadBlocked() tea.Cmd {
	if !m.gate(string(daemonlink.GatePermissionBlocked)) {
		return nil
	}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		var out struct {
			Blocked []dialogs.BlockedEntry `json:"blocked"`
		}
		err := link.Call(ctx, "permission.blocked.list", map[string]any{"session_id": sid}, &out)
		return blockedMsg{list: out.Blocked, err: err}
	}
}

// ruleEdit runs one change of the dialog; done (or failed, when set) is
// the line it adds to the record kept when the dialog closes.
func (m *Model) ruleEdit(method string, params map[string]any, done, failed string) tea.Cmd {
	link, ctx := m.o.Link, m.ctx
	return func() tea.Msg {
		return ruleEditMsg{op: method, done: done, failed: failed, err: link.Call(ctx, method, params, nil)}
	}
}
