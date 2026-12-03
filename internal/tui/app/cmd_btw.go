package app

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs/btw"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// /btw <question> (CMD-26): session.side_query answers from the session's
// context without storing anything; the answer streams as ephemeral
// side_query.delta events for our query_id. Esc cancels a running query
// (session.side_query.cancel).

func init() {
	commands.Register(&commands.Command{
		Name: "btw", ArgHint: "<question>", Description: "Ask a side question without adding it to the conversation",
		Gate: string(daemonlink.GateSideQuery),
		Run: func(h commands.Host, args string) tea.Cmd {
			m := modelOf(h)
			if m == nil {
				return nil
			}
			return m.sideQuery(strings.TrimSpace(args))
		},
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case btw.Copy, btw.Fork, btw.Closed, btw.Forward:
			return handleBtwMsg
		}
		return nil
	})
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "side_query.delta" {
			return nil
		}
		p, _ := m.dlg.Get(btw.ID).(*btw.Panel)
		if p == nil {
			return nil
		}
		var d struct {
			QueryID string `json:"query_id"`
			Delta   string `json:"delta"`
		}
		if ev.Decode(&d) == nil && d.QueryID == p.QueryID {
			p.Delta(d.Delta)
		}
		return nil
	})
	// The panel takes its keys only while the draft is empty. A running
	// query whose panel went away (Esc, another panel) is cancelled.
	RegisterUpdateHook(func(m *Model, _ tea.Msg) tea.Cmd {
		p, _ := m.dlg.Get(btw.ID).(*btw.Panel)
		if p != nil {
			p.DraftEmpty = m.comp.Empty() && !m.comp.MenuOpen()
		}
		id, _ := m.s.Ext(extBtwRunning).(string)
		if id == "" || (p != nil && p.QueryID == id) {
			return nil
		}
		m.s.SetExt(extBtwRunning, "")
		return call(m, "session.side_query.cancel", map[string]any{"session_id": m.sid(), "query_id": id},
			func(m *Model, _ struct{}, _ error) tea.Cmd { return nil })
	})
}

// extBtwRunning holds the query id of a running side question.
const extBtwRunning = "tui4.btw.running"

func newQueryID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return "sq_tui_" + hex.EncodeToString(b[:])
}

type sideAnswer struct {
	QueryID string `json:"query_id"`
	Answer  string `json:"answer"`
	Model   string `json:"model"`
}

func (m *Model) sideQuery(q string) tea.Cmd {
	if q == "" {
		m.toast("Usage: /btw <question> · answers from this session's context without adding to it", 5*time.Second)
		return nil
	}
	if !m.o.Role.CanSubmit() {
		m.toast("Side questions need a controller or approver attachment", 5*time.Second)
		return nil
	}
	id := newQueryID()
	p := btw.New(id, q, m.o.Caps.Gate(daemonlink.GateFork) && m.o.Role.CanSubmit())
	open := m.Push(p)
	m.s.SetExt(extBtwRunning, id)
	params := map[string]any{"session_id": m.sid(), "question": q, "query_id": id}
	return tea.Batch(open, call(m, "session.side_query", params, func(m *Model, r sideAnswer, err error) tea.Cmd {
		if running, _ := m.s.Ext(extBtwRunning).(string); running == id {
			m.s.SetExt(extBtwRunning, "")
		}
		cur, _ := m.dlg.Get(btw.ID).(*btw.Panel)
		if cur == nil || cur.QueryID != id {
			return nil // closed or replaced
		}
		if err != nil {
			var re *daemonlink.RPCError
			if errors.As(err, &re) && re.Code == daemonlink.CodeConflict && strings.Contains(re.Message, "cancel") {
				return nil
			}
			cur.Finish("", "", "Side question failed: "+err.Error())
			return nil
		}
		cur.Finish(r.Answer, r.Model, "")
		return nil
	}))
}

func handleBtwMsg(m *Model, msg tea.Msg) tea.Cmd {
	switch r := msg.(type) {
	case btw.Copy:
		return copyText(r.Text, "Answer")
	case btw.Fork:
		return m.forkBackground(r.Question)
	case btw.Closed:
		// The update hook cancels the query once the panel is gone.
		return nil
	case btw.Forward:
		// A key the panel does not take goes where it would have gone
		// without the panel: an app action or the composer.
		res := m.keys.Resolve([]keymap.Context{keymap.Composer}, r.Key, m.now)
		if res.Action != "" {
			if cmd, ok := m.tryAction(res.Action, res.Key, r.Key); ok {
				return cmd
			}
		}
		return m.compResult(m.comp.HandleKey(r.Key))
	}
	return nil
}
