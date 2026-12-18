package dialogs

import (
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The todo checklist (design §2.4.7, PLAN-08). Under the spinner while a
// turn runs:
//
//	✽ Unfurling… (41s · ↓ 1.2k tokens)
//	  ⎿  ✔ Read calc.py and the tests
//	     ◼ Add mod() under div()
//	     ◻ Run the suite with coverage
//
// and above the composer when idle (msg/37):
//
//	  0/2 tasks done
//	  ◻ Read README and message critic

// TodoMaxVisible is how many items the live block shows (PLAN-08).
const TodoMaxVisible = 5

// TodoItemLine renders one item: ✔ (done, struck through), ◼ (in
// progress, bold) or ◻ (pending), at most w cells.
func TodoItemLine(th *theme.Theme, g *term.GlyphSet, t state.Todo, w int) string {
	text := term.Sanitize(t.Content, term.Inline)
	switch t.Status {
	case state.TodoCompleted:
		sp := th.Spec(theme.Subtle).Merge(theme.Spec{Strikeout: true})
		return th.Render(theme.Success, g.Check) + " " + sp.Render(term.Truncate(text, max1(w-2)))
	case state.TodoInProgress:
		return th.RenderMerged(g.TodoActive+" "+term.Truncate(text, max1(w-2)), theme.TextStrong)
	}
	return g.TodoPending + " " + term.Truncate(text, max1(w-2))
}

// todoWindow picks at most n items to show, keeping the in-progress item
// (or the first open one) in view; it returns the slice and how many
// items were left out.
func todoWindow(todos []state.Todo, n int) ([]state.Todo, int) {
	if len(todos) <= n {
		return todos, 0
	}
	focus := -1
	for i, t := range todos {
		if t.Status == state.TodoInProgress {
			focus = i
			break
		}
	}
	if focus < 0 {
		for i, t := range todos {
			if t.Status != state.TodoCompleted {
				focus = i
				break
			}
		}
	}
	start := 0
	if focus > 0 {
		start = min(focus-1, len(todos)-n)
	}
	return todos[start : start+n], len(todos) - n
}

// TodoBlock renders the live block. under puts it under the spinner row
// (`  ⎿  ` gutter); otherwise it starts with `N/M tasks done`.
func TodoBlock(th *theme.Theme, g *term.GlyphSet, l state.TodoList, w int, under bool) []string {
	if len(l.Todos) == 0 {
		return nil
	}
	shown, hidden := todoWindow(l.Todos, TodoMaxVisible)
	var out []string
	if under {
		first := "  " + th.Render(theme.Subtle, g.Gutter) + " " + connectorGap(g)
		cont := "     "
		for i, t := range shown {
			lead := cont
			if i == 0 {
				lead = first
			}
			out = append(out, lead+TodoItemLine(th, g, t, w-5))
		}
		if hidden > 0 {
			out = append(out, cont+th.Render(theme.Subtle, fmt.Sprintf("… +%d more", hidden)))
		}
		return out
	}
	out = append(out, "  "+th.Render(theme.Subtle, fmt.Sprintf("%d/%d tasks done", l.Done(), len(l.Todos))))
	for _, t := range shown {
		out = append(out, "  "+TodoItemLine(th, g, t, w-2))
	}
	if hidden > 0 {
		out = append(out, "  "+th.Render(theme.Subtle, fmt.Sprintf("… +%d more", hidden)))
	}
	return out
}

// Todos is the /todos pane: the whole list with a summary.
type Todos struct{}

func (Todos) ID() string           { return "todos" }
func (Todos) Placement() Placement { return Pane }
func (Todos) Modal() bool          { return true }
func (Todos) Contexts() []keymap.Context {
	return []keymap.Context{keymap.Select}
}

func (t Todos) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	if a == keymap.SelectCancel || a == keymap.SelectAccept {
		return true, Close(t.ID(), "")
	}
	return true, nil
}
func (Todos) HandleKey(Env, tea.KeyPressMsg) (bool, tea.Cmd) { return false, nil }
func (Todos) Sync(Env, state.Change) tea.Cmd                 { return nil }
func (t Todos) Height(env Env, w int) int                    { return len(t.View(env, w, 1<<20)) }

func (Todos) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	body := []string{"  " + th.Render(theme.TextStrong, "Todos"), ""}
	var l state.TodoList
	if env.Session != nil {
		l = state.Todos(env.Session)
	}
	if len(l.Todos) == 0 {
		body = append(body, "  "+th.Render(theme.Subtle, "No todos yet. The agent keeps its checklist here while it works."))
	} else {
		body = append(body, "  "+th.Render(theme.Subtle, fmt.Sprintf("%d/%d tasks done", l.Done(), len(l.Todos))), "")
		for _, t := range l.Todos {
			body = append(body, "  "+TodoItemLine(th, g, t, w-2))
			if t.Status == state.TodoInProgress && t.ActiveForm != "" && t.ActiveForm != t.Content {
				body = append(body, "    "+th.Render(theme.Subtle, term.Truncate(term.Sanitize(t.ActiveForm, term.Inline)+g.Ellipsis, max1(w-4))))
			}
		}
	}
	f := Frame{RuleTok: theme.Rule, Margin: 2, Hint: "esc to close"}
	if h > 0 && f.Height(len(body)) > h {
		keep := max(h-f.Height(0)-1, 1)
		if keep < len(body) {
			body = append(body[:keep:keep], "  "+th.Render(theme.Subtle, fmt.Sprintf("… +%d more", len(body)-keep)))
		}
	}
	return f.Render(env, body, w, h)
}

// connectorGap is the space after "⎿ " on a row hung under the spinner:
// a no-break space, as Claude Code 2.1.351 writes it (a plain space
// with the ASCII glyphs).
func connectorGap(g *term.GlyphSet) string {
	if g.ASCII {
		return " "
	}
	return "\u00a0"
}
