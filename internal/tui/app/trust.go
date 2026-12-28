package app

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The workspace trust prompt (LAUNCH-05, LAUNCH-06; capture tui/02). It
// runs before the session is created, as its own small program, because
// the main screen needs an attached session. The trust record is the
// daemon's (workspace.trust.get/set), shared by every client.

// TrustOptions configure the trust prompt.
type TrustOptions struct {
	Link  daemonlink.Link
	Path  string
	Term  term.Caps
	Theme *theme.Theme
	Keys  *keymap.Keymap
}

// featureInheritedTrustRules: the daemon keeps the rules of a folder
// trusted through a folder above it off until it is trusted itself.
const featureInheritedTrustRules = "inherited_trust_rules"

// TrustNeeded reads the daemon's trust record and reports whether the
// prompt must run before a session is created in path.
func TrustNeeded(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, path string) (dialogs.TrustInfo, bool, error) {
	var info dialogs.TrustInfo
	if !caps.Gate(daemonlink.GateTrust) {
		return info, false, nil
	}
	if err := link.Call(ctx, "workspace.trust.get", map[string]any{"path": path}, &info); err != nil {
		return info, false, err
	}
	if info.Path == "" {
		info.Path = path
	}
	if !caps.Gate(daemonlink.Gate(featureInheritedTrustRules)) {
		// An older daemon applies a folder's rules under inherited
		// trust: nothing to ask about.
		info.Inherited = false
	}
	// Claude Code 2.1.341 also asks in a trusted folder of a repository
	// that is not trusted, with skills or commands higher up.
	// And in a folder trusted only through a folder above it whose own
	// settings pre-approve tools or add directories.
	return info, info.Required && (!info.Trusted || info.OffersContinue() || info.InheritedRules()), nil
}

// trustModel hosts the trust dialog.
type trustModel struct {
	o       TrustOptions
	d       *dialogs.Trust
	w, h    int
	trusted bool
	done    bool
	// status is the exit status of a launch that was not trusted
	// (Claude Code 2.1.358, live): 1 after "No, exit" and after Ctrl+C
	// or Ctrl+D twice, 0 after Esc.
	status int
	// again: the first Ctrl+C or Ctrl+D, whose row reads "ctrl+c again
	// to exit" for the double-press window.
	againKey string
	againAt  time.Time
}

// trustAgainOverMsg ends the row of the first Ctrl+C.
type trustAgainOverMsg struct{ at time.Time }

type trustSetMsg struct{ err error }

func (t *trustModel) env() dialogs.Env {
	return dialogs.Env{Theme: t.o.Theme, Glyphs: t.o.Term.Glyphs, Keys: t.o.Keys, Now: time.Now(), Hyperlinks: t.o.Term.Hyperlinks}
}

func (t *trustModel) Init() tea.Cmd { return nil }

func (t *trustModel) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		t.w, t.h = msg.Width, msg.Height
	case tea.KeyPressMsg:
		res := t.o.Keys.Resolve(t.d.Contexts(), msg, time.Now())
		switch res.Action {
		case keymap.AppInterrupt, keymap.AppExit:
			key := "ctrl+c"
			if res.Action == keymap.AppExit {
				key = "ctrl+d"
			}
			now := time.Now()
			if t.againKey == key && now.Sub(t.againAt) < doublePress {
				t.done, t.status = true, 1
				return t, tea.Quit
			}
			t.againKey, t.againAt = key, now
			return t, tea.Tick(doublePress, func(time.Time) tea.Msg { return trustAgainOverMsg{at: now} })
		case "":
			return t, nil
		}
		_, cmd := t.d.HandleAction(t.env(), res.Action, res.Key)
		return t, cmd
	case dialogs.TrustDecisionMsg:
		if msg.Continue {
			// "No, continue without trusting the repository": the folder
			// is trusted; nothing is recorded.
			t.trusted, t.done = true, true
			return t, tea.Quit
		}
		if !msg.Trusted {
			t.done = true
			if !msg.Cancelled {
				t.status = 1 // "No, exit"; Esc leaves 0
			}
			return t, tea.Quit
		}
		link, path := t.o.Link, msg.Path
		if t.d.Info().Home {
			// The home folder: Yes lasts for this run only. Nothing is
			// recorded; the sessions this run creates there say so
			// (session.create untrusted "allow").
			if a, ok := link.(interface{ AllowUntrusted(path string) }); ok {
				a.AllowUntrusted(path)
				a.AllowUntrusted(t.o.Path) // as the launcher spells it
			}
			t.trusted, t.done = true, true
			return t, tea.Quit
		}
		return t, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			return trustSetMsg{err: link.Call(ctx, "workspace.trust.set", map[string]any{"path": path, "trusted": true}, nil)}
		}
	case trustAgainOverMsg:
		if msg.at.Equal(t.againAt) {
			t.againKey = ""
		}
	case trustSetMsg:
		if msg.err != nil {
			t.d.SetError("workspace.trust.set failed: " + msg.err.Error())
			return t, nil
		}
		t.trusted, t.done = true, true
		return t, tea.Quit
	}
	return t, nil
}

func (t *trustModel) View() tea.View {
	if t.done {
		return tea.View{}
	}
	w := t.w
	if w <= 0 {
		w = 80
	}
	h := t.h
	if h <= 0 {
		h = 24
	}
	lines := t.d.View(t.env(), w, h)
	if t.againKey != "" {
		// "ctrl+c again to exit" in place of the key row.
		if a := dialogs.AgainOf(t.d, lines); a.Row >= 0 {
			lines[a.Row] = " " + t.o.Theme.Render(theme.Subtle, t.againKey+" again to exit")
		}
	}
	if len(lines) < h {
		// Claude Code 2.1.351 (live, harness screen "trust"): an empty
		// first row above the dialog's rule, as above its welcome
		// header; a dialog cut to the screen shows its end.
		lines = append([]string{""}, lines...)
	}
	return tea.View{Content: strings.Join(lines, "\n")}
}

// RunTrust shows the trust dialog. It returns true when the user trusted
// the folder and the daemon recorded it (the home folder: nothing is
// recorded, the link creates this run's sessions there as untrusted);
// false for "No, exit".
func RunTrust(ctx context.Context, o TrustOptions, info dialogs.TrustInfo, popts ...tea.ProgramOption) (bool, error) {
	trusted, _, err := RunTrustStatus(ctx, o, info, popts...)
	return trusted, err
}

// RunTrustStatus is RunTrust with the exit status of a launch that was
// not trusted: 1 after "No, exit" and after Ctrl+C or Ctrl+D twice, 0
// after Esc (Claude Code 2.1.358, live; 2.1.341 left 0 for all).
func RunTrustStatus(ctx context.Context, o TrustOptions, info dialogs.TrustInfo, popts ...tea.ProgramOption) (bool, int, error) {
	if o.Theme == nil {
		o.Theme = theme.Default()
	}
	if o.Keys == nil {
		o.Keys = keymap.Default()
	}
	if o.Term.Glyphs == nil {
		o.Term.Glyphs = term.Unicode
	}
	m := &trustModel{o: o, d: dialogs.NewTrust(info, o.Term.Home)}
	p := tea.NewProgram(m, append([]tea.ProgramOption{tea.WithContext(ctx)}, popts...)...)
	if _, err := p.Run(); err != nil {
		return false, 1, err
	}
	if m.trusted {
		return true, 0, nil
	}
	return false, m.status, nil
}
