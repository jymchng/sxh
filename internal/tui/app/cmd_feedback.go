package app

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/dialogs/kit"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// /feedback (alias /bug): sxh has no feedback service, so nothing is
// uploaded (CMD-43, CMD-45). The dialog says where issues are filed and
// offers to write a local diagnostics bundle to attach by hand: versions,
// daemon capabilities, terminal capabilities and the types of the latest
// durable events. It never contains conversation content.

// issuesURL is where sxh issues are filed (the repository in README.md).
const issuesURL = "https://github.com/jymchng/sxh/issues"

// feedbackEvents is how many recent event types the bundle lists.
const feedbackEvents = 50

func init() {
	commands.Register(&commands.Command{
		Name: "feedback", Aliases: []string{"bug"},
		Description: "Where to report a problem, and a local diagnostics bundle",
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			m.openedBy("feedback", "feedback", args)
			return m.Push(m.feedbackMenu())
		},
	})
	// Claude Code keeps "❯ /feedback" (a user record of "(no content)")
	// when its panel closes; a written bundle is kept as the output.
	recordOnClose("feedback", func(*Model, *dialogOpener, string) (string, recOpts, bool) { return "", recUser, true })
}

func (m *Model) feedbackMenu() dialogs.Dialog {
	env := m.env()
	w := m.w
	var sub []string
	sub = append(sub, "")
	url := "  " + env.Theme.Render(theme.Link, term.Truncate(issuesURL, max(w-2, 1)))
	if m.h < 20 {
		// Short screens keep the options visible.
		sub = append(sub, kit.Para(env, "Nothing is sent. Report problems at", w, 2, theme.Text)...)
		sub = append(sub, url)
		sub = append(sub, kit.Para(env, "The bundle is a local file without conversation content.", w, 2, theme.Subtle)...)
	} else {
		sub = append(sub, kit.Para(env, "sxh has no feedback service: nothing is sent anywhere. Report problems at", w, 2, theme.Text)...)
		sub = append(sub, url, "")
		sub = append(sub, kit.Para(env, "A diagnostics bundle is a local file to attach to the issue: versions, daemon and terminal capabilities and the types of the last "+
			"events. No prompts, replies or tool output.", w, 2, theme.Subtle)...)
	}
	return &kit.Menu{
		PaneID: "feedback", Heading: "Feedback", Subtitle: sub,
		Sel: dialogs.NewSelect([]dialogs.Option{
			{Label: "Write a diagnostics bundle", Value: "bundle"},
			{Label: "Close", Value: "close"},
		}),
		Hint: "Enter to select · Esc to close",
		Choose: func(o dialogs.Option) tea.Cmd {
			if o.Value != "bundle" {
				return dialogs.Close("feedback", "")
			}
			args := ""
			if op := m.takeOpener("feedback"); op != nil {
				args = op.args
			}
			return tea.Batch(dialogs.Close("feedback", ""), m.writeFeedbackBundle(args))
		},
	}
}

// feedbackBundle is the diagnostics file.
type feedbackBundle struct {
	GeneratedAt string         `json:"generated_at"`
	Note        string         `json:"note"`
	TUIVersion  string         `json:"sxh_tui_version"`
	Daemon      map[string]any `json:"daemon"`
	Terminal    map[string]any `json:"terminal"`
	Session     map[string]any `json:"session"`
	// RecentEvents are the sequence and type of the latest durable
	// events, never their payload.
	RecentEvents      []feedbackEvent `json:"recent_events"`
	RecentEventsError string          `json:"recent_events_error,omitempty"`
}

type feedbackEvent struct {
	Sequence int64  `json:"sequence"`
	Type     string `json:"type"`
}

// writeFeedbackBundle gathers the facts, asks the daemon for the latest
// event types and writes the file under the state directory.
func (m *Model) writeFeedbackBundle(args string) tea.Cmd {
	if m.o.HistoryPath == "" {
		const text = "No state directory: the bundle cannot be written"
		return m.record("feedback", args, text, recStderr, toastFallback(text, 5*time.Second))
	}
	dir := filepath.Join(filepath.Dir(m.o.HistoryPath), sxhhome.FeedbackDir)
	path := filepath.Join(dir, "feedback-"+m.now.Format("20060102-150405")+".json")
	t := m.o.Term
	glyphs := ""
	if m.g != nil {
		glyphs = m.g.Name
	}
	b := feedbackBundle{
		GeneratedAt: m.now.UTC().Format(time.RFC3339),
		Note:        "Written by sxh /feedback. Contains no conversation content.",
		TUIVersion:  m.o.Version,
		Daemon: map[string]any{
			"version": m.o.Caps.Version, "protocol_version": m.o.Caps.ProtocolVersion,
			"features": m.o.Caps.FeatureList(), "methods": len(m.o.Caps.Methods),
			"connection": m.s.Conn().State.String(),
		},
		Terminal: map[string]any{
			"colors": colourName(t.Profile), "no_color": t.NoColor, "glyphs": glyphs,
			"mouse": t.Mouse, "in_tmux": t.InTmux, "kitty_keyboard": t.KittyKeys,
			"width": m.w, "height": m.h,
		},
		Session: map[string]any{
			"id": m.sid(), "status": m.s.Info().Status, "model": m.s.Model(), "provider": m.s.Provider(),
			"role": string(m.o.Role), "turns": len(m.s.Turns()), "event_cursor": m.s.Cursor(),
		},
		RecentEvents: []feedbackEvent{},
	}
	link, ctx, sid := m.o.Link, m.ctx, m.sid()
	after := max(m.s.Cursor()-feedbackEvents, 0)
	home := t.Home
	return func() tea.Msg {
		var page struct {
			Events []feedbackEvent `json:"events"`
		}
		rctx, cancel := context.WithTimeout(ctx, 3*time.Second)
		err := link.Call(rctx, "events.replay", map[string]any{"session_id": sid, "after": after, "limit": feedbackEvents}, &page)
		cancel()
		if err != nil {
			b.RecentEventsError = err.Error()
		} else if page.Events != nil {
			b.RecentEvents = page.Events
		}
		werr := writeBundle(path, b)
		return later(func(m *Model) tea.Cmd {
			if werr != nil {
				text := "Diagnostics bundle not written: " + werr.Error()
				return m.record("feedback", args, text, recStderr, toastFallback(text, 6*time.Second))
			}
			lines := []string{"Wrote " + term.HomeRel(path, home),
				"Attach it to an issue at " + issuesURL + ". It has no conversation content."}
			return m.record("feedback", args, strings.Join(lines, "\n"), recUser, func(m *Model) tea.Cmd {
				return m.Push(kit.NewNotice("feedback-written", theme.Text, lines...))
			})
		})
	}
}

func writeBundle(path string, b feedbackBundle) error {
	data, err := json.MarshalIndent(b, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, werr := f.Write(append(data, '\n'))
	return errors.Join(werr, f.Close())
}
