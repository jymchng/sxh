package app

import (
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// The task list of Claude Code 2.1.337's TaskCreate/TaskUpdate tools
// (TOOL-97). The daemon keeps the list (tasks.updated, session.tasks);
// the TUI shows it under the spinner while a turn runs and on its own
// when idle (dialogs.TaskPanel). Ctrl+T hides or shows it (Claude Code's
// expandedView "tasks"/"none", shared with the TodoWrite checklist); a
// change of the list shows it again, as TaskCreate/TaskUpdate set
// expandedView to "tasks". The spinner says what the task in progress
// is doing, and with the panel hidden the row under it names the next
// task.

const (
	extTasksSeeded = "ui.tasks_seeded"
	extTasksSeq    = "ui.tasks_seq"
)

// taskPanelShown reports whether the live area shows the task panel.
func (m *Model) taskPanelShown() bool {
	if !m.gate(string(daemonlink.GateTasks)) || todosHidden(m.s) || m.todoPanelOff() {
		return false
	}
	return len(state.Tasks(m.s).Visible()) > 0
}

// hasTasks reports whether the session's task list has tasks.
func hasTasks(s *state.Session) bool { return len(state.Tasks(s).Visible()) > 0 }

// taskSpinnerVerb is the spinner text of the task in progress: its
// activeForm, else its subject, with runs of white space collapsed.
func (m *Model) taskSpinnerVerb() string {
	if !m.gate(string(daemonlink.GateTasks)) {
		return ""
	}
	t, ok := dialogs.ActiveTask(state.Tasks(m.s))
	if !ok {
		return ""
	}
	for _, v := range []string{t.ActiveForm, t.Subject} {
		if v = strings.Join(strings.Fields(v), " "); v != "" {
			return term.Sanitize(v, term.Inline)
		}
	}
	return ""
}

// nextTaskLine is the row under the spinner when the panel is hidden:
// "  ⎿ " and a no-break space, "Next: <subject>" (2.1.351, live).
func (m *Model) nextTaskLine(w int) string {
	if !m.gate(string(daemonlink.GateTasks)) || m.todoPanelOff() {
		return ""
	}
	t, ok := dialogs.NextTask(state.Tasks(m.s))
	if !ok {
		return ""
	}
	subj := term.Sanitize(strings.Join(strings.Fields(t.Subject), " "), term.Inline)
	return m.th.Render(theme.Subtle, term.Truncate("  "+m.g.Gutter+" "+transcript.Gap(m.g)+"Next: "+subj, w))
}

// tasksSeedMsg carries session.tasks.
type tasksSeedMsg struct {
	sid  string
	list state.TaskList
	err  error
}

// seedTasks fetches the list once per session (attach, /clear).
func (m *Model) seedTasks() tea.Cmd {
	if !m.gate(string(daemonlink.GateTasks)) || m.s.ID() == "" {
		return nil
	}
	if done, _ := m.s.Ext(extTasksSeeded).(bool); done {
		return nil
	}
	m.s.SetExt(extTasksSeeded, true)
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		var l state.TaskList
		err := link.Call(ctx, "session.tasks", map[string]any{"session_id": sid}, &l)
		return tasksSeedMsg{sid: sid, list: l, err: err}
	}
}

func init() {
	RegisterLiveSection(LiveSection{Name: "tasks", Priority: 20, Render: func(m *Model, w int, o LiveOpts) []string {
		if o.PaneOpen || !m.taskPanelShown() {
			return nil
		}
		l := state.Tasks(m.s)
		if o.Spinner {
			return dialogs.TaskPanel(m.th, m.g, l, w, m.h, true, m.now)
		}
		return append(dialogs.TaskPanel(m.th, m.g, l, w, m.h, false, m.now), "")
	}})

	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd { return m.seedTasks() })
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(tasksSeedMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			r := msg.(tasksSeedMsg)
			if r.err != nil || r.sid != m.s.ID() {
				return nil
			}
			m.tr.Sync(m.s, state.SeedTasks(m.s, r.list, m.now))
			return nil
		}
	})
	// A change of the list shows the panel again (set_expanded_view
	// "tasks" of TaskCreate and TaskUpdate).
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd {
		if !ch.Session {
			return nil
		}
		l := state.Tasks(m.s)
		if seen, _ := m.s.Ext(extTasksSeq).(int64); l.Seq > seen {
			m.s.SetExt(extTasksSeq, l.Seq)
			if seen > 0 || len(l.Visible()) > 0 {
				m.s.SetExt(extTodosHidden, false)
			}
		}
		return nil
	})

	// The task tools draw nothing in the transcript, in the detailed
	// view (ctrl+o) either (Claude Code 2.1.358, live: three TaskCreate
	// and two TaskUpdate calls leave no row there). A call in a session
	// without the tools is its error row (transcript.hiddenToolCall).
	for _, name := range []string{"TaskCreate", "TaskGet", "TaskList", "TaskUpdate"} {
		transcript.RegisterTool(name, transcript.ToolRenderer{
			Title:  name,
			Hidden: true,
			Body:   func(_, _ *state.Item, _ transcript.RenderCtx) []string { return []string{} },
		})
	}
}
