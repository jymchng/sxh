package app

import (
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	mcpdlg "github.com/sxh-io/sxh/internal/tui/dialogs/mcp"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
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
			return m.mcpCommand(strings.TrimSpace(args))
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
	// An MCP tool asks for approval: the prompt shows the tool's title
	// and description (Claude Code's About block), read from mcp.list.
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "permission.requested" {
			return nil
		}
		var p struct {
			Tool string `json:"tool"`
		}
		if ev.Decode(&p) != nil || !strings.HasPrefix(p.Tool, "mcp__") {
			return nil
		}
		if known, _ := m.s.Ext(dialogs.MCPAboutKey).(map[string]dialogs.MCPAbout); known != nil {
			if _, ok := known[p.Tool]; ok {
				return nil
			}
		}
		return call(m, "mcp.list", map[string]any{"session_id": m.sid()}, func(m *Model, l mcpdlg.List, err error) tea.Cmd {
			if err != nil {
				return nil
			}
			about := map[string]dialogs.MCPAbout{}
			for _, s := range l.Servers {
				for _, t := range s.Tools {
					about[t.ToolName] = dialogs.MCPAbout{Title: t.Title, Description: t.Description}
				}
			}
			m.s.SetExt(dialogs.MCPAboutKey, about)
			return nil
		})
	})
	// A remote server dropped and the daemon reconnects: Claude Code's
	// notice (`MCP server "x" disconnected · still retrying · open /mcp
	// to reconnect now`), sent with the status change.
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "mcp.status_changed" {
			return nil
		}
		var p struct {
			Notice string `json:"notice"`
		}
		if ev.Decode(&p) == nil && p.Notice != "" {
			m.toast(term.Sanitize(p.Notice, term.Inline), 8*time.Second)
		}
		return nil
	})
	// The panel closes with Claude Code's outcome as the command's user
	// record ("Reconnected to x."); closed otherwise, "MCP dialog
	// dismissed" is dropped in fullscreen: nothing is kept.
	recordOnClose(mcpdlg.ID, func(_ *Model, _ *dialogOpener, toast string) (string, recOpts, bool) {
		return toast, recUser, toast != ""
	})
}

func (m *Model) mcpDialog() *mcpdlg.Dialog {
	d, _ := m.dlg.Get(mcpdlg.ID).(*mcpdlg.Dialog)
	return d
}

// mcpOpen opens the panel (Claude Code: /mcp, and /mcp with arguments it
// does not recognise). With no server it keeps Claude Code's "No MCP
// servers loaded. …" record instead.
func (m *Model) mcpOpen(args string) tea.Cmd {
	return call(m, "mcp.list", map[string]any{"session_id": m.sid()}, func(m *Model, l mcpdlg.List, err error) tea.Cmd {
		if err != nil {
			return m.failed("mcp.list", err)
		}
		if len(l.Servers) == 0 && !l.Off && l.Trusted {
			return m.record("mcp", args, mcpdlg.EmptyText, recUser, noticeFallback(mcpdlg.EmptyText))
		}
		m.openedBy(mcpdlg.ID, "mcp", args)
		d := mcpdlg.New(l)
		d.Baseline(m.s.Ext(kit.ExtRevKey))
		return m.Push(d)
	})
}

// mcpCommand is /mcp [reconnect|enable|disable (<server>|all)], with
// Claude Code 2.1.337's outcomes as user records. Anything else opens
// the panel.
func (m *Model) mcpCommand(args string) tea.Cmd {
	verb, target, _ := strings.Cut(args, " ")
	target = strings.TrimSpace(target)
	user := func(text string) tea.Cmd { return m.record("mcp", args, text, recUser, noticeFallback(text)) }
	switch {
	case verb == "reconnect" && target != "":
		return call(m, "mcp.list", map[string]any{"session_id": m.sid()}, func(m *Model, l mcpdlg.List, err error) tea.Cmd {
			if err != nil {
				return user("Error: " + errText(err))
			}
			if target == "all" {
				return m.mcpReconnectAll(args, l)
			}
			s, ok := mcpFind(l, target)
			switch {
			case !ok:
				return user(`MCP server "` + kit.Clean(target) + `" not found`)
			case s.Status == "disabled" || !s.Enabled:
				return user(`"` + kit.Clean(target) + `" is disabled — enable it in /mcp first`)
			}
			return call(m, "mcp.restart", map[string]any{"session_id": m.sid(), "name": s.Name}, func(m *Model, r mcpdlg.Server, err error) tea.Cmd {
				if err != nil {
					return user("Error: " + errText(err))
				}
				return user(mcpReconnectText(s.Name, r))
			})
		})
	case (verb == "enable" || verb == "disable") && target != "":
		on := verb == "enable"
		return call(m, "mcp.list", map[string]any{"session_id": m.sid()}, func(m *Model, l mcpdlg.List, err error) tea.Cmd {
			if err != nil {
				return user("Error: " + errText(err))
			}
			return m.mcpToggle(args, l, target, on)
		})
	}
	return m.mcpOpen(args)
}

func mcpFind(l mcpdlg.List, name string) (mcpdlg.Server, bool) {
	for _, s := range l.Servers {
		if s.Name == name {
			return s, true
		}
	}
	return mcpdlg.Server{}, false
}

// onOff is Claude Code's word for a server's state.
func onOff(on bool) string {
	if on {
		return "on"
	}
	return "off"
}

// mcpReconnectText is the outcome of /mcp reconnect <name>.
func mcpReconnectText(name string, r mcpdlg.Server) string {
	n := kit.Clean(name)
	switch r.Status {
	case "connected":
		return "Reconnected to " + n
	case "needs_auth":
		return n + " needs sign-in. Use /mcp to sign in."
	}
	return "Couldn't reconnect to " + n
}

// mcpToggle is /mcp enable|disable <name|all>.
func (m *Model) mcpToggle(args string, l mcpdlg.List, target string, on bool) tea.Cmd {
	user := func(text string) tea.Cmd { return m.record("mcp", args, text, recUser, noticeFallback(text)) }
	var todo []mcpdlg.Server
	for _, s := range l.Servers {
		if target != "all" && s.Name != target {
			continue
		}
		if (s.Enabled && s.Status != "disabled") != on {
			todo = append(todo, s)
		}
	}
	if len(todo) == 0 {
		switch {
		case target == "all":
			return user("All MCP servers are already " + onOff(on))
		default:
			if _, ok := mcpFind(l, target); !ok {
				return user(`MCP server "` + kit.Clean(target) + `" not found`)
			}
			return user(`MCP server "` + kit.Clean(target) + `" is already ` + onOff(on))
		}
	}
	turned := "Turned off"
	if on {
		turned = "Turned on"
	}
	if target != "all" {
		return call(m, "mcp.set_enabled", map[string]any{"session_id": m.sid(), "name": target, "enabled": on}, func(m *Model, _ mcpdlg.Server, err error) tea.Cmd {
			if err != nil {
				return user(errText(err))
			}
			return user(turned + ` MCP server "` + kit.Clean(target) + `"`)
		})
	}
	ok, failed := 0, 0
	var step func(i int) tea.Cmd
	step = func(i int) tea.Cmd {
		if i == len(todo) {
			text := turned + " " + kit.Plural(ok, "MCP server")
			if ok != 1 {
				text = turned + " " + strconv.Itoa(ok) + " MCP servers"
			}
			if failed > 0 {
				text += " (" + strconv.Itoa(failed) + " couldn't be changed · run /mcp to check)"
			}
			return user(text)
		}
		return call(m, "mcp.set_enabled", map[string]any{"session_id": m.sid(), "name": todo[i].Name, "enabled": on}, func(m *Model, _ mcpdlg.Server, err error) tea.Cmd {
			if err != nil {
				failed++
			} else {
				ok++
			}
			return step(i + 1)
		})
	}
	return step(0)
}

// mcpReconnectAll is /mcp reconnect all: every enabled server that is not
// connected (and not waiting for a sign-in or an approval) is restarted.
func (m *Model) mcpReconnectAll(args string, l mcpdlg.List) tea.Cmd {
	user := func(text string) tea.Cmd { return m.record("mcp", args, text, recUser, noticeFallback(text)) }
	var todo []mcpdlg.Server
	for _, s := range l.Servers {
		if s.Enabled && (s.Status == "failed" || s.Status == "connecting") {
			todo = append(todo, s)
		}
	}
	if len(todo) == 0 {
		return user("No MCP servers need reconnecting")
	}
	connected := 0
	var step func(i int) tea.Cmd
	step = func(i int) tea.Cmd {
		if i == len(todo) {
			text := "Reconnected " + strconv.Itoa(connected) + " of " + kit.Plural(len(todo), "MCP server")
			if rest := len(todo) - connected; rest > 0 {
				text += " (" + strconv.Itoa(rest) + " still not connected · run /mcp to check)"
			}
			return user(text)
		}
		return call(m, "mcp.restart", map[string]any{"session_id": m.sid(), "name": todo[i].Name}, func(m *Model, r mcpdlg.Server, err error) tea.Cmd {
			if err == nil && r.Status == "connected" {
				connected++
			}
			return step(i + 1)
		})
	}
	return step(0)
}

// mcpIntent runs an action chosen in the panel. Reconnect closes the
// panel with "Reconnected to x." when the server connects (Claude Code's
// record) and shows the failure in the panel otherwise; Enable and
// Disable go back to the list.
func (m *Model) mcpIntent(msg tea.Msg) tea.Cmd {
	d := m.mcpDialog()
	if d == nil {
		return nil
	}
	fail := func(m *Model, err error) tea.Cmd {
		if d := m.mcpDialog(); d != nil {
			d.Flash(m.o.Term.Glyphs.Cross+" "+errText(err), theme.Error)
		}
		return nil
	}
	base := func(name string) map[string]any { return map[string]any{"session_id": m.sid(), "name": name} }
	switch v := msg.(type) {
	case mcpdlg.Refresh:
		// A sign-in the daemon finished closes the sign-in pane.
		name := feature[mcpAuthState](m, "mcp_auth").name
		return call(m, "mcp.list", map[string]any{"session_id": m.sid()}, func(m *Model, l mcpdlg.List, err error) tea.Cmd {
			d := m.mcpDialog()
			if err != nil || d == nil {
				return nil
			}
			d.Set(l)
			if s, ok := mcpFind(l, name); ok && s.Auth == "authenticated" && m.dlg.Get(mcpAuthID) != nil {
				return dialogs.Close(mcpAuthID, "")
			}
			return nil
		})
	case mcpdlg.Restart:
		d.Flash("Reconnecting "+v.Name+"…", theme.Subtle)
		return call(m, "mcp.restart", base(v.Name), func(m *Model, s mcpdlg.Server, err error) tea.Cmd {
			if err != nil {
				return fail(m, err)
			}
			n := kit.Clean(v.Name)
			switch s.Status {
			case "connected":
				return dialogs.Close(mcpdlg.ID, "Reconnected to "+n+".")
			case "needs_auth":
				return m.mcpReload(n+" requires authentication. Use the 'Authenticate' option.", theme.Warning)
			}
			text := "Couldn't reconnect to " + n + "."
			if e := kit.FirstLine(s.Error); e != "" {
				text = "Couldn't reconnect to " + n + ": " + kit.Clean(e)
			}
			return m.mcpReload(m.o.Term.Glyphs.Cross+" "+text, theme.Error)
		})
	case mcpdlg.Authenticate:
		return m.mcpAuthenticate(v.Name)
	case mcpdlg.ClearAuth:
		d.Flash("Clearing authentication for "+v.Name+"…", theme.Subtle)
		return call(m, "mcp.clear_auth", base(v.Name), func(m *Model, s mcpdlg.Server, err error) tea.Cmd {
			if err != nil {
				return fail(m, err)
			}
			return m.mcpReload("", theme.Text)
		})
	case mcpdlg.SetEnabled:
		p := base(v.Name)
		p["enabled"] = v.Enabled
		if v.Enabled {
			d.Flash("Turning on "+v.Name+"…", theme.Subtle)
		}
		return call(m, "mcp.set_enabled", p, func(m *Model, s mcpdlg.Server, err error) tea.Cmd {
			if err != nil {
				return fail(m, err)
			}
			if d := m.mcpDialog(); d != nil {
				d.ShowList(m.env(), v.Name)
			}
			return m.mcpReload("", theme.Text)
		})
	case mcpdlg.Approve:
		p := base(v.Name)
		p["approved"] = v.Approved
		if v.All {
			p["all"] = true
		}
		return call(m, "mcp.approve", p, func(m *Model, r mcpApproval, err error) tea.Cmd {
			if err != nil {
				return fail(m, err)
			}
			return m.mcpReload("", theme.Text)
		})
	}
	return nil
}

// mcpAuthID is the id of the sign-in pane over the /mcp panel.
const mcpAuthID = "mcp-auth"

// mcpAuthState is the server of the open sign-in pane.
type mcpAuthState struct{ name string }

// mcpAuthenticate starts an OAuth sign-in from the panel: it opens the
// page in the browser and shows Claude Code's "Authenticate with <name>"
// view: "Waiting for you to sign in with your browser…", the URL, and a
// field for the redirect URL when the browser cannot reach the daemon
// (mcp.complete_auth). The daemon finishes a normal sign-in itself;
// mcp.status_changed updates the panel.
func (m *Model) mcpAuthenticate(name string) tea.Cmd {
	p := map[string]any{"session_id": m.sid(), "name": name}
	return call(m, "mcp.authenticate", p, func(m *Model, r mcpAuthStart, err error) tea.Cmd {
		if err != nil {
			if d := m.mcpDialog(); d != nil {
				d.Flash(m.o.Term.Glyphs.Cross+" "+errText(err), theme.Error)
				return nil
			}
			return m.failed("mcp.authenticate", err)
		}
		openURL(r.AuthorizeURL)
		feature[mcpAuthState](m, "mcp_auth").name = name
		env := m.env()
		in := &kit.Input{
			InputID: mcpAuthID,
			Heading: "Authenticate with " + kit.Clean(name),
			Help: []string{"", "  Waiting for you to sign in with your browser…", "",
				"  " + kit.Dim(env, "Browser didn't open? Use the URL below to sign in"), "  " + kit.Clean(r.AuthorizeURL), "",
				"  If the redirect page shows a connection error, paste the URL from your browser's address bar"},
			Hint: "Enter to continue · Esc to go back",
			Stay: true,
		}
		in.Submit = func(v string) tea.Cmd {
			if r.RedirectURI != "" && !strings.HasPrefix(v, r.RedirectURI) {
				in.Err = "That isn't this sign-in's redirect URL — paste the address from the browser page this sign-in opened."
				in.Field = ""
				return nil
			}
			cp := map[string]any{"session_id": m.sid(), "name": name, "callback_url": v}
			return call(m, "mcp.complete_auth", cp, func(m *Model, s mcpdlg.Server, err error) tea.Cmd {
				if err != nil {
					in.Err, in.Field = errText(err), ""
					return nil
				}
				return tea.Batch(dialogs.Close(mcpAuthID, ""), m.mcpReload("", theme.Text))
			})
		}
		return m.Push(in)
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
