package app

import (
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/tui/state"
	"sort"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	skillsdlg "github.com/sxh-io/sxh/internal/tui/dialogs/skills"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// /skills and /reload-skills (CMD-37, EXT-05; the listing of EXT-07).
// Data: skills.list, commands.list and extensions.reload (BE-D2); the
// skills' states are the local settings' skillOverrides (settings.update).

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
	// Held and Warning: the reload left a change of the plugin MCP
	// servers pending (the prompt-cache gate, reload_cache_gate).
	Held    bool   `json:"held"`
	Warning string `json:"warning"`
}

// gateReloadPluginCounts: extensions.reload counts the plugins'
// components.
const gateReloadPluginCounts = "reload_plugin_counts"

// The events of the rows under the prompt, and the daemon feature that
// makes them durable (replayed on attach).
const (
	eventSkillsAnnounced = "skills.announced"
	eventAgentsAnnounced = "agents.announced"
	featureAnnouncedRows = "announced_rows"
)

// announcedRow puts "⎿  N skills available" (or agent types) in the
// conversation right under its turn's prompt, before the answer, as
// Claude Code draws it, whenever the event arrives (live, late, or read
// back on attach). Items sort by their conversation seq, not by event
// sequence: the row takes the seq of the turn's prompt and, the sort
// being stable, lands after it (agent types before skills, in the
// daemon's order).
func announcedRow(s *state.Session, e state.Event) state.Change {
	noun := map[string]string{eventSkillsAnnounced: "skill", eventAgentsAnnounced: "agent type"}[e.Type]
	var p struct {
		Count  int    `json:"count"`
		TurnID string `json:"turn_id"`
	}
	if noun == "" || e.Decode(&p) != nil || p.Count <= 0 {
		return state.Change{}
	}
	if p.Count != 1 {
		noun += "s"
	}
	seq := promptSeq(s, p.TurnID)
	id := e.ID
	if id == "" { // an older daemon's ephemeral event
		id = fmt.Sprintf("%s-%s-%d-%d", e.Type, p.TurnID, seq, len(s.Items()))
	}
	content, _ := json.Marshal(map[string]string{"text": fmt.Sprintf("⎿ %s%d %s available", transcript.ConnectorGap, p.Count, noun), "level": transcript.LevelAttached})
	it := state.Item{ID: "announced-" + id, SessionID: s.Info().ID, TurnID: p.TurnID,
		Type: state.ItemSystem, Content: content, Seq: seq, CreatedAt: e.OccurredAt}
	return s.PutLocalItem(&it)
}

// promptSeq is the seq of a turn's prompt (its first user item); without
// one, of the turn's first item; without any, of the newest item.
func promptSeq(s *state.Session, turnID string) int64 {
	var first int64
	for _, it := range s.Items() {
		if turnID == "" || it.TurnID != turnID || it.Seq == 0 || strings.HasPrefix(it.ID, "announced-") {
			continue
		}
		if it.Type == state.ItemUser {
			return it.Seq
		}
		if first == 0 {
			first = it.Seq
		}
	}
	if first > 0 {
		return first
	}
	if items := s.Items(); len(items) > 0 {
		return items[len(items)-1].Seq
	}
	return 0
}

func init() {
	// The model was sent a changed skill listing (skills.announced), or
	// agent types joined it (agents.announced): Claude Code 2.1.341's
	// "⎿  1 agent type available" and "⎿  2 skills available", hung
	// under the prompt without a blank row (OWN-069).
	state.Register(eventSkillsAnnounced, announcedRow)
	state.Register(eventAgentsAnnounced, announcedRow)
	// Both events are durable in a daemon with announced_rows: the rows
	// come back on every attach (resume, reconnect, a switch), as Claude
	// Code keeps them in its transcript (skill-invocation/16-resumed.txt).
	RegisterAttachHook(func(m *Model) tea.Cmd {
		if !m.gate(featureAnnouncedRows) || m.sid() == "" {
			return nil
		}
		return m.replayTypes(m.sid(), 0, []string{eventAgentsAnnounced, eventSkillsAnnounced})
	})
	commands.Register(&commands.Command{
		Name:        "skills",
		Description: "List available skills",
		Gate:        string(daemonlink.GateSkills),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			rev := m.s.Ext(kit.ExtRevKey) // before the request (a change meanwhile refreshes)
			return m.loadSkills(func(m *Model, data skillsdlg.Data, err error) tea.Cmd {
				if err != nil {
					return m.record("skills", args, "Couldn't list skills: "+errText(err), recSystem, func(m *Model) tea.Cmd { return m.failed("skills.list", err) })
				}
				m.openedBy(skillsdlg.ID, "skills", args)
				d := skillsdlg.New(data)
				d.Baseline(rev)
				return m.pushExt(d)
			})
		},
	})
	// /skills records its own close (saveSkills); with no skills Claude
	// Code keeps "Skills dialog dismissed", dropped in fullscreen.
	recordOnClose(skillsdlg.ID, func(*Model, *dialogOpener, string) (string, recOpts, bool) {
		return "", recSystem, false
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
		if v, ok := msg.(skillsdlg.Save); ok {
			return func(m *Model, _ tea.Msg) tea.Cmd { return m.saveSkills(v) }
		}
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
}

// saveSkills is the close of /skills, as Claude Code 2.1.337: the changed
// states are written to the local settings' skillOverrides (one
// settings.update per skill), then a system record: "Updated N skills in this
// project" or "Couldn't save skill settings: <msg>"; nothing when
// nothing changed.
// "on" is written too, so a state set in another settings file is
// overridden.
func (m *Model) saveSkills(v skillsdlg.Save) tea.Cmd {
	d, _ := m.dlg.Get(skillsdlg.ID).(*skillsdlg.Dialog)
	finish := func(m *Model, text string) tea.Cmd {
		opener := m.takeOpener(skillsdlg.ID)
		closeCmd := dialogs.Close(skillsdlg.ID, "")
		if opener == nil {
			return tea.Batch(closeCmd, noticeFallback(text)(m))
		}
		return tea.Batch(closeCmd, m.record(opener.command, opener.args, text, recSystem, noticeFallback(text)))
	}
	names := make([]string, 0, len(v.Changes))
	for n := range v.Changes {
		names = append(names, n)
	}
	sort.Strings(names)
	if len(names) == 0 {
		// Claude Code 2.1.341 (live): closing /skills unchanged leaves
		// no record ("Skills dialog dismissed" only while a turn runs,
		// midTurnDismissals); 2.1.337 wrote "No changes".
		m.takeOpener(skillsdlg.ID)
		return dialogs.Close(skillsdlg.ID, "")
	}
	if !m.gate(string(daemonlink.GateSettings)) {
		return finish(m, "Couldn't save skill settings: saving needs daemon support (settings)")
	}
	if d != nil {
		d.Saving()
	}
	var step func(m *Model, i int) tea.Cmd
	step = func(m *Model, i int) tea.Cmd {
		if i == len(names) {
			text := "Updated " + kit.Plural(len(names), "skill") + " in this project"
			return tea.Batch(finish(m, text), m.loadSkills(func(*Model, skillsdlg.Data, error) tea.Cmd { return nil }))
		}
		name, val := names[i], v.Changes[names[i]]
		params := map[string]any{"session_id": m.sid(), "scope": "local", "key": "skillOverrides." + name, "op": "set", "value": val}
		return call(m, "settings.update", params, func(m *Model, _ json.RawMessage, err error) tea.Cmd {
			if err != nil {
				return finish(m, "Couldn't save skill settings: "+errText(err))
			}
			return step(m, i+1)
		})
	}
	return step(m, 0)
}

// loadSkills reads skills.list and, when sxh-daemon serves it, commands.list.
// A failing commands.list does not hide the skills: the Commands tab says
// what went wrong.
func (m *Model) loadSkills(done func(m *Model, data skillsdlg.Data, err error) tea.Cmd) tea.Cmd {
	sid := m.sid()
	p := map[string]any{"session_id": sid}
	return call(m, "skills.list", p, func(m *Model, raw json.RawMessage, err error) tea.Cmd {
		if err != nil {
			return done(m, skillsdlg.Data{}, err)
		}
		var sl skillsdlg.SkillList
		if err := json.Unmarshal(raw, &sl); err != nil {
			return done(m, skillsdlg.Data{}, err)
		}
		sl.Skills = withoutDormant(sl.Skills, raw)
		data := skillsdlg.Data{Skills: sl}
		if !m.gate(string(daemonlink.GateCommands)) {
			data.CommandsNote = "Listing custom commands needs daemon support (commands)."
			return done(m, data, nil)
		}
		return call(m, "commands.list", p, func(m *Model, raw json.RawMessage, err error) tea.Cmd {
			var cl skillsdlg.CommandList
			if err == nil {
				err = json.Unmarshal(raw, &cl)
			}
			if err != nil {
				data.CommandsNote = "commands.list failed: " + err.Error()
			} else {
				data.Commands = &cl
				// The "/" menu takes the fresh list too: /skills and
				// the menu never disagree (OWN-063).
				m.takeCustomCmds(sid, raw)
			}
			return done(m, data, nil)
		})
	})
}

// withoutDormant drops the skills with paths that no file of the
// session brought in yet (skills.list paths, active): Claude Code
// 2.1.346 lists them neither in /skills nor in the "/" menu until then
// (captures cc-2.1.346/skill-watch).
func withoutDormant(list []skillsdlg.Skill, raw json.RawMessage) []skillsdlg.Skill {
	var v struct {
		Skills []struct {
			Paths  []string `json:"paths"`
			Active *bool    `json:"active"`
		} `json:"skills"`
	}
	if json.Unmarshal(raw, &v) != nil || len(v.Skills) != len(list) {
		return list
	}
	out := list[:0:0]
	for i, s := range list {
		if len(v.Skills[i].Paths) > 0 && v.Skills[i].Active != nil && !*v.Skills[i].Active {
			continue
		}
		out = append(out, s)
	}
	return out
}

// skillNames are the names of the session's skills and custom commands
// (Claude Code's skill list: prompt commands from disk, not MCP prompts).
func skillNames(d skillsdlg.Data) map[string]bool {
	out := map[string]bool{}
	// Claude Code 2.1.358 (live, OWN-122) counts what the model can
	// invoke: 13 of the bundled skills, one more for a project skill and
	// one for a custom command, none for a skill with
	// disable-model-invocation. A daemon that does not say (no skill is
	// model-invocable) keeps the old count.
	says := false
	for _, s := range d.Skills.Skills {
		says = says || s.ModelInvocable
	}
	for _, s := range d.Skills.Skills {
		if s.ModelInvocable || !says {
			out[s.Name] = true
		}
	}
	if d.Commands != nil {
		for _, c := range d.Commands.Commands {
			switch {
			case c.Kind == "mcp_prompt":
			case says && (c.Kind != "command" || c.Source == "workflow"):
				// A skill is in the skills list; a workflow is not a skill.
			default:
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
		// /reload-skills never applies a held change of plugin MCP servers.
		return call(m, "extensions.reload", map[string]any{"session_id": m.sid(), "hold_on_cache_impact": true}, func(m *Model, r reloadResult, err error) tea.Cmd {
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

// reloadPlugins is /reload-plugins [--force]: extensions.reload, then
// Claude Code's line as a user record: "Reloaded: N plugins · N skills ·
// N agents · N hooks · N plugin MCP servers · N plugin LSP servers", and
// "N errors during load. Run /plugin for details." when plugins failed to
// load. A reload that would change the MCP tools of a conversation that
// sends them in full is left pending, with Claude Code's warning
// ("This reload changes MCP tools (…) — … Run /reload-plugins --force to
// apply."); --force applies it.
func (m *Model) reloadPlugins(args string) tea.Cmd {
	force := false
	for _, f := range strings.Fields(args) {
		force = force || f == "--force"
	}
	params := map[string]any{"session_id": m.sid(), "hold_on_cache_impact": true, "force": force}
	return call(m, "extensions.reload", params, func(m *Model, r reloadResult, err error) tea.Cmd {
		if err != nil {
			return m.recordFailed("reload-plugins", args, "extensions.reload", err)
		}
		done := func(m *Model) tea.Cmd {
			text := reloadPluginsText(r, m.gate(gateReloadPluginCounts))
			if r.Held && r.Warning != "" {
				text += "\n" + kit.Clean(r.Warning)
			}
			return m.record("reload-plugins", args, text, recUser, noticeFallback(text))
		}
		// "N agents" are all the session's agent types, the built-in ones
		// and the user's too, not only the plugins' (Claude Code 2.1.358,
		// live, OWN-122: "6 agents" with no plugin, 7 after adding
		// .claude/agents/reviewer.md).
		if !m.gate(string(daemonlink.GateAgentDefinitions)) {
			return done(m)
		}
		type defs struct {
			Definitions []json.RawMessage `json:"definitions"`
		}
		return call(m, "agent.definitions.list", map[string]any{"session_id": m.sid()}, func(m *Model, d defs, err error) tea.Cmd {
			if err == nil {
				r.Counts.Agents = len(d.Definitions)
			}
			return done(m)
		})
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

// skillDoctorOff is Claude Code 2.1.339's answer to /skill-doctor when
// non-essential traffic to Anthropic is off (captured). sxh never sends
// that traffic, so this is always the answer (owner decision 2026-12-09).
const skillDoctorOff = "/skill-doctor isn't available while CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC is set."

func init() {
	commands.Register(&commands.Command{
		Name:        "skill-doctor",
		Description: "Check your skills",
		Hidden:      true,
		Run: func(h commands.Host, _ string) tea.Cmd {
			h.(host).m.addGlyphNotice(skillDoctorOff)
			return nil
		},
	})
}
