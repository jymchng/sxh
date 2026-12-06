package app

import (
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
	} `json:"counts"`
}

func init() {
	commands.Register(&commands.Command{
		Name:        "skills",
		Description: "List skills and custom commands with their source and context cost",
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
		Description: "Rescan skills and custom commands now",
		Gate:        string(daemonlink.GateReload),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.reloadExtensions(func(r reloadResult) []string {
				return []string{kit.Plural(r.Counts.Skills, "skill"), kit.Plural(r.Counts.Commands, "command")}
			})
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

// reloadExtensions calls extensions.reload and reports the counts sxh-daemon
// returned (parts picks the ones the command is about).
func (m *Model) reloadExtensions(parts func(r reloadResult) []string) tea.Cmd {
	return call(m, "extensions.reload", map[string]any{"session_id": m.sid()}, func(m *Model, r reloadResult, err error) tea.Cmd {
		if err != nil {
			return m.failed("extensions.reload", err)
		}
		p := parts(r)
		if r.Counts.Problems > 0 {
			p = append(p, kit.Plural(r.Counts.Problems, "problem"))
		}
		lines := []string{"Reloaded: " + strings.Join(p, " · ")}
		switch {
		case r.Off:
			lines = append(lines, "Extensions are off for this session (--bare): nothing is loaded.")
		case !r.Trusted:
			lines = append(lines, "This workspace is not trusted: project extensions are not loaded.")
		}
		return m.Push(kit.NewNotice("notice", theme.Text, lines...))
	})
}
