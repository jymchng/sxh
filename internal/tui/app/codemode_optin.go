package app

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// CodeModeAnswer is how the Code Mode opt-in ended (CODEMODE-02).
type CodeModeAnswer int

const (
	// CodeModeCancelled: Esc (asked again at the next start).
	CodeModeCancelled CodeModeAnswer = iota
	// CodeModeDeclined: "No, start with the ordinary tools".
	CodeModeDeclined
	// CodeModeAccepted: "Yes, turn on Code Mode".
	CodeModeAccepted
	// CodeModeQuit: ctrl+c.
	CodeModeQuit
)

type codeModeOptInModel struct {
	o      TrustOptions
	d      *dialogs.CodeModeOptIn
	w, h   int
	answer CodeModeAnswer
	done   bool
}

func (b *codeModeOptInModel) env() dialogs.Env {
	return dialogs.Env{Theme: b.o.Theme, Glyphs: b.o.Term.Glyphs, Keys: b.o.Keys, Now: time.Now()}
}

func (b *codeModeOptInModel) Init() tea.Cmd { return nil }

func (b *codeModeOptInModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		b.w, b.h = msg.Width, msg.Height
	case tea.KeyPressMsg:
		res := b.o.Keys.Resolve(b.d.Contexts(), msg, time.Now())
		switch res.Action {
		case keymap.AppInterrupt, keymap.AppExit:
			b.answer, b.done = CodeModeQuit, true
			return b, tea.Quit
		case "":
			return b, nil
		}
		_, cmd := b.d.HandleAction(b.env(), res.Action, res.Key)
		return b, cmd
	case dialogs.CodeModeOptInMsg:
		switch {
		case msg.Accepted:
			b.answer = CodeModeAccepted
		case !msg.Cancelled:
			b.answer = CodeModeDeclined
		}
		b.done = true
		return b, tea.Quit
	}
	return b, nil
}

func (b *codeModeOptInModel) View() tea.View {
	if b.done {
		return tea.View{}
	}
	w, h := b.w, b.h
	if w <= 0 {
		w = 80
	}
	if h <= 0 {
		h = 24
	}
	return tea.View{Content: strings.Join(b.d.View(b.env(), w, h), "\n")}
}

// RunCodeModeOptIn shows the Code Mode opt-in and returns the answer.
func RunCodeModeOptIn(ctx context.Context, o TrustOptions, popts ...tea.ProgramOption) (CodeModeAnswer, error) {
	if o.Theme == nil {
		o.Theme = theme.Default()
	}
	if o.Keys == nil {
		o.Keys = keymap.Default()
	}
	if o.Term.Glyphs == nil {
		o.Term.Glyphs = term.Unicode
	}
	m := &codeModeOptInModel{o: o, d: dialogs.NewCodeModeOptIn()}
	p := tea.NewProgram(m, append([]tea.ProgramOption{tea.WithContext(ctx)}, popts...)...)
	if _, err := p.Run(); err != nil {
		return CodeModeCancelled, err
	}
	return m.answer, nil
}
