package app

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	skillsdlg "github.com/sxh-io/sxh/internal/tui/dialogs/skills"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /skills and /reload-skills (CMD-37, EXT-05; the listing of EXT-07).
// Data: skills.list, commands.list and extensions.reload (BE-D2). Usage
// comes only from the skill.loaded events this client saw.

// reloadResult is the extensions.reload result.
type reloadResult struct {
	kit.State
	Counts struct {
		Commands     int `json:"commands"`
		Skills       int `json:"skills"`
		Hooks        int `json:"hooks"`
		MCPServers   int `json:"mcp_servers"`
		Plugins      int `json:"plugins"`
		Agents       int `json:"agents"`
		OutputStyles int `json:"output_styles"`
		Themes       int `json:"themes"`
		Problems     int `json:"problems"`
		// The enabled plugins' components (reload_plugin_counts).
		PluginSkills     int `json:"plugin_skills"`
		PluginHooks      int `json:"plugin_hooks"`
		PluginMCPServers int `json:"plugin_mcp_servers"`
		PluginLSPServers int `json:"plugin_lsp_servers"`
		PluginErrors     int `json:"plugin_errors"`
	} `json:"counts"`
}

// gateReloadPluginCounts: extensions.reload counts the plugins'
// components.
const gateReloadPluginCounts = "reload_plugin_counts"

func init() {
	commands.Register(&commands.Command{
		Name:        "skills",
		Description: "List available skills",
		Gate:        string(daemonlink.GateSkills),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.loadSkills(func(m *Model, data skillsdlg.Data, err error) tea.Cmd {
				if err != nil {
					return m.record("skills", args, "Couldn't list skills: "+errText(err), recSystem, func(m *Model) tea.Cmd { return m.failed("skills.list", err) })
				}
				m.openedBy(skillsdlg.ID, "skills", args)
				d := skillsdlg.New(data)
				d.Baseline(m.s.Ext(kit.ExtRevKey))
				return m.Push(d)
			})
		},
	})
	// Claude Code 2.1.336 keeps "No changes" as a system record when
	// /skills closes untouched; sxh's /skills only lists, so it always is.
	recordOnClose(skillsdlg.ID, func(*Model, *dialogOpener, string) (string, recOpts, bool) {
		return "No changes", recSystem, true
	})
	commands.Register(&commands.Command{
		Name:        "reload-skills",
		Description: "Pick up skills added or changed on disk during this session",
		Gate:        string(daemonlink.GateReload),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.reloadSkills(args)
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(skillsdlg.Refresh); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			return m.loadSkills(func(m *Model, data skillsdlg.Data, err error) tea.Cmd {
				d, ok := m.dlg.Get(skillsdlg.ID).(*skillsdlg.Dialog)
				if !ok {
					return nil
				}
				if err != nil {
					d.Flash("skills.list failed: "+err.Error(), theme.Error)
					return nil
				}
				d.Set(data)
				return nil
			})
		}
	})
	state.Register("skill.loaded", func(s *state.Session, e state.Event) state.Change {
		var p struct {
			Name string `json:"name"`
		}
		if e.Decode(&p) != nil || p.Name == "" {
			return state.Change{}
		}
		old, _ := s.Ext(skillsdlg.UsesKey).(map[string]int)
		uses := make(map[string]int, len(old)+1)
		for k, v := range old {
			uses[k] = v
		}
		uses[p.Name]++
		s.SetExt(skillsdlg.UsesKey, uses)
		return state.Change{Session: true}
	})
	// Another session (or a fresh snapshot) starts counting again.
	state.RegisterLoadHook(func(s *state.Session, _ state.Snapshot) { s.SetExt(skillsdlg.UsesKey, map[string]int(nil)) })
}

// loadSkills reads skills.list and, when sxh-daemon serves it, commands.list.
// A failing commands.list does not hide the skills: the Commands tab says
// what went wrong.
func (m *Model) loadSkills(done func(m *Model, data skillsdlg.Data, err error) tea.Cmd) tea.Cmd {
	p := map[string]any{"session_id": m.sid()}
	return call(m, "skills.list", p, func(m *Model, sl skillsdlg.SkillList, err error) tea.Cmd {
		if err != nil {
			return done(m, skillsdlg.Data{}, err)
		}
		data := skillsdlg.Data{Skills: sl}
		if !m.gate(string(daemonlink.GateCommands)) {
			data.CommandsNote = "Listing custom commands needs daemon support (commands)."
			return done(m, data, nil)
		}
		return call(m, "commands.list", p, func(m *Model, cl skillsdlg.CommandList, err error) tea.Cmd {
			if err != nil {
				data.CommandsNote = "commands.list failed: " + err.Error()
			} else {
				data.Commands = &cl
			}
			return done(m, data, nil)
		})
	})
}

// skillNames are the names of the session's skills and custom commands
// (Claude Code's skill list: prompt commands from disk, not MCP prompts).
func skillNames(d skillsdlg.Data) map[string]bool {
	out := map[string]bool{}
	for _, s := range d.Skills.Skills {
		out[s.Name] = true
	}
	if d.Commands != nil {
		for _, c := range d.Commands.Commands {
			if c.Kind != "mcp_prompt" {
				out[c.Name] = true
			}
		}
	}
	return out
}

// reloadSkills is /reload-skills: the skills before, extensions.reload,
// the skills after, and Claude Code's sentence as a user record:
// "Reloaded skills: N skills available (A added, B removed)." or "(none
// added or removed)", with "; custom skills are disabled in safe mode"
// when extensions are off (--bare).
func (m *Model) reloadSkills(args string) tea.Cmd {
	fail := func(m *Model, what string, err error) tea.Cmd {
		return m.recordFailed("reload-skills", args, what, err)
	}
	return m.loadSkills(func(m *Model, before skillsdlg.Data, err error) tea.Cmd {
		if err != nil {
			return fail(m, "skills.list", err)
		}
		return call(m, "extensions.reload", map[string]any{"session_id": m.sid()}, func(m *Model, r reloadResult, err error) tea.Cmd {
			if err != nil {
				return fail(m, "extensions.reload", err)
			}
			return m.loadSkills(func(m *Model, after skillsdlg.Data, err error) tea.Cmd {
				if err != nil {
					return fail(m, "skills.list", err)
				}
				text := reloadSkillsText(skillNames(before), skillNames(after), r.Off)
				return m.record("reload-skills", args, text, recUser, noticeFallback(text))
			})
		})
	})
}

// reloadSkillsText is Claude Code's /reload-skills sentence.
func reloadSkillsText(before, after map[string]bool, safe bool) string {
	added, removed := 0, 0
	for n := range after {
		if !before[n] {
			added++
		}
	}
	for n := range before {
		if !after[n] {
			removed++
		}
	}
	var parts []string
	if added > 0 {
		parts = append(parts, strconv.Itoa(added)+" added")
	}
	if removed > 0 {
		parts = append(parts, strconv.Itoa(removed)+" removed")
	}
	change := strings.Join(parts, ", ")
	if change == "" {
		change = "none added or removed"
	}
	if safe {
		change += "; custom skills are disabled in safe mode"
	}
	return "Reloaded skills: " + kit.Plural(len(after), "skill") + " available (" + change + ")."
}

// reloadPlugins is /reload-plugins: extensions.reload, then Claude
// Code's line as a user record: "Reloaded: N plugins · N skills · N
// agents · N hooks · N plugin MCP servers · N plugin LSP servers", and
// "N errors during load. Run /plugin for details." when plugins failed to
// load. sxh-daemon applies plugin MCP server changes at once, so the
// --force prompt-cache gate never triggers (--force is accepted).
func (m *Model) reloadPlugins(args string) tea.Cmd {
	return call(m, "extensions.reload", map[string]any{"session_id": m.sid()}, func(m *Model, r reloadResult, err error) tea.Cmd {
		if err != nil {
			return m.recordFailed("reload-plugins", args, "extensions.reload", err)
		}
		text := reloadPluginsText(r, m.gate(gateReloadPluginCounts))
		return m.record("reload-plugins", args, text, recUser, noticeFallback(text))
	})
}

// reloadPluginsText words the counts; without reload_plugin_counts the
// session's totals stand in for the plugins' components.
func reloadPluginsText(r reloadResult, pluginCounts bool) string {
	c := r.Counts
	skills, hooks, mcpServers, lsp, errs := c.PluginSkills, c.PluginHooks, c.PluginMCPServers, c.PluginLSPServers, c.PluginErrors
	if !pluginCounts {
		skills, hooks, mcpServers, lsp, errs = c.Skills+c.Commands, c.Hooks, c.MCPServers, 0, c.Problems
	}
	text := "Reloaded: " + strings.Join([]string{
		kit.Plural(c.Plugins, "plugin"), kit.Plural(skills, "skill"), kit.Plural(c.Agents, "agent"),
		kit.Plural(hooks, "hook"), kit.Plural(mcpServers, "plugin MCP server"), kit.Plural(lsp, "plugin LSP server"),
	}, " · ")
	if errs > 0 {
		text += "\n" + kit.Plural(errs, "error") + " during load. Run /plugin for details."
	}
	return text
}
