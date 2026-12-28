package app

import (
	"context"
	"errors"
	"os"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/ide"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/idepick"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /ide [open] (Claude Code 2.1.337): connect the session to an editor
// (its MCP server "ide", a dynamic server of the session's mcp_config,
// feature mcp_dynamic_config), or open the project in one. Editors are
// found from their lock files (internal/ide). Texts:
//
//   - picker "Connect to an IDE": the valid editors and "None", a ✓ on
//     the current one, the workspace folders when a name repeats; empty:
//     "No available IDEs detected" with the install hint; notes: "Only
//     one sxh session can connect to VS Code at a time", "To connect
//     automatically, use /config or the --ide flag", "Found N other
//     running IDE(s) not open in the current directory." and up to four
//     of them;
//   - Esc: "Kept IDE selection" (system);
//   - choosing one: "Connecting to X…", then "Connected to X.",
//     "Couldn't connect to X." or, after 35 s, "Connection to X timed
//     out.";
//   - None: "Disconnected from X." or "No IDE selected.";
//   - the first connect asks "Connect to your IDE automatically?"; None
//     with auto-connect on asks "Stop connecting to your IDE
//     automatically?";
//   - open: "Open the project in an IDE"; "Opened project in X", "Open the
//     project in X yourself: <path>", "Couldn't open in X. Open it
//     yourself: <path>", "No IDEs with the sxh extension found." and on
//     Esc "Exited without opening IDE" (system).
//
// The extension install (owner decision OWN-037, Claude Code 2.1.337):
// when no editor with the extension answers and sxh is not in an
// editor's terminal, /ide looks for running editors (internal/ide
// RunningEditors). One: it is set up at once; several: the picker "Set
// up sxh in an IDE" (Esc: "No IDE selected.", system). For VS Code's
// family the extension is installed with the editor's command line
// ("Installing the sxh extension in X…", Esc to stop waiting: "Still
// installing the sxh extension in X. /status shows the result when it
// finishes."), then "Installed the sxh extension in X.", "The sxh
// extension is installed in X. Reload the X window (Developer: Reload
// Window), then run /ide again.", "Couldn't install the sxh extension in
// X:\n<error>\nTo install it yourself, see <url>" or, with
// autoInstallIdeExtension off or CLAUDE_CODE_IDE_SKIP_AUTO_INSTALL set,
// "Didn't install the sxh extension in X because <reason>.\nTo install
// it yourself, see <url>". A JetBrains editor gets "Couldn't find the
// sxh plugin running in X. …" with the Marketplace advice. The extension
// is Anthropic's (anthropic.claude-code); sxh speaks its protocol.

// GateMCPDynamic opens the session's dynamic MCP servers.
const GateMCPDynamic daemonlink.Gate = "mcp_dynamic_config"

// ideConnectTimeout is Claude Code's IDE_CONNECTION_TIMEOUT_MS.
const ideConnectTimeout = 35 * time.Second

// ideInstallTimeout bounds the editor's install command.
const ideInstallTimeout = 5 * time.Minute

// The global state keys of the auto-connect question.
var ideDialogShown = prefs.G("hasIdeAutoConnectDialogBeenShown")

// AutoInstallIDE is the global autoInstallIdeExtension (default on).
var AutoInstallIDE = prefs.G("autoInstallIdeExtension")

// Injectable for tests.
var (
	ideDirs       = ide.Dirs
	ideOpen       = ide.Open
	ideInTerminal = ide.InTerminal
	ideRunning    = ide.RunningEditors
	ideInstall    = ide.Install
)

func init() {
	daemonlink.RegisterGate(GateMCPDynamic, nil)
	commands.Register(&commands.Command{
		Name: "ide", ArgHint: "[open]", Description: "Manage IDE integrations and show status",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.runIDE(strings.TrimSpace(args))
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(idepick.Done); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.ideDone(msg.(idepick.Done)) }
		}
		return nil
	})
	RegisterAttachHook(func(m *Model) tea.Cmd { return m.ideAutoConnect() })
	RegisterLiveRows(func(m *Model, w int) []string {
		st := ideStateOf(m)
		if st.connecting == "" {
			return nil
		}
		return []string{"  " + m.th.Render(theme.Subtle, "Connecting to "+st.connecting+"…")}
	})
}

// ideState is the open picker's data.
type ideState struct {
	editors    []ide.Editor // valid ones
	current    *ide.Editor
	chosen     *ide.Editor // waiting for the auto-connect question
	cwd        string
	connecting string
	seq        int
	autoTried  bool
	// running are the editors offered for the extension install;
	// installing names the editor whose install runs ("" = none) and
	// installWaited is set once the user stopped waiting for it.
	running       []ide.Running
	installing    string
	installWaited bool
	// installError is the last failed install's text, /status's IDE row.
	installError string
}

func ideStateOf(m *Model) *ideState { return feature[ideState](m, "ide.state") }

func (m *Model) ideOut(args, text string, system bool) tea.Cmd {
	kind := recUser
	if system {
		kind = recSystem
	}
	return m.record("ide", args, text, kind, toastFallback(text, 6*time.Second))
}

func (m *Model) ideCwd() string {
	if p := m.s.Info().WorkspacePath; p != "" {
		return p
	}
	wd, _ := os.Getwd()
	return wd
}

func (m *Model) runIDE(args string) tea.Cmd {
	cwd := m.ideCwd()
	all := ide.Detect(ideDirs(), cwd)
	var valid, other []ide.Editor
	for _, e := range all {
		if e.Valid {
			valid = append(valid, e)
		} else {
			other = append(other, e)
		}
	}
	st := ideStateOf(m)
	*st = ideState{editors: valid, cwd: cwd, seq: st.seq, installing: st.installing}
	if in, _ := ideInTerminal(); args != "open" && len(all) == 0 && !in {
		if running := ideRunning(); len(running) > 0 {
			return m.ideSetUp(running)
		}
	}
	if args == "open" {
		if len(valid) == 0 {
			return m.ideOut(args, "No IDEs with the sxh extension found.", false)
		}
		items := make([]idepick.Item, len(valid))
		for i, e := range valid {
			items[i] = idepick.Item{Key: strconv.Itoa(e.Port), Label: e.Name}
		}
		m.Push(idepick.New(idepick.Options{Tag: "open", Title: "Open the project in an IDE", Items: items, Esc: "cancel"}))
		return nil
	}
	curURL := ide.ServerURL(m.s.Info().Config["mcp_config"])
	for i := range valid {
		if curURL != "" && valid[i].URL == curURL {
			e := valid[i]
			st.current = &e
		}
	}
	names := map[string]int{}
	vscode := false
	for _, e := range valid {
		names[e.Name]++
		if e.Name == "VS Code" || e.Name == "Visual Studio Code" {
			vscode = true
		}
	}
	start := "None"
	if st.current != nil {
		start = strconv.Itoa(st.current.Port)
	}
	var items []idepick.Item
	if len(valid) > 0 {
		for _, e := range valid {
			it := idepick.Item{Key: strconv.Itoa(e.Port), Label: e.Name, Current: strconv.Itoa(e.Port) == start}
			if names[e.Name] > 1 && len(e.Folders) > 0 {
				it.Desc = ide.FormatFolders(e.Folders, cwd, 100)
			}
			items = append(items, it)
		}
		items = append(items, idepick.Item{Key: "None", Label: "None", Current: start == "None"})
	}
	inTerm, jetbrains := ideInTerminal()
	detail := "Make sure your IDE has the sxh extension or plugin installed and is running."
	if jetbrains {
		detail = "Install the plugin and restart your IDE: https://code.claude.com/docs/en/jetbrains"
	} else if inTerm {
		detail = "Make sure your IDE has the sxh extension installed and is running.\nTo install it yourself, see https://code.claude.com/docs/en/vs-code#install-the-extension"
	}
	var notes []idepick.Note
	if vscode {
		notes = append(notes, idepick.Note{Text: "Only one sxh session can connect to VS Code at a time", Info: true})
	}
	if len(valid) > 0 && !inTerm {
		notes = append(notes, idepick.Note{Text: "To connect automatically, use /config or the --ide flag"})
	}
	if n := len(other); n > 0 {
		unit := "IDE"
		if n != 1 {
			unit = "IDEs"
		}
		notes = append(notes, idepick.Note{Text: "Found " + strconv.Itoa(n) + " other running " + unit + " not open in the current directory."})
		for _, e := range other[:min(n, 4)] {
			notes = append(notes, idepick.Note{Text: e.Name + ": " + ide.FormatFolders(e.Folders, cwd, 100)})
		}
		if n > 4 {
			more := "IDE"
			if n-4 != 1 {
				more = "IDEs"
			}
			notes = append(notes, idepick.Note{Text: "… +" + strconv.Itoa(n-4) + " " + more})
		}
	}
	esc := "close"
	if len(valid) > 0 {
		esc = "cancel"
	}
	m.Push(idepick.New(idepick.Options{
		Tag: "connect", Title: "Connect to an IDE", Items: items, Start: start,
		EmptyMsg: "No available IDEs detected", EmptyDetail: detail, Notes: notes, Esc: esc,
	}))
	return nil
}

func (st *ideState) editor(key string) *ide.Editor {
	for i := range st.editors {
		if strconv.Itoa(st.editors[i].Port) == key {
			e := st.editors[i]
			return &e
		}
	}
	return nil
}

// ideSetUp starts the extension install for the running editors: at
// once for one, after the picker for several.
func (m *Model) ideSetUp(running []ide.Running) tea.Cmd {
	st := ideStateOf(m)
	st.running = running
	if len(running) == 1 {
		return m.ideSetUpIn(running[0])
	}
	items := make([]idepick.Item, len(running))
	for i, e := range running {
		items[i] = idepick.Item{Key: e.Key, Label: e.Name}
	}
	m.Push(idepick.New(idepick.Options{Tag: "setup", Title: "Set up sxh in an IDE", Items: items, Esc: "cancel"}))
	return nil
}

// ideSetUpIn installs the extension in e, or says what to do.
func (m *Model) ideSetUpIn(e ide.Running) tea.Cmd {
	name := e.Name
	if e.JetBrains {
		return m.ideOut("", "Couldn't find the sxh plugin running in "+name+".\nIf it isn't installed, install it from the JetBrains Marketplace.\nThen restart "+
			name+" completely and run /ide again.\nInstallation guide: "+ide.JetBrainsGuideURL, false)
	}
	yourself := "To install it yourself, see " + ide.InstallGuideURL
	if reason := ide.SkipReason(m.prefs.Bool(AutoInstallIDE, true)); reason != "" {
		return m.ideOut("", "Didn't install the sxh extension in "+name+" because "+reason+".\n"+yourself, false)
	}
	st := ideStateOf(m)
	if st.installing != "" {
		return m.ideOut("", "Still installing the sxh extension in "+st.installing+". /status shows the result when it finishes.", true)
	}
	st.installing, st.installWaited = name, false
	m.Push(idepick.New(idepick.Options{Tag: "installing", EmptyMsg: "Installing the sxh extension in " + name + "…", Esc: "stop waiting"}))
	key, parent := e.Key, m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(daemonlink.LongCall(parent), ideInstallTimeout)
		defer cancel()
		res, err := ideInstall(ctx, key)
		return callMsg{then: func(m *Model) tea.Cmd {
			st := ideStateOf(m)
			waited := st.installWaited
			st.installing, st.installWaited = "", false
			text := "Didn't install the sxh extension in " + name + ".\n" + yourself
			st.installError = ""
			switch {
			case err != nil:
				text = "Couldn't install the sxh extension in " + name + ":\n" + err.Error() + "\n" + yourself
				// Claude Code 2.1.358 (live, OWN-122): the notifications
				// row says so, and /status has it in an IDE row.
				st.installError = "Couldn't install the sxh extension in " + name + ": " + err.Error() + "\n" + yourself
				m.toasts.Show("couldn't install IDE extension · /status for details", m.now, 8*time.Second)
			case res.Installed && res.PreviouslyInstalled:
				text = "The sxh extension is installed in " + name + ". Reload the " + name + " window (Developer: Reload Window), then run /ide again."
			case res.Installed:
				text = "Installed the sxh extension in " + name + "."
			}
			out := m.ideOut("", text, false)
			if err == nil && res.Installed && !res.PreviouslyInstalled && !m.prefs.IsSet(prefs.DiffTool) {
				// Claude Code: diffs open in the editor from now on.
				out = tea.Batch(out, m.setPrefsThen(nil, prefs.Change{Pref: prefs.DiffTool, Value: "auto"}))
			}
			if waited {
				return out
			}
			return tea.Batch(dialogs.Close(idepick.ID, ""), out)
		}}
	}
}

func (m *Model) ideDone(d idepick.Done) tea.Cmd {
	st := ideStateOf(m)
	switch d.Tag {
	case "setup":
		if d.Cancelled {
			return m.ideOut("", "No IDE selected.", true)
		}
		for _, e := range st.running {
			if e.Key == d.Key {
				return m.ideSetUpIn(e)
			}
		}
		return nil
	case "installing":
		if st.installing == "" {
			return nil // it ended: the result is being written
		}
		st.installWaited = true
		return m.ideOut("", "Still installing the sxh extension in "+st.installing+". /status shows the result when it finishes.", true)
	case "open":
		if d.Cancelled {
			return m.ideOut("open", "Exited without opening IDE", true)
		}
		return m.ideOpenIn(st.editor(d.Key), st.cwd)
	case "connect":
		if d.Cancelled {
			return m.ideOut("", "Kept IDE selection", true)
		}
		inTerm, _ := ideInTerminal()
		auto := m.prefs.Bool(prefs.AutoConnectIDE, false)
		if d.Key != "None" && !inTerm && !auto && !m.prefs.Bool(ideDialogShown, false) {
			st.chosen = st.editor(d.Key)
			m.Push(idepick.New(idepick.Options{
				Tag: "auto-connect", Title: "Connect to your IDE automatically?",
				Items: []idepick.Item{{Key: "yes", Label: "Yes, connect at startup"}, {Key: "no", Label: "No, connect with /ide"}},
				Esc:   "cancel",
			}))
			return nil
		}
		if d.Key == "None" && !inTerm && auto {
			m.Push(idepick.New(idepick.Options{
				Tag: "stop-auto", Title: "Stop connecting to your IDE automatically?",
				Items: []idepick.Item{{Key: "yes", Label: "Yes, stop connecting"}, {Key: "no", Label: "No, keep connecting"}},
				Body:  "You can also change this in /config", Esc: "cancel",
			}))
			return nil
		}
		return m.ideSelect(st.editor(d.Key))
	case "auto-connect":
		if d.Cancelled {
			return m.ideOut("", "Kept IDE selection", true)
		}
		chosen := st.chosen
		return m.setPrefsThen(func(m *Model, _ error) tea.Cmd { return m.ideSelect(chosen) },
			prefs.Change{Pref: prefs.AutoConnectIDE, Value: d.Key == "yes"},
			prefs.Change{Pref: ideDialogShown, Value: true})
	case "stop-auto":
		if d.Key == "yes" {
			return m.setPrefsThen(func(m *Model, _ error) tea.Cmd { return m.ideSelect(nil) },
				prefs.Change{Pref: prefs.AutoConnectIDE, Value: false})
		}
		return m.ideSelect(nil)
	}
	return nil
}

// ideSelect connects to e, or disconnects (nil).
func (m *Model) ideSelect(e *ide.Editor) tea.Cmd {
	st := ideStateOf(m)
	if !m.gate(string(GateMCPDynamic)) {
		return m.ideOut("", "Couldn't connect to the IDE.", false)
	}
	cur := st.current
	var srv map[string]any
	if e != nil {
		srv = e.Server()
	}
	doc, err := ide.WithServer(m.s.Info().Config["mcp_config"], srv)
	if err != nil {
		return m.ideOut("", "Couldn't connect to the IDE.", false)
	}
	link, sid := m.o.Link, m.sid()
	if e == nil {
		return func() tea.Msg {
			_, err := link.Configure(m.ctx, sid, map[string]any{"mcp_config": doc})
			return callMsg{then: func(m *Model) tea.Cmd {
				if err != nil {
					return m.ideOut("", "Couldn't connect to the IDE.", false)
				}
				if cur != nil {
					return m.ideOut("", "Disconnected from "+cur.Name+".", false)
				}
				return m.ideOut("", "No IDE selected.", false)
			}}
		}
	}
	st.seq++
	seq := st.seq
	st.connecting = e.Name
	name := e.Name
	parent := m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(daemonlink.LongCall(parent), ideConnectTimeout)
		defer cancel()
		text := "Couldn't connect to " + name + "."
		if _, err := link.Configure(ctx, sid, map[string]any{"mcp_config": doc}); err == nil {
			var info struct {
				Status string `json:"status"`
			}
			err := link.Call(ctx, "mcp.restart", map[string]any{"session_id": sid, "name": ide.ServerName}, &info)
			switch {
			case errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded):
				text = "Connection to " + name + " timed out."
			case err == nil && info.Status == "connected":
				text = "Connected to " + name + "."
			}
		}
		return callMsg{then: func(m *Model) tea.Cmd {
			st := ideStateOf(m)
			if st.seq != seq {
				return nil
			}
			st.connecting = ""
			return m.ideOut("", text, false)
		}}
	}
}

func (m *Model) ideOpenIn(e *ide.Editor, dir string) tea.Cmd {
	if e == nil {
		return m.ideOut("open", "No IDE selected.", false)
	}
	name := e.Name
	if ide.OpenCommand(name) == "" {
		return m.ideOut("open", "Open the project in "+name+" yourself: "+dir, false)
	}
	return func() tea.Msg {
		ok := ideOpen(name, dir)
		return callMsg{then: func(m *Model) tea.Cmd {
			if ok {
				return m.ideOut("open", "Opened project in "+name, false)
			}
			return m.ideOut("open", "Couldn't open in "+name+". Open it yourself: "+dir, false)
		}}
	}
}

// ideAutoConnect: with the global autoConnectIde on, the first attach
// connects to the editor when exactly one valid editor runs and the
// session has none (Claude Code's startup connection; quiet, as there).
// CLAUDE_CODE_AUTO_CONNECT_IDE=false turns it off.
func (m *Model) ideAutoConnect() tea.Cmd {
	st := ideStateOf(m)
	if st.autoTried || m.sid() == "" {
		return nil
	}
	st.autoTried = true
	if v := envx.Get("CLAUDE_CODE_AUTO_CONNECT_IDE"); v == "false" || v == "0" || v == "no" || v == "off" {
		return nil
	}
	if !m.prefs.Bool(prefs.AutoConnectIDE, false) || !m.gate(string(GateMCPDynamic)) {
		return nil
	}
	cfg := m.s.Info().Config["mcp_config"]
	if ide.ServerURL(cfg) != "" {
		return nil
	}
	var valid []ide.Editor
	for _, e := range ide.Detect(ideDirs(), m.ideCwd()) {
		if e.Valid {
			valid = append(valid, e)
		}
	}
	if len(valid) != 1 {
		return nil
	}
	doc, err := ide.WithServer(cfg, valid[0].Server())
	if err != nil {
		return nil
	}
	link, sid, parent := m.o.Link, m.sid(), m.ctx
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(daemonlink.LongCall(parent), ideConnectTimeout)
		defer cancel()
		if _, err := link.Configure(ctx, sid, map[string]any{"mcp_config": doc}); err == nil {
			_ = link.Call(ctx, "mcp.restart", map[string]any{"session_id": sid, "name": ide.ServerName}, nil)
		}
		return nil
	}
}
