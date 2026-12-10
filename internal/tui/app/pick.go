package app

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/resume"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/layout"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// PickOptions configure the standalone session picker of `sxh -r`
// without an id (LAUNCH-02, SESS-03).
type PickOptions struct {
	Link      daemonlink.Link
	Workspace string
	Query     string // pre-filled search (an ambiguous -r <name>)
	Term      term.Caps
	Theme     *theme.Theme
	Keys      *keymap.Keymap
	Clock     anim.Clock
}

// PickSession lists the sessions and runs the resume picker full screen
// before any session is attached. It returns the chosen session id, or ""
// when the user left with Esc or Ctrl+C.
func PickSession(ctx context.Context, o PickOptions, popts ...tea.ProgramOption) (string, error) {
	var r struct {
		Sessions []resume.Session `json:"sessions"`
	}
	if err := o.Link.Call(ctx, "session.list", map[string]any{"limit": 500}, &r); err != nil {
		return "", err
	}
	pm := newPickModel(ctx, o, withoutHubHolders(r.Sessions))
	if _, err := tea.NewProgram(pm, popts...).Run(); err != nil {
		return "", err
	}
	return pm.chosen, nil
}

// pickModel hosts the resume picker as a program of its own.
type pickModel struct {
	ctx    context.Context
	o      PickOptions
	p      *resume.Picker
	w, h   int
	chosen string
	done   bool
}

func newPickModel(ctx context.Context, o PickOptions, list []resume.Session) *pickModel {
	if o.Clock == nil {
		o.Clock = anim.RealClock{}
	}
	if o.Theme == nil {
		o.Theme = theme.Default()
	}
	if o.Keys == nil {
		o.Keys = keymap.Default()
	}
	if o.Term.Glyphs == nil {
		o.Term.Glyphs = term.Unicode
	}
	p := resume.New(list, resume.Options{
		Workspace: o.Workspace, Home: o.Term.Home, Query: o.Query, Standalone: true,
	})
	return &pickModel{ctx: ctx, o: o, p: p, w: 80, h: 24}
}

func (pm *pickModel) env() dialogs.Env {
	return dialogs.Env{Theme: pm.o.Theme, Glyphs: pm.o.Term.Glyphs, Keys: pm.o.Keys, Now: pm.o.Clock.Now()}
}

func (pm *pickModel) Init() tea.Cmd { return nil }

func (pm *pickModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		pm.w, pm.h = msg.Width, msg.Height
	case tea.KeyPressMsg:
		res := pm.o.Keys.Resolve(pm.p.Contexts(), msg, pm.o.Clock.Now())
		if res.Pending {
			return pm, nil
		}
		if res.Action == keymap.AppInterrupt {
			pm.done = true
			return pm, tea.Quit
		}
		if res.Action != "" {
			if ok, cmd := pm.p.HandleAction(pm.env(), res.Action, res.Key); ok {
				return pm, cmd
			}
		}
		_, cmd := pm.p.HandleKey(pm.env(), msg)
		return pm, cmd
	case tea.PasteMsg:
		pm.p.Paste(msg.Content)
	case resume.Open:
		pm.chosen, pm.done = msg.ID, true
		return pm, tea.Quit
	case dialogs.CloseMsg:
		// Enter closes without a toast and sends Open alongside; only a
		// cancel (Esc, with its toast) ends the picker here.
		if pm.chosen == "" && msg.Toast != "" {
			pm.done = true
			return pm, tea.Quit
		}
	case resume.Rename:
		link, ctx := pm.o.Link, pm.ctx
		return pm, func() tea.Msg {
			err := link.Call(ctx, "session.update", map[string]any{"session_id": msg.ID, "name": msg.Name}, nil)
			return pickRenamed{id: msg.ID, name: msg.Name, err: err}
		}
	case pickRenamed:
		if msg.err != nil {
			pm.p.Notice("rename failed: " + msg.err.Error())
		} else {
			pm.p.Renamed(msg.id, msg.name)
		}
	case resume.PreviewReq:
		link, ctx, g := pm.o.Link, pm.ctx, pm.o.Term.Glyphs
		return pm, func() tea.Msg {
			var r struct {
				Items []state.Item `json:"items"`
			}
			err := link.Call(ctx, "conversation.list", map[string]any{"session_id": msg.ID, "limit": 500}, &r)
			return pickPreview{id: msg.ID, lines: resume.PreviewText(r.Items, g, 6), err: err}
		}
	case pickPreview:
		pm.p.SetPreview(msg.id, msg.lines, msg.err)
	}
	return pm, nil
}

type pickRenamed struct {
	id, name string
	err      error
}

type pickPreview struct {
	id    string
	lines []string
	err   error
}

// Render draws the picker over the whole screen (pure).
func (pm *pickModel) Render() []string {
	if (layout.Size{W: pm.w, H: pm.h}).TooSmall() {
		return layout.Fit([]string{"  Terminal too small", "  esc to exit"}, pm.w, pm.h)
	}
	lines := pm.p.View(pm.env(), pm.w, pm.h)
	return layout.Fit(lines, pm.w, pm.h)
}

func (pm *pickModel) View() tea.View {
	v := tea.View{AltScreen: true}
	if pm.done {
		return v
	}
	v.Content = strings.Join(pm.Render(), "\n")
	return v
}
