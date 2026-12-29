package app

import (
	"errors"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	sbdlg "github.com/sxh-io/sxh/internal/tui/dialogs/sandbox"
)

// /sandbox [exclude "command pattern"] (Claude Code 2.1.337, a
// local-jsx command): with no argument the "Sandbox" dialog (Mode,
// Overrides, Config, Dependencies); `exclude "<pattern>"` adds a pattern
// to the excluded commands. The daemon's sandbox.update writes the keys
// to the project's local settings, as Claude Code does (an exclusion
// under the strict sandbox to the user settings), and the session's next
// command uses them. The description is the live state:
// "✔ sandbox enabled (auto-allow), fallback allowed (⏎ to configure)".

// GateSandbox: sandbox.status; GateSandboxUpdate: sandbox.update.
const (
	GateSandbox       daemonlink.Gate = "sandbox"
	GateSandboxUpdate daemonlink.Gate = "sandbox_update"
)

func init() {
	daemonlink.RegisterGate(GateSandbox, []string{"sandbox.status"})
	daemonlink.RegisterGate(GateSandboxUpdate, []string{"sandbox.update"})
	commands.Register(&commands.Command{
		Name: "sandbox", ArgHint: `exclude "command pattern"`,
		Description: "◯ sandbox disabled (⏎ to configure)",
		Describe: func(h commands.Host) string {
			if m := modelOf(h); m != nil {
				return sandboxDescription(sandboxCache(m))
			}
			return ""
		},
		// Claude Code hides it where the sandbox has no backend.
		Hidden: runtime.GOOS != "linux" && runtime.GOOS != "darwin",
		Gate:   string(GateSandbox),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.runSandbox(args)
		},
	})
	RegisterAttachHook(func(m *Model) tea.Cmd { return m.sandboxRefresh(nil) })
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(sbdlg.Choice); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.sandboxChoice(msg.(sbdlg.Choice)) }
		}
		return nil
	})
}

type sandboxState struct {
	known bool
	st    sbdlg.Status
}

func sandboxCache(m *Model) *sandboxState { return feature[sandboxState](m, "sandbox.status") }

// sandboxDescription is Claude Code's description getter.
func sandboxDescription(c *sandboxState) string {
	st := c.st
	icon := "◯"
	switch {
	case c.known && len(st.Errors) > 0 && st.Enabled:
		icon = "⚠"
	case c.known && len(st.Errors) > 0:
		// Off and unable to run: still the open circle (Claude Code
		// 2.1.358, live, without bubblewrap and socat).
	case st.Enabled:
		// Claude Code 2.1.351 (live): the heavy check mark.
		icon = "✔"
	}
	text := "sandbox disabled"
	if st.Enabled {
		text = "sandbox enabled"
		if st.AutoAllow {
			text = "sandbox enabled (auto-allow)"
		}
		if st.AllowUnsandboxed {
			text += ", fallback allowed"
		}
	}
	if st.Managed {
		text += " (managed)"
	}
	return icon + " " + text + " (⏎ to configure)"
}

// sandboxRefresh reads sandbox.status into the cache, then runs then.
func (m *Model) sandboxRefresh(then func(m *Model, st sbdlg.Status, err error) tea.Cmd) tea.Cmd {
	if m.s == nil || !m.gate(string(GateSandbox)) {
		return nil
	}
	return call(m, "sandbox.status", map[string]any{"session_id": m.sid()}, func(m *Model, st sbdlg.Status, err error) tea.Cmd {
		if err == nil {
			*sandboxCache(m) = sandboxState{known: true, st: st}
		}
		if then != nil {
			return then(m, st, err)
		}
		return nil
	})
}

func (m *Model) sandboxOut(args, text string, failed bool) tea.Cmd {
	o := recUser
	if failed {
		o = recStderr
	}
	return m.record("sandbox", args, text, o, toastFallback(text, 6*time.Second))
}

// sandboxQuotes strips one pair of surrounding quotes (Claude Code's
// /^["']|["']$/g).
var sandboxQuotes = regexp.MustCompile(`^["']|["']$`)

func (m *Model) runSandbox(args string) tea.Cmd {
	args = strings.TrimSpace(args)
	return m.sandboxRefresh(func(m *Model, st sbdlg.Status, err error) tea.Cmd {
		if err != nil {
			return m.sandboxOut(args, "Couldn't read the sandbox status: "+errText(err), true)
		}
		if st.Backend == "" {
			return m.sandboxOut(args, "Sandboxing only works on macOS, Linux, and WSL2.", true)
		}
		if st.Managed {
			return m.sandboxOut(args, "Sandbox settings can't be changed here. Higher-priority settings override them.", true)
		}
		if args == "" {
			return m.Push(sbdlg.New(st))
		}
		sub, rest, _ := strings.Cut(args, " ")
		if sub != "exclude" {
			return m.sandboxOut(args, `Unknown subcommand "`+sub+`". Available: exclude`, true)
		}
		pattern := strings.TrimSpace(rest)
		if pattern == "" {
			return m.sandboxOut(args, `Nothing excluded. Add a pattern, like /sandbox exclude "npm run test:*"`, true)
		}
		pattern = sandboxQuotes.ReplaceAllString(pattern, "")
		return m.sandboxUpdate(map[string]any{"exclude": pattern}, func(m *Model, path string) tea.Cmd {
			return m.sandboxOut(args, `Added "`+pattern+`" to excluded commands in `+m.sandboxPath(path), false)
		}, args)
	})
}

// sandboxLocalFile is the file /sandbox writes, as Claude Code writes
// .claude/settings.local.json.
const sandboxLocalFile = ".sxh/settings.local.json"

// sandboxPath is Claude Code's display of the settings file: relative to
// the working directory, absolute when it is outside.
func (m *Model) sandboxPath(path string) string {
	if path == "" {
		return sandboxLocalFile
	}
	if ws := m.o.Workspace; ws != "" {
		if rel, err := filepath.Rel(ws, path); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	return path
}

type sandboxUpdateResult struct {
	Path   string       `json:"path"`
	Status sbdlg.Status `json:"status"`
}

func (m *Model) sandboxUpdate(params map[string]any, ok func(m *Model, path string) tea.Cmd, args string) tea.Cmd {
	params["session_id"] = m.sid()
	return call(m, "sandbox.update", params, func(m *Model, r sandboxUpdateResult, err error) tea.Cmd {
		if why := sandboxExcludeRefusal(err); why != "" {
			// The exclusion's own refusal is the whole answer (Claude
			// Code 2.1.352: "Nothing excluded. This session can't
			// exclude a command for just this project.").
			return m.sandboxOut(args, why, true)
		}
		if err != nil {
			// Claude Code's P: "✗ Sandbox settings not changed: <file>
			// couldn't be updated (<why>)."
			return m.sandboxOut(args, "✗ Sandbox settings not changed: "+sandboxLocalFile+" couldn't be updated ("+errText(err)+").", true)
		}
		c := sandboxCache(m)
		c.known, c.st.Enabled, c.st.AutoAllow, c.st.AllowUnsandboxed = true, r.Status.Enabled, r.Status.AutoAllow, r.Status.AllowUnsandboxed
		c.st.ExcludedCommands = r.Status.ExcludedCommands
		return ok(m, r.Path)
	})
}

// sandboxExcludeRefusal is the daemon's answer to an exclusion it
// refused for a reason of its own ("" for any other error): the
// session cannot save one for the project, --settings ignore project
// exclusions, or the list is the administrator's.
func sandboxExcludeRefusal(err error) string {
	var re *daemonlink.RPCError
	if !errors.As(err, &re) {
		return ""
	}
	d, _ := re.Data.(map[string]any)
	switch d["reason"] {
	case "no_project_scope", "flag_strict", "managed_only", "user_settings_disabled":
		return re.Message
	}
	return ""
}

func (m *Model) sandboxChoice(c sbdlg.Choice) tea.Cmd {
	params := map[string]any{}
	if c.Enabled != nil {
		params["enabled"] = *c.Enabled
	}
	if c.AutoAllow != nil {
		params["auto_allow"] = *c.AutoAllow
	}
	if c.AllowUnsandboxed != nil {
		params["allow_unsandboxed_commands"] = *c.AllowUnsandboxed
	}
	return m.sandboxUpdate(params, func(m *Model, _ string) tea.Cmd {
		return m.sandboxOut("", c.Result, false)
	}, "")
}
