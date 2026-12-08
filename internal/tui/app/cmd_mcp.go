package app

import (
	"os/exec"
	"runtime"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	mcpdlg "github.com/sxh-io/sxh/internal/tui/dialogs/mcp"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /mcp [reconnect|enable|disable|auth <name>] (CMD-39, EXT-09). Data and
// actions: mcp.list, mcp.restart, mcp.set_enabled, mcp.approve,
// mcp.authenticate, mcp.complete_auth, mcp.clear_auth (BE-D2,
// docs/protocol/extensions.md). The dialog follows mcp.status_changed and
// extensions.reloaded.

// mcpAuthStart is the mcp.authenticate result.
type mcpAuthStart struct {
	Server       string        `json:"server"`
	AuthorizeURL string        `json:"authorize_url"`
	RedirectURI  string        `json:"redirect_uri"`
	State        mcpdlg.Server `json:"state"`
}

// openURL opens a sign-in page in the user's browser (best effort; the
// URL is always shown too). Tests replace it.
var openURL = func(u string) {
	name := "xdg-open"
	if runtime.GOOS == "darwin" {
		name = "open"
	}
	if p, err := exec.LookPath(name); err == nil {
		c := exec.Command(p, u)
		if c.Start() == nil {
			go func() { _ = c.Wait() }()
		}
	}
}

// mcpApproval is the mcp.approve result.
type mcpApproval struct {
	Server   string        `json:"server"`
	Approved bool          `json:"approved"`
	All      bool          `json:"all"`
	State    mcpdlg.Server `json:"state"`
}

func init() {
	commands.Register(&commands.Command{
		Name: "mcp", ArgHint: "[reconnect|enable|disable (<server>|all)]",
		Description: "Manage MCP servers",
		Gate:        string(daemonlink.GateMCP),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.mcpCommand(strings.Fields(args))
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case mcpdlg.Restart, mcpdlg.SetEnabled, mcpdlg.Approve, mcpdlg.Refresh, mcpdlg.Authenticate, mcpdlg.ClearAuth:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.mcpIntent(msg) }
		}
		return nil
	})
	// Extension state changed in sxh-daemon: open extension dialogs read their
	// list again (they watch kit.ExtRevKey).
	for _, typ := range []string{"mcp.status_changed", "extensions.reloaded"} {
		state.Register(typ, func(s *state.Session, e state.Event) state.Change {
			n, _ := s.Ext(kit.ExtRevKey).(int)
			s.SetExt(kit.ExtRevKey, n+1)
			return state.Change{Session: true}
		})
	}
}

func (m *Model) mcpDialog() *mcpdlg.Dialog {
	d, _ := m.dlg.Get(mcpdlg.ID).(*mcpdlg.Dialog)
	return d
}

func (m *Model) mcpCommand(f []string) tea.Cmd {
	const usage = "Usage: /mcp [reconnect|enable|disable|auth <name>]; /mcp auth <name> <redirect URL> finishes a sign-in"
	if len(f) == 0 {
		// Claude Code keeps nothing when the /mcp dialog closes.
		return extOpen(m, "mcp.list", mcpdlg.New)
	}
	// /mcp <args> outcomes, refusals included, are user records, as in
	// Claude Code (`Turned off MCP server "x"`, `MCP server "x" not found`).
	args := strings.Join(f, " ")
	user := func(text string, tok theme.Token) tea.Cmd {
		return m.record("mcp", args, text, recUser, noticeLines(tok, text))
	}
	// result keeps text; a daemon without records gets legacy (sxh's own
	// wording, as before).
	result := func(text, legacy string, tok theme.Token) tea.Cmd {
		return m.record("mcp", args, text, recUser, noticeLines(tok, legacy))
	}
	refused := func(method string) func(m *Model, err error) tea.Cmd {
		return func(m *Model, err error) tea.Cmd {
			return m.record("mcp", args, errText(err), recUser, func(m *Model) tea.Cmd { return m.failed(method, err) })
		}
	}
	if strings.EqualFold(f[0], "auth") && len(f) == 3 {
		p := map[string]any{"session_id": m.sid(), "name": f[1], "callback_url": f[2]}
		return call(m, "mcp.complete_auth", p, func(m *Model, s mcpdlg.Server, err error) tea.Cmd {
			if err != nil {
				return refused("mcp.complete_auth")(m, err)
			}
			text, _ := mcpdlg.Outcome(s)
			return user("Authentication successful. MCP server "+text, theme.Success)
		})
	}
	if strings.EqualFold(f[0], "auth") && len(f) == 2 {
		return m.mcpAuthenticate(f[1], false)
	}
	if len(f) != 2 {
		return m.record("mcp", args, usage, recUser, toastFallback(usage, 5*time.Second))
	}
	method, params := "", map[string]any{"session_id": m.sid(), "name": f[1]}
	switch strings.ToLower(f[0]) {
	case "reconnect", "restart":
		method = "mcp.restart"
	case "enable":
		method, params["enabled"] = "mcp.set_enabled", true
	case "disable":
		method, params["enabled"] = "mcp.set_enabled", false
	default:
		return m.record("mcp", args, usage, recUser, toastFallback(usage, 5*time.Second))
	}
	verb := strings.ToLower(f[0])
	return call(m, method, params, func(m *Model, s mcpdlg.Server, err error) tea.Cmd {
		if err != nil {
			return refused(method)(m, err)
		}
		legacy, ok := mcpdlg.Outcome(s)
		if s.Name == "" {
			s.Name = f[1]
		}
		text, tok := mcpArgOutcome(verb, s)
		if !ok {
			tok = theme.Error
		}
		return result(text, "MCP server "+legacy, tok)
	})
}

// mcpIntent runs an action chosen in the dialog; the outcome (or the
// daemon's error) is shown in the dialog, then the list is read again.
func (m *Model) mcpIntent(msg tea.Msg) tea.Cmd {
	d := m.mcpDialog()
	if d == nil {
		return nil
	}
	done := func(method string) func(m *Model, s mcpdlg.Server, err error) tea.Cmd {
		return func(m *Model, s mcpdlg.Server, err error) tea.Cmd {
			d := m.mcpDialog()
			if d == nil {
				if err != nil {
					return m.failed(method, err)
				}
				return nil
			}
			if err != nil {
				d.Flash(method+" failed: "+err.Error(), theme.Error)
				return nil
			}
			text, ok := mcpdlg.Outcome(s)
			tok := theme.Success
			if !ok {
				tok = theme.Error
			}
			return m.mcpReload(text, tok)
		}
	}
	base := func(name string) map[string]any { return map[string]any{"session_id": m.sid(), "name": name} }
	switch v := msg.(type) {
	case mcpdlg.Refresh:
		return m.mcpReload("", theme.Text)
	case mcpdlg.Restart:
		d.Flash("Restarting "+v.Name+"…", theme.Subtle)
		return call(m, "mcp.restart", base(v.Name), done("mcp.restart"))
	case mcpdlg.Authenticate:
		d.Flash("Starting the sign-in to "+v.Name+"…", theme.Subtle)
		return m.mcpAuthenticate(v.Name, true)
	case mcpdlg.ClearAuth:
		return call(m, "mcp.clear_auth", base(v.Name), func(m *Model, s mcpdlg.Server, err error) tea.Cmd {
			if err != nil {
				return done("mcp.clear_auth")(m, s, err)
			}
			return m.mcpReload("Authentication cleared", theme.Success)
		})
	case mcpdlg.SetEnabled:
		p := base(v.Name)
		p["enabled"] = v.Enabled
		return call(m, "mcp.set_enabled", p, done("mcp.set_enabled"))
	case mcpdlg.Approve:
		p := base(v.Name)
		p["approved"] = v.Approved
		if v.All {
			p["all"] = true
		}
		return call(m, "mcp.approve", p, func(m *Model, r mcpApproval, err error) tea.Cmd {
			if err == nil && r.State.Name == "" {
				r.State.Name = v.Name
			}
			return done("mcp.approve")(m, r.State, err)
		})
	}
	return nil
}

// mcpAuthenticate starts an OAuth sign-in: it opens the page in the
// browser and shows the URL (in the open /mcp dialog, or as a notice).
// The daemon finishes the sign-in; mcp.status_changed updates the
// dialog.
func (m *Model) mcpAuthenticate(name string, inDialog bool) tea.Cmd {
	p := map[string]any{"session_id": m.sid(), "name": name}
	return call(m, "mcp.authenticate", p, func(m *Model, r mcpAuthStart, err error) tea.Cmd {
		d := m.mcpDialog()
		if err != nil {
			if inDialog && d != nil {
				d.Flash("mcp.authenticate failed: "+err.Error(), theme.Error)
				return nil
			}
			return m.record("mcp", "auth "+name, errText(err), recUser, func(m *Model) tea.Cmd { return m.failed("mcp.authenticate", err) })
		}
		openURL(r.AuthorizeURL)
		if inDialog && d != nil {
			return m.mcpReload("Opening your browser to sign in to "+name+"…", theme.Subtle)
		}
		text := "Authenticating with " + name + "… Opening your browser. If it does not open, open this URL: " + r.AuthorizeURL
		return m.record("mcp", "auth "+name, text, recUser, noticeFallback(text))
	})
}

// mcpReload reads mcp.list into the open dialog and shows flash (the
// outcome of the action that led here).
func (m *Model) mcpReload(flash string, tok theme.Token) tea.Cmd {
	return extReload[mcpdlg.List, *mcpdlg.Dialog](m, mcpdlg.ID, "mcp.list", flash, tok)
}

// extDialog is an extension dialog over one list result L.
type extDialog[L any] interface {
	dialogs.Dialog
	Baseline(v any)
	Set(l L)
	Flash(text string, tok theme.Token)
}

// extOpen reads a session's extension list and opens its dialog.
func extOpen[L any, D extDialog[L]](m *Model, method string, mk func(L) D) tea.Cmd {
	return call(m, method, map[string]any{"session_id": m.sid()}, func(m *Model, l L, err error) tea.Cmd {
		if err != nil {
			return m.failed(method, err)
		}
		d := mk(l)
		d.Baseline(m.s.Ext(kit.ExtRevKey))
		return m.Push(d)
	})
}

// extReload reads the list again into the open dialog id and shows flash
// (the outcome of the action that led here); a failed read is shown too.
func extReload[L any, D extDialog[L]](m *Model, id, method, flash string, tok theme.Token) tea.Cmd {
	return call(m, method, map[string]any{"session_id": m.sid()}, func(m *Model, l L, err error) tea.Cmd {
		d, ok := m.dlg.Get(id).(D)
		if !ok {
			return nil
		}
		if err != nil {
			d.Flash(method+" failed: "+err.Error(), theme.Error)
			return nil
		}
		d.Set(l)
		if flash != "" {
			d.Flash(flash, tok)
		}
		return nil
	})
}

// mcpArgOutcome is the outcome of /mcp enable|disable|reconnect <name>,
// in Claude Code's words where it has them.
func mcpArgOutcome(verb string, s mcpdlg.Server) (string, theme.Token) {
	text, ok := mcpdlg.Outcome(s)
	name := kit.Clean(s.Name)
	switch verb {
	case "enable":
		if ok {
			return `Turned on MCP server "` + name + `"`, theme.Text
		}
		return `Turned on MCP server "` + name + `" · ` + text, theme.Error
	case "disable":
		return `Turned off MCP server "` + name + `"`, theme.Text
	}
	if ok && s.Status == "connected" {
		return "Reconnected to " + name + ".", theme.Text
	}
	if ok {
		return "MCP server " + text, theme.Text
	}
	return "Couldn't reconnect to " + name + " · " + text, theme.Error
}
