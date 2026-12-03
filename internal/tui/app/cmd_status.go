package app

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/usageview"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// /status (CMD-05, CMD-51): Claude Code's Status tab — version, session
// name and id, cwd, additional directories, provider, model, permission
// mode, setting sources, MCP servers, instruction and memory files, the
// features this daemon lacks in words — then sxh's daemon rows (daemon
// connection and socket, attachment role). Usage is the Usage tab. It
// opens while a turn runs.

func init() {
	commands.Register(&commands.Command{
		Name:        "status",
		Description: "Show version, session, model, settings and daemon status",
		Run: func(h commands.Host, _ string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return h.Push(dialogs.NewInfo("status", "Status", h.StatusLines()))
			}
			return m.openStatus()
		},
	})
}

// statusExtra are the facts fetched for /status.
type statusExtra struct {
	roots   []string // additional working directories (workspace.roots)
	sources []string // loaded settings files, Claude Code's names (settings.get)
	profile string   // an active profile whose file is missing (settings.get; CFG-15)
	mcp     *mcpCount
	instr   []usageview.InstructionFile
	mem     []usageview.MemoryEntry
	hasIns  bool
	hasMem  bool
	baseURL string // the session provider's endpoint (model.list providers[].base_url)
}

type mcpCount struct {
	total, connected, failed, pending, disabled int
}

func (m *Model) openStatus() tea.Cmd {
	x := &statusExtra{}
	show := func(m *Model) tea.Cmd {
		m.s.SetExt(extStatusExtra, x)
		return m.OpenConfig("Status")
	}
	afterFiles := func(m *Model) tea.Cmd {
		if !m.o.Caps.Gate(daemonlink.GateMCP) {
			return show(m)
		}
		return call(m, "mcp.list", map[string]any{"session_id": m.sid()}, func(m *Model, r struct {
			Servers []struct {
				Status  string `json:"status"`
				Enabled bool   `json:"enabled"`
			} `json:"servers"`
		}, err error) tea.Cmd {
			if err == nil {
				c := &mcpCount{total: len(r.Servers)}
				for _, s := range r.Servers {
					switch s.Status {
					case "connected":
						c.connected++
					case "failed":
						c.failed++
					case "pending_approval":
						c.pending++
					case "disabled":
						c.disabled++
					}
				}
				x.mcp = c
			}
			return show(m)
		})
	}
	afterSettings := func(m *Model) tea.Cmd {
		d := &contextData{}
		return m.contextFiles(d, func(m *Model) tea.Cmd {
			x.instr, x.mem = d.instr, d.mem
			x.hasIns, x.hasMem = d.instr != nil, d.mem != nil
			return afterFiles(m)
		})
	}
	afterRoots := func(m *Model) tea.Cmd {
		if !m.o.Caps.Gate(daemonlink.GateSettings) {
			return afterSettings(m)
		}
		return call(m, "settings.get", map[string]any{"session_id": m.sid()}, func(m *Model, r statusSettings, err error) tea.Cmd {
			if err == nil {
				x.sources = settingSources(r.Scopes)
				x.profile = r.missingProfile()
			}
			return afterSettings(m)
		})
	}
	roots := func(m *Model) tea.Cmd {
		if !m.o.Caps.Gate(daemonlink.GateRoots) {
			return afterRoots(m)
		}
		return m.statusRoots(x, afterRoots)
	}
	if !m.o.Caps.Gate(daemonlink.GateModelSwitch) {
		return roots(m)
	}
	return call(m, "model.list", map[string]any{"session_id": m.sid()}, func(m *Model, l modelList, err error) tea.Cmd {
		if err == nil {
			provider, _ := state.EffectiveModel(m.s)
			for _, p := range l.Providers {
				if p.Name == provider {
					x.baseURL = p.BaseURL
				}
			}
		}
		return roots(m)
	})
}

func (m *Model) statusRoots(x *statusExtra, next func(m *Model) tea.Cmd) tea.Cmd {
	afterRoots := next
	return call(m, "workspace.roots", map[string]any{"session_id": m.sid()}, func(m *Model, r workspaceRoots, err error) tea.Cmd {
		if err == nil {
			for _, p := range r.Roots {
				x.roots = append(x.roots, m.showPath(p))
			}
		}
		return afterRoots(m)
	})
}

// statusReport is the Status tab: statusRows with the fetched facts.
func (m *Model) statusReport(x *statusExtra) [][2]string { return m.statusRows(x) }

// settingSourceNames are Claude Code's names of the settings scopes, in
// its order; sxh's profile scope sits below the flag scope.
var settingSourceNames = []struct{ scope, name string }{
	{"user", "User settings"},
	{"project", "Project settings"},
	{"local", "Project local settings"},
	{"profile", "Profile"},
	{"flag", "Command line arguments"},
	{"managed", "Managed settings"},
}

// settingSources names the settings files sxh-daemon loaded (they exist and
// are read; the project ones only in a trusted workspace; a session's
// --setting-sources can leave out user, project and local). The active
// profile is named: "Profile review (user)".
func settingSources(scopes []settingsScope) []string {
	var out []string
	for _, n := range settingSourceNames {
		for _, s := range scopes {
			if s.Scope == n.scope && s.Exists && s.Loaded {
				name := n.name
				if s.Scope == "profile" && s.Profile != "" {
					name += " " + kit.Clean(s.Profile)
					if s.ProfileScope != "" {
						name += " (" + s.ProfileScope + ")"
					}
				}
				out = append(out, name)
				break
			}
		}
	}
	return out
}

func statusExtraRows(x *statusExtra) [][2]string {
	var rows [][2]string
	if x.mcp != nil {
		c := x.mcp
		v := fmt.Sprintf("%d server(s)", c.total)
		var parts []string
		if c.connected > 0 {
			parts = append(parts, fmt.Sprintf("%d connected", c.connected))
		}
		if c.failed > 0 {
			parts = append(parts, fmt.Sprintf("%d failed", c.failed))
		}
		if c.pending > 0 {
			parts = append(parts, fmt.Sprintf("%d awaiting approval", c.pending))
		}
		if c.disabled > 0 {
			parts = append(parts, fmt.Sprintf("%d disabled", c.disabled))
		}
		if len(parts) > 0 {
			v += " · " + strings.Join(parts, " · ")
		}
		rows = append(rows, [2]string{"MCP servers", v + " · /mcp"})
	}
	if x.hasIns {
		loaded := 0
		for _, f := range x.instr {
			if f.Loaded {
				loaded++
			}
		}
		rows = append(rows, [2]string{"Instruction files", fmt.Sprintf("%d loaded of %d", loaded, len(x.instr))})
	}
	if x.hasMem {
		rows = append(rows, [2]string{"Memory files", fmt.Sprintf("%d · /memory", len(x.mem))})
	}
	return rows
}
