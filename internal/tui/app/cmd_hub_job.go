package app

import (
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/hub"
)

// The output view of a shell job (HUB-30): the hub draws the job's
// terminal; this file reads the job's output from sxh-daemon
// (session.shell_output, a long poll from the last offset) and writes
// the view's keys to the job (session.shell_input). While the view is
// open this client is attached to the job's session as controller.

// jobOutputWait is the long poll of an open output view.
const jobOutputWait = 2 * time.Second

// jobOutput is session.shell_output's result.
type jobOutput struct {
	ShellID    string `json:"shell_id"`
	State      string `json:"state"`
	Data       []byte `json:"data"`
	Offset     int64  `json:"offset"`
	NextOffset int64  `json:"next_offset"`
}

// jobOutputMsg is one read of an open view's job.
type jobOutputMsg struct {
	sessionID, shellID string
	asked              int64
	out                jobOutput
	err                error
}

// openJob reads a shell job's output and opens the hub's output view on
// it; output that is no longer kept opens none.
func (m *Model) openJob(sid, shellID string) tea.Cmd {
	link, ctx, own := m.o.Link, m.ctx, m.s.ID()
	cols, rows := m.w, m.h
	control := m.o.Role.CanSubmit()
	return async(func() func(*Model) tea.Cmd {
		var out jobOutput
		err := link.Call(ctx, "session.shell_output", map[string]any{"session_id": sid, "shell_id": shellID, "offset": 0}, &out)
		attached := false
		if err == nil && out.State == hub.ShellRunning && control {
			if sid != own {
				// After a peek's short attachment ended: its detach
				// would take this one away.
				unlock := briefAttach(sid)
				aerr := daemonlink.AttachOnly(ctx, link, sid, daemonlink.RoleController)
				unlock()
				attached = aerr == nil
			}
			if attached || sid == own {
				// The job's terminal takes the view's size.
				_ = link.Call(ctx, "session.shell_input", map[string]any{"session_id": sid, "shell_id": out.ShellID, "cols": cols, "rows": rows}, nil)
			}
		}
		return func(m *Model) tea.Cmd {
			h := m.hub()
			detach := func() tea.Cmd {
				if !attached {
					return nil
				}
				return async(func() func(*Model) tea.Cmd { _ = link.Detach(ctx, sid); return nil })
			}
			if h == nil {
				return detach()
			}
			switch {
			case daemonlink.IsCode(err, daemonlink.CodeNotFound):
				h.OutputGone(sid, m.now)
				return detach()
			case err != nil:
				h.Toast("could not read the output: "+rpcErrText(err), m.now)
				return detach()
			}
			st := hubUI(m)
			var cmds []tea.Cmd
			if st.jobAttached != "" && st.jobAttached != sid {
				cmds = append(cmds, m.closeJob())
			}
			if attached {
				st.jobAttached = sid
			}
			st.jobIn, st.jobCols, st.jobRows = "", 0, 0
			h.OpenOutput(sid, out.ShellID, out.Data, out.State, m.now)
			h.OutputSized(cols, rows)
			if out.State == hub.ShellRunning {
				cmds = append(cmds, m.readJob(sid, out.ShellID, out.NextOffset))
			} else {
				cmds = append(cmds, m.closeJobAttachment())
			}
			return tea.Batch(cmds...)
		}
	})
}

// readJob waits for the job's next output.
func (m *Model) readJob(sid, shellID string, offset int64) tea.Cmd {
	link, ctx := m.o.Link, m.ctx
	return func() tea.Msg {
		msg := jobOutputMsg{sessionID: sid, shellID: shellID, asked: offset}
		msg.err = link.Call(ctx, "session.shell_output", map[string]any{
			"session_id": sid, "shell_id": shellID, "offset": offset, "wait_ms": jobOutputWait.Milliseconds(),
		}, &msg.out)
		return msg
	}
}

// jobOutput feeds a read to the open view and asks for the next one.
func (m *Model) jobOutput(r jobOutputMsg) tea.Cmd {
	h := m.hub()
	if h == nil {
		return m.closeJobAttachment()
	}
	if sid, shell, open := h.Output(); !open || sid != r.sessionID || shell != r.shellID || !h.OutputRunning() {
		return nil // the view closed or moved on
	}
	switch {
	case daemonlink.IsCode(r.err, daemonlink.CodeNotFound):
		// The output went with the job: it was stopped.
		h.OutputStopped(r.sessionID, m.now)
		hubUI(m).pollAt = m.now
		return m.closeJobAttachment()
	case r.err != nil:
		if m.ctx.Err() != nil {
			return nil
		}
		// A dropped call: try again shortly, at the same offset.
		return tea.Tick(time.Second, func(time.Time) tea.Msg {
			return jobOutputMsg{sessionID: r.sessionID, shellID: r.shellID, asked: r.asked, out: jobOutput{State: hub.ShellRunning, Offset: r.asked, NextOffset: r.asked}}
		})
	}
	h.OutputData(r.sessionID, r.shellID, r.out.Data, r.out.Offset != r.asked, r.out.State, m.now)
	if r.out.State != hub.ShellRunning {
		hubUI(m).pollAt = m.now // the row's end state
		return m.closeJobAttachment()
	}
	// What no key carried: the terminal's answers, a new size.
	return tea.Batch(m.readJob(r.sessionID, r.shellID, r.out.NextOffset), m.flushJobInput())
}

// jobInput writes input to the job's terminal (and sizes it). The calls
// go out one at a time and what is typed meanwhile goes with the next
// one: the job reads the keys in the order they were typed.
func (m *Model) jobInput(sid, shellID, data string, cols, rows int) tea.Cmd {
	st := hubUI(m)
	st.jobIn += data
	if cols > 0 {
		st.jobCols, st.jobRows = cols, rows
	}
	if st.jobSending || (st.jobIn == "" && st.jobCols == 0) {
		return nil
	}
	link, ctx := m.o.Link, m.ctx
	params := map[string]any{"session_id": sid, "shell_id": shellID}
	if st.jobIn != "" {
		params["input"] = st.jobIn
	}
	if st.jobCols > 0 {
		params["cols"], params["rows"] = st.jobCols, st.jobRows
	}
	st.jobIn, st.jobCols, st.jobRows, st.jobSending = "", 0, 0, true
	return async(func() func(*Model) tea.Cmd {
		err := link.Call(ctx, "session.shell_input", params, nil)
		return func(m *Model) tea.Cmd {
			st := hubUI(m)
			st.jobSending = false
			if err != nil {
				// A job that ended meanwhile takes no input: the view
				// says so.
				st.jobIn, st.jobCols, st.jobRows = "", 0, 0
				if !daemonlink.IsCode(err, daemonlink.CodeConflict) && ctx.Err() == nil {
					m.toasts.Show("could not write to the job: "+rpcErrText(err), m.now, 5*time.Second)
				}
				return nil
			}
			if h := m.hub(); h == nil || !h.OutputRunning() {
				st.jobIn, st.jobCols, st.jobRows = "", 0, 0
				return nil
			}
			return m.jobInput(sid, shellID, "", 0, 0)
		}
	})
}

// flushJobInput sends what the open view holds for the job without a key
// (a paste, the terminal's answers, a new size).
func (m *Model) flushJobInput() tea.Cmd {
	h := m.hub()
	if h == nil || !h.OutputRunning() {
		return nil
	}
	sid, shell, _ := h.Output()
	if data, cols, rows := h.TakeOutputInput(); data != "" || cols > 0 {
		return m.jobInput(sid, shell, data, cols, rows)
	}
	return nil
}

// closeJob ends the output view's attachment (Ctrl+Z) and refreshes the
// list.
func (m *Model) closeJob() tea.Cmd {
	hubUI(m).pollAt = m.now
	return m.closeJobAttachment()
}

// closeJobAttachment detaches from the job's session.
func (m *Model) closeJobAttachment() tea.Cmd {
	st := hubUI(m)
	sid := st.jobAttached
	st.jobAttached = ""
	if sid == "" || sid == m.s.ID() {
		return nil
	}
	link, ctx := m.o.Link, m.ctx
	return async(func() func(*Model) tea.Cmd { _ = link.Detach(ctx, sid); return nil })
}
