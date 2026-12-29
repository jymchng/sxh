package app

import (
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/ide"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	cfgdlg "github.com/sxh-io/sxh/internal/tui/dialogs/config"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/dialogs/usageview"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// /status (CMD-05, CMD-51): the Settings dialog on Claude Code 2.1.337's
// Status tab — version, session name, id and kind, cwd, the base URL,
// model, MCP servers, setting sources, auto mode server — then Claude
// Code's "System diagnostics" (instruction files too large, a missing
// profile). It opens while a turn runs; closing it keeps nothing (Claude
// Code's "Settings dialog dismissed" is dropped in fullscreen).

func init() {
	commands.Register(&commands.Command{
		Name:        "status",
		Description: "Show version, account, model, MCP servers, and setup warnings",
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
	// sourcesRead: settings.get answered, so an empty sources is "none".
	sourcesRead bool
	profile     string // an active profile whose file is missing (settings.get; CFG-15)
	// invalidEntries: the settings files with an entry that was skipped
	// (settings.get validation_errors of severity warning).
	invalidEntries []string
	mcp            *mcpCount
	instr          []usageview.InstructionFile
	mem            []usageview.MemoryEntry
	hasIns         bool
	hasMem         bool
	// memOver is the load limit the auto memory's index is over (memory.list
	// index_over; memoryOver).
	memOver string
	// baseURL is the session provider's endpoint (model.list), baseLabel
	// its row name.
	baseURL, baseLabel string
	// contextWindow is the session model's window (instruction limits).
	contextWindow int64
	// provider is the session's provider; keys its credential rows
	// (runtime.keys): Claude Code's "Auth token" and "API key".
	provider string
	keys     [][2]string
	// rulesOnly: only managed settings add permission rules
	// (allowManagedPermissionRulesOnly); ignored lists the "/name
	// (source)" of the commands and skills whose allowed-tools the
	// session did not apply (commands.list permission_rules).
	rulesOnly bool
	ignored   []string
	// model is the Model row (statusModelRow; "" = the model's label).
	model string
}

// statusModelRow is Claude Code's Model row of /status (2.1.358, live,
// OWN-122): "Default (claude-opus-5-6)" without a model setting,
// "sonnet (claude-sonnet-5-6)" and "opus[1m] (claude-opus-5-6)" for a
// setting that stands for another id, and the id alone otherwise
// ("claude-sonnet-4-6", "nonsense").
func statusModelRow(l modelList, configured bool) string {
	if l.Session == nil || l.Session.Model == "" {
		return ""
	}
	id := l.Session.Model
	switch {
	case l.Session.Configured != "" && l.Session.Configured != id:
		return l.Session.Configured + " (" + id + ")"
	case !configured && id == l.Default.Model && (l.Session.Provider == l.Default.Provider || l.Default.Provider == ""):
		return "Default (" + id + ")"
	}
	return id
}

// FeatureManagedRulesStatus: commands.list answers permission_rules.
const featureManagedRulesStatus = "managed_rules_status"

// permissionRulesRow is Claude Code 2.1.337's Status row "Permission
// rules" (wLl, after the setting sources): "Managed settings only
// (allowManagedPermissionRulesOnly)" and, once a command or skill lost
// its allowed-tools, "allowed-tools ignored this session: /a (project),
// /b (user)".
func permissionRulesRow(x *statusExtra) [][2]string {
	if !x.rulesOnly {
		return nil
	}
	v := []string{"Managed settings only (allowManagedPermissionRulesOnly)"}
	if len(x.ignored) > 0 {
		names := make([]string, len(x.ignored))
		for i, n := range x.ignored {
			names[i] = kit.Clean(n)
		}
		v = append(v, "allowed-tools ignored this session: "+strings.Join(names, ", "))
	}
	return [][2]string{{"Permission rules", strings.Join(v, ", ")}}
}

type mcpCount struct {
	total, connected, needsAuth, failed, pending, disabled int
}

func (m *Model) openStatus() tea.Cmd { return m.openSettings("status", "Status") }

// openSettings fetches the Status facts and opens the Settings dialog on
// tab, opened by /command (its changes are kept when it closes).
func (m *Model) openSettings(command, tab string) tea.Cmd {
	x := &statusExtra{}
	show := func(m *Model) tea.Cmd {
		m.s.SetExt(extStatusExtra, x)
		m.openedBy(cfgdlg.ID, command, "")
		return m.OpenConfig(tab)
	}
	afterFiles := func(m *Model) tea.Cmd {
		if !m.o.Caps.Gate(daemonlink.GateMCP) {
			return show(m)
		}
		return call(m, "mcp.list", map[string]any{"session_id": m.sid()}, func(m *Model, r struct {
			Servers []struct {
				Name    string `json:"name"`
				Status  string `json:"status"`
				Enabled bool   `json:"enabled"`
			} `json:"servers"`
		}, err error) tea.Cmd {
			if err == nil {
				c := &mcpCount{}
				for _, s := range r.Servers {
					// Claude Code's counts leave out the connected
					// editor's server (2.1.337 `yLl`:
					// `n.name!=="ide"`); the IDE row tells of it.
					if s.Name == ide.ServerName {
						continue
					}
					c.total++
					switch s.Status {
					case "connected":
						c.connected++
					case "failed":
						c.failed++
					case "needs_auth", "auth_required", "needs-auth":
						c.needsAuth++
					case "pending_approval", "pending", "connecting":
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
	afterRules := afterFiles
	afterFiles = func(m *Model) tea.Cmd {
		if !m.o.Caps.Features[featureManagedRulesStatus] {
			return afterRules(m)
		}
		return call(m, "commands.list", map[string]any{"session_id": m.sid()}, func(m *Model, r struct {
			PermissionRules *struct {
				ManagedOnly bool     `json:"managed_only"`
				Ignored     []string `json:"allowed_tools_ignored"`
			} `json:"permission_rules"`
		}, err error) tea.Cmd {
			if err == nil && r.PermissionRules != nil {
				x.rulesOnly, x.ignored = r.PermissionRules.ManagedOnly, r.PermissionRules.Ignored
			}
			return afterRules(m)
		})
	}
	afterKeys := afterFiles
	afterFiles = func(m *Model) tea.Cmd {
		if x.provider == "" || !m.o.Caps.HasMethod("runtime.keys") || !m.o.Role.CanSubmit() {
			return afterKeys(m)
		}
		// session_id: the session's own sources (its settings env, the
		// keys of the shell that started it); older daemons ignore it.
		return call(m, "runtime.keys", map[string]any{"session_id": m.sid()}, func(m *Model, st daemonlink.KeyStatus, err error) tea.Cmd {
			if err == nil {
				x.keys = keyRows(st, x.provider)
			}
			return afterKeys(m)
		})
	}
	afterModels := afterFiles
	afterFiles = func(m *Model) tea.Cmd {
		if !m.gate(string(daemonlink.GateModelSwitch)) {
			return afterModels(m)
		}
		return m.loadModels(func(m *Model, l modelList) tea.Cmd {
			p, mod := state.EffectiveModel(m.s)
			if l.Session != nil && l.Session.Provider != "" {
				p = l.Session.Provider
			}
			x.provider = p
			x.model = statusModelRow(l, m.s.Info().Config["model"] != "" || m.prefs.String(prefs.Model) != "")
			for _, pr := range l.Providers {
				if pr.Name == p {
					x.baseURL, x.baseLabel = baseURLRow(pr.Name, pr.Kind, pr.BaseURL)
				}
			}
			if info, ok := state.FindModel(l.Models, p, mod); ok {
				x.contextWindow = info.ContextWindow
			}
			return afterModels(m)
		})
	}
	afterSettings := func(m *Model) tea.Cmd {
		d := &contextData{}
		return m.contextFiles(d, func(m *Model) tea.Cmd {
			x.instr, x.mem, x.memOver = d.instr, d.mem, d.memOver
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
				x.sources, x.sourcesRead = settingSources(r.Scopes), true
				x.profile = r.missingProfile()
				x.invalidEntries = r.skippedEntryFiles()
			}
			return afterSettings(m)
		})
	}
	if !m.o.Caps.Gate(daemonlink.GateRoots) {
		return afterRoots(m)
	}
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

// baseURLRow is Claude Code's "Anthropic base URL" row (shown when
// ANTHROPIC_BASE_URL is set): sxh shows the endpoint of the session's
// provider when it is not the vendor default, named after the provider
// ("Anthropic base URL" for an Anthropic provider, "OpenAI base URL"...).
func baseURLRow(name, kind, url string) (string, string) {
	switch strings.TrimSuffix(url, "/") {
	case "", "https://api.anthropic.com", "https://api.anthropic.com/v1", "https://api.openai.com/v1":
		return "", ""
	}
	label := kind
	if label == "" {
		label = name
	}
	switch strings.ToLower(label) {
	case "anthropic":
		label = "Anthropic"
	case "openai", "openai_compatible", "openai-compatible":
		label = "OpenAI"
	}
	return url, label + " base URL"
}

// statusExtraRows is Claude Code's MCP servers row: "N connected, N
// need auth, N pending, N disabled, N failed · /mcp".
func statusExtraRows(x *statusExtra) [][2]string {
	if x.mcp == nil || x.mcp.total == 0 {
		return nil
	}
	c := x.mcp
	var parts []string
	for _, p := range []struct {
		n    int
		word string
	}{{c.connected, "connected"}, {c.needsAuth, "need auth"}, {c.pending, "pending"}, {c.disabled, "disabled"}, {c.failed, "failed"}} {
		if p.n > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", p.n, p.word))
		}
	}
	return [][2]string{{"MCP servers", strings.Join(parts, ", ") + " · /mcp"}}
}

// Claude Code's instruction file limits (Ajt, qKr): a file is large past
// max(40000, 5% of the context window in characters); all of them past
// max(120000, that).
const (
	instructionFileMin  = 40000
	instructionTotalMin = 120000
)

// statusDiagnostics are Claude Code's "System diagnostics" warnings; a
// line after the finding says what to do about it.
func statusDiagnostics(x *statusExtra, home string) []string {
	var out []string
	limit := int64(instructionFileMin)
	if x.contextWindow > 0 {
		limit = max(limit, x.contextWindow*4*5/100)
	}
	total := max(int64(instructionTotalMin), limit)
	var sum int64
	n := 0
	for _, f := range x.instr {
		if !f.Loaded {
			continue
		}
		n++
		if f.Bytes <= limit {
			sum += f.Bytes
		}
	}
	if sum > total {
		out = append(out, fmt.Sprintf("Instruction files will impact performance: %d files, %s chars in total > %s", n, commas(sum), commas(total)))
	}
	for _, f := range x.instr {
		if f.Loaded && f.Bytes > limit {
			out = append(out, fmt.Sprintf("Large %s will impact performance (%s chars > %s)", term.HomeRel(f.Path, home), commas(f.Bytes), commas(limit)))
		}
	}
	if len(x.invalidEntries) > 0 {
		// Claude Code 2.1.358 (live, /status with a malformed rule in
		// the user and the project file): "⚠ Found invalid entries in:
		// <file>, <file>." with the files' full paths.
		out = append(out, "Found invalid entries in: "+strings.Join(x.invalidEntries, ", ")+".")
	}
	if x.profile != "" {
		out = append(out, "Profile "+x.profile)
	}
	if l := memoryLimit(x.memOver); l != "" {
		out = append(out, "Auto-memory\u2019s MEMORY.md is over "+l+", so the end won\u2019t load\nAsk sxh to move detail to topic files")
	}
	return out
}

// commas writes n with thousands separators (Claude Code's Hf).
func commas(n int64) string {
	s := fmt.Sprint(n)
	neg := strings.HasPrefix(s, "-")
	s = strings.TrimPrefix(s, "-")
	var b strings.Builder
	for i, r := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	if neg {
		return "-" + b.String()
	}
	return b.String()
}

// keyRows are Claude Code 2.1.341's credential rows of the Status tab
// ("Auth token:  none", "API key:  ANTHROPIC_API_KEY") for the session's
// provider, from runtime.keys: names of variables or helpers, never a
// value. A key variable that another credential overrides reads
// "<name> · not in use", as Claude Code writes it.
func keyRows(st daemonlink.KeyStatus, provider string) [][2]string {
	for _, p := range st.Providers {
		if p.Name != provider {
			continue
		}
		auth, key := "none", "none"
		switch p.Source {
		case "headers":
			auth = "custom headers"
			for _, v := range st.Variables {
				if (v.Role == "header" || v.Role == "custom_headers") && v.Set && slices.Contains(v.Providers, provider) {
					auth = v.Name
					break
				}
			}
			if p.EnvSet && p.Env != "" {
				key = p.Env + " · not in use"
			}
		case "env":
			key = p.Env
		case "helper":
			key = "apiKeyHelper"
		case "stored":
			key = "stored (sxh auth set)"
		}
		return [][2]string{{"Auth token", auth}, {"API key", key}}
	}
	return nil
}
