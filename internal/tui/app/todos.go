package app

import (
	"encoding/json"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// The todo checklist (PLAN-08, KEY-04; design §2.4.7). The daemon keeps
// the list (TodoWrite, todo.updated, session.todos); the TUI shows it in
// the live area and Ctrl+T hides or shows it. Hidden is a per-session UI
// choice kept in the mirror's extension map.

const (
	extTodosHidden = "ui.todos_hidden"
	extTodosSeeded = "ui.todos_seeded"
)

func todosHidden(s *state.Session) bool {
	h, _ := s.Ext(extTodosHidden).(bool)
	return h
}

// todoPanelOff is todoFeatureEnabled false (Claude Code's "Enable the
// todo / task tracking panel"): the panel, its "Next:" row and its ctrl+t
// hint are not drawn; the model keeps its tools (owner decision
// 2026-12-08).
func (m *Model) todoPanelOff() bool { return !m.prefs.Bool(prefs.TodoFeature, true) }

func init() {
	RegisterStatusValue("todo_panel_off", func(m *Model) string {
		if m.todoPanelOff() {
			return "1"
		}
		return ""
	})
}

// todoShown reports whether the live area shows the checklist now: under
// the spinner while a turn runs, above the composer while some item is
// still open.
func (m *Model) todoShown(spinner bool) bool {
	if !m.gate(string(daemonlink.GateTodos)) || todosHidden(m.s) || m.todoPanelOff() {
		return false
	}
	l := state.Todos(m.s)
	if len(l.Todos) == 0 {
		return false
	}
	return spinner || l.Open()
}

// todosSeedMsg carries session.todos.
type todosSeedMsg struct {
	sid  string
	list state.TodoList
	err  error
}

// seedTodos fetches the list once per session (attach, /clear).
func (m *Model) seedTodos() tea.Cmd {
	if !m.gate(string(daemonlink.GateTodos)) || m.s.ID() == "" {
		return nil
	}
	if done, _ := m.s.Ext(extTodosSeeded).(bool); done {
		return nil
	}
	m.s.SetExt(extTodosSeeded, true)
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		var l state.TodoList
		err := link.Call(ctx, "session.todos", map[string]any{"session_id": sid}, &l)
		return todosSeedMsg{sid: sid, list: l, err: err}
	}
}

// todoArgs reads TodoWrite arguments ({todos: [...]}).
func todoArgs(args json.RawMessage) []state.Todo {
	var in struct {
		Todos []state.Todo `json:"todos"`
	}
	_ = json.Unmarshal(args, &in)
	return in.Todos
}

// todoRows renders a list under a "  ⎿  " gutter (transcript form).
func todoRows(th *theme.Theme, g *term.GlyphSet, todos []state.Todo, w int) []string {
	var out []string
	for i, t := range todos {
		lead := "     "
		if i == 0 {
			lead = "  " + th.Render(theme.Subtle, g.Gutter) + " " + transcript.Gap(g)
		}
		out = append(out, lead+dialogs.TodoItemLine(th, g, t, w-5))
	}
	return out
}

// turnHasTodoCall reports whether a TodoWrite call precedes the item in
// its turn (the call's header already shows the list).
func turnHasTodoCall(s *state.Session, it *state.Item) bool {
	if s == nil {
		return false
	}
	for _, o := range s.Items() {
		if o.TurnID != it.TurnID || o.Seq >= it.Seq || o.Type != state.ItemToolCall {
			continue
		}
		if _, name, _ := o.ToolCall(); name == "TodoWrite" {
			return true
		}
	}
	return false
}

func init() {
	RegisterActionHandler(keymap.AppToggleTodos, func(m *Model, _ string) tea.Cmd {
		if !m.gate(string(daemonlink.GateTodos)) {
			return m.unavailable("the todo list", string(daemonlink.GateTodos))
		}
		hidden := !todosHidden(m.s)
		m.s.SetExt(extTodosHidden, hidden)
		// Claude Code toggles silently; the footer says "ctrl+t to show
		// tasks".
		if l := state.Todos(m.s); len(l.Todos) == 0 && !hasTasks(m.s) {
			m.toasts.Show("No todos yet", m.now, 3*time.Second)
		}
		return nil
	})

	RegisterLiveSection(LiveSection{Name: "todos", Priority: 20, Render: func(m *Model, w int, o LiveOpts) []string {
		if o.PaneOpen || !m.todoShown(o.Spinner) {
			return nil
		}
		l := state.Todos(m.s)
		if o.Spinner {
			return dialogs.TodoBlock(m.th, m.g, l, w, true)
		}
		return append(dialogs.TodoBlock(m.th, m.g, l, w, false), "")
	}})

	// After `esc to interrupt`, before `? for shortcuts` and the agents
	// hint, as in Claude Code (`esc to interrupt · ctrl+t to hide tasks`).
	statusline.RegisterSegment(statusline.Segment{Name: "todos", Priority: 25, Render: func(c statusline.Ctx) (string, string) {
		if c.S == nil || c.Gate == nil || !c.Gate(string(daemonlink.GateTodos)) || c.Val("todo_panel_off") != "" {
			return "", ""
		}
		l := state.Todos(c.S)
		if (len(l.Todos) == 0 || (!l.Open() && c.S.ActiveTurn() == nil)) && !hasTasks(c.S) {
			return "", ""
		}
		k := "ctrl+t"
		if c.Keys != nil {
			k = c.Keys(string(keymap.AppToggleTodos))
		}
		if k == "" {
			return "", ""
		}
		if todosHidden(c.S) {
			return c.Theme.Render(theme.Subtle, k+" to show tasks"), ""
		}
		return c.Theme.Render(theme.Subtle, k+" to hide tasks"), ""
	}})

	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd { return m.seedTodos() })
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(todosSeedMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			r := msg.(todosSeedMsg)
			if r.err != nil || r.sid != m.s.ID() {
				return nil
			}
			r.list.Known = true
			m.tr.Sync(m.s, state.SeedTodos(m.s, r.list))
			return nil
		}
	})

	// The TodoWrite call shows the list it wrote (Claude Code's
	// "● Update Todos" block).
	transcript.RegisterTool("TodoWrite", transcript.ToolRenderer{
		Title: "Update Todos",
		Body: func(call, _ *state.Item, c transcript.RenderCtx) []string {
			_, _, args := call.ToolCall()
			todos := todoArgs(args)
			if len(todos) == 0 {
				return []string{"  " + c.O.Theme.Render(theme.Subtle, c.O.Glyphs.Gutter) + " " + transcript.Gap(c.O.Glyphs) + c.O.Theme.Render(theme.Subtle, "(empty list)")}
			}
			return todoRows(c.O.Theme, c.O.Glyphs, todos, c.W)
		},
	})
	// A todo_list item shows on its own only without its call (history
	// trimmed, or a daemon that writes the item from elsewhere).
	transcript.RegisterItemRenderer(state.ItemTodoList, func(it *state.Item, c transcript.RenderCtx) []string {
		if turnHasTodoCall(c.S, it) {
			return nil
		}
		todos := todoArgs(it.Content)
		th, g := c.O.Theme, c.O.Glyphs
		out := []string{th.Render(theme.Success, g.Bullet) + " " + th.Render(theme.TextStrong, "Update Todos")}
		if len(todos) == 0 {
			return append(out, "  "+th.Render(theme.Subtle, g.Gutter+" "+transcript.Gap(g)+"(empty list)"))
		}
		return append(out, todoRows(th, g, todos, c.W)...)
	})
}
