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

// BypassAnswer is how the bypass warning ended.
type BypassAnswer int

const (
	// BypassCancelled: Esc or ctrl+c (Claude Code exits with status 0).
	BypassCancelled BypassAnswer = iota
	// BypassDeclined: "No, exit" (status 1).
	BypassDeclined
	// BypassAccepted: "Yes, I accept".
	BypassAccepted
)

// warningDialog is a start-up warning answered with a
// dialogs.BypassDecisionMsg.
type warningDialog interface {
	Contexts() []keymap.Context
	HandleAction(env dialogs.Env, a keymap.Action, key string) (bool, tea.Cmd)
	View(env dialogs.Env, w, h int) []string
}

type bypassModel struct {
	o      TrustOptions
	d      warningDialog
	w, h   int
	answer BypassAnswer
	done   bool
}

func (b *bypassModel) env() dialogs.Env {
	return dialogs.Env{Theme: b.o.Theme, Glyphs: b.o.Term.Glyphs, Keys: b.o.Keys, Now: time.Now()}
}

func (b *bypassModel) Init() tea.Cmd { return nil }

func (b *bypassModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		b.w, b.h = msg.Width, msg.Height
	case tea.KeyPressMsg:
		res := b.o.Keys.Resolve(b.d.Contexts(), msg, time.Now())
		switch res.Action {
		case keymap.AppInterrupt, keymap.AppExit:
			b.done = true
			return b, tea.Quit
		case "":
			return b, nil
		}
		_, cmd := b.d.HandleAction(b.env(), res.Action, res.Key)
		return b, cmd
	case dialogs.ExternalImportsMsg: // external_imports.go
		b.answer, b.done = BypassDeclined, true
		if msg.Approved {
			b.answer = BypassAccepted
		}
		return b, tea.Quit
	case dialogs.BypassDecisionMsg:
		switch {
		case msg.Accepted:
			b.answer = BypassAccepted
		case !msg.Cancelled:
			b.answer = BypassDeclined
		}
		b.done = true
		return b, tea.Quit
	}
	return b, nil
}

func (b *bypassModel) View() tea.View {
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

// RunBypassWarning shows the bypassPermissions warning (PERM-30) and
// returns the answer.
func RunBypassWarning(ctx context.Context, o TrustOptions, popts ...tea.ProgramOption) (BypassAnswer, error) {
	return runWarning(ctx, o, dialogs.NewBypassWarning(), popts...)
}

// RunDevChannelsWarning shows the warning of a launch with
// --dangerously-load-development-channels (Claude Code 2.1.351) and
// returns the answer: accepted ("I am using this for local
// development"), declined ("Exit") or cancelled (Esc).
func RunDevChannelsWarning(ctx context.Context, o TrustOptions, channels []string, popts ...tea.ProgramOption) (BypassAnswer, error) {
	return runWarning(ctx, o, dialogs.NewDevChannelsWarning(channels), popts...)
}

func runWarning(ctx context.Context, o TrustOptions, d warningDialog, popts ...tea.ProgramOption) (BypassAnswer, error) {
	if o.Theme == nil {
		o.Theme = theme.Default()
	}
	if o.Keys == nil {
		o.Keys = keymap.Default()
	}
	if o.Term.Glyphs == nil {
		o.Term.Glyphs = term.Unicode
	}
	m := &bypassModel{o: o, d: d}
	p := tea.NewProgram(m, append([]tea.ProgramOption{tea.WithContext(ctx)}, popts...)...)
	if _, err := p.Run(); err != nil {
		return BypassCancelled, err
	}
	return m.answer, nil
}
