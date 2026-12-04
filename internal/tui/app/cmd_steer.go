package app

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/keymap"
)

// /steer <text> sends text to the running turn (turn.steer, the command
// form of Ctrl+X Ctrl+S). /unqueue takes the newest queued prompt out of
// the queue without editing it (COMP-29). Ctrl+V image paste stays gated
// on image_input: no daemon accepts image input on turns yet (COMP-10).

func init() {
	commands.Register(&commands.Command{
		Name:        "steer",
		ArgHint:     "<message>",
		Description: "Send a message to the running turn now",
		Gate:        string(daemonlink.GateSteer),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := h.(host).m
			t := m.s.ActiveTurn()
			if t == nil {
				m.toasts.Show("no running turn to send to", m.now, 3*time.Second)
				return nil
			}
			if strings.TrimSpace(args) == "" {
				m.toasts.Show("usage: /steer <message>", m.now, 4*time.Second)
				return nil
			}
			return m.steer(t.ID, args, nil)
		},
	})
	commands.Register(&commands.Command{
		Name:        "unqueue",
		Description: "Remove the newest queued prompt",
		Run: func(h commands.Host, _ string) tea.Cmd {
			return h.(host).m.unqueueNewest()
		},
	})
	RegisterActionHandler(keymap.ComposerPasteImage, func(m *Model, _ string) tea.Cmd {
		if !m.gate(string(daemonlink.GateImageInput)) {
			return m.unavailable("image paste", string(daemonlink.GateImageInput))
		}
		m.toasts.Show("image paste is not supported by this sxh yet", m.now, 3*time.Second)
		return nil
	})
}

// unqueueNewest removes the newest queued prompt (local first, as it is
// the newest).
func (m *Model) unqueueNewest() tea.Cmd {
	if n := len(m.queue); n > 0 {
		text := m.queue[n-1]
		m.queue = m.queue[:n-1]
		m.toasts.Show("removed from the queue: "+firstLine(text.draft()), m.now, 4*time.Second)
		return nil
	}
	qs := m.s.QueuedUserTurns()
	if len(qs) == 0 {
		m.toasts.Show("nothing is queued", m.now, 3*time.Second)
		return nil
	}
	t := qs[len(qs)-1]
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return m.rpc("turn.queue.remove", t.ID, func() (any, error) {
		var out map[string]any
		err := link.Call(ctx, "turn.queue.remove", map[string]any{"session_id": sid, "turn_id": t.ID}, &out)
		return out, err
	})
}
