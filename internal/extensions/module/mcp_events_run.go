package extmodule

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/permissions"
)

// The running side of an McpEvents subscription (feature mcp_events):
// one goroutine takes the events by poll (events/poll) or push
// (events/stream), a watcher stops it when a gate closes, and
// endSubscription records the end and tells the model.

// Claude Code 2.1.346's reasons of a "[Subscription ended: …]" notice
// ("Claude" reads "sxh").
const (
	eventsEndArgs        = "the server rejected the arguments. Check them against the event type's inputSchema."
	eventsEndGone        = "the event type no longer exists. List the server's events before you subscribe again."
	eventsEndShape       = "the event type's arguments or data changed shape. List the server's events before you subscribe again."
	eventsEndNoEvents    = "events are not available over this connection to the server."
	eventsEndUnsupported = "the server does not offer this subscription."
	eventsEndUnreadable  = "the server's answer could not be read."
	eventsEndRefused     = "the server refused the request."
	eventsEndForbidden   = "access was refused or revoked."
	eventsEndPushFailing = "the server's push stream kept failing."
	eventsEndFailing     = "It kept failing."
	eventsEndByServer    = "Ended by the server."
	eventsEndDeadline    = "its deadline passed."
	eventsEndByUser      = "it was stopped by the user."
)

// eventsEnd is how a subscription ended.
type eventsEnd struct {
	status string
	// notice is the text the model is told ("" tells nothing).
	notice string
	// by is who stopped it (mcp.task_ended "by"), "" when it ended by
	// itself.
	by string
}

// runSubscription takes a subscription's events until it ends.
func (m *Module) runSubscription(ctx context.Context, sub *eventSub) {
	end := eventsEnd{status: TaskFailed, notice: eventsStopInternal}
	defer func() {
		if r := recover(); r != nil {
			m.app.Logger().Error("extensions: MCP event subscription failed in sxh", "task", sub.taskID, "panic", r)
			end = eventsEnd{status: TaskFailed, notice: eventsStopInternal}
		}
		m.endSubscription(sub, end)
	}()
	rctx := ctx
	if !sub.deadline.IsZero() {
		var cancel context.CancelFunc
		rctx, cancel = context.WithDeadline(ctx, sub.deadline)
		defer cancel()
	}
	go m.watchSubscription(rctx, sub)
	failures := 0
	first := true
	for {
		var wait time.Duration
		var err error
		if sub.delivery == mcp.DeliveryPush {
			var got bool
			got, err = m.streamOnce(rctx, sub, &first)
			if err == nil && !got {
				err = errStreamEmpty
			}
			// A stream the server closed cleanly opens again from its
			// cursor, not at once.
			wait = eventsPollFloor
		} else {
			wait, err = m.pollOnce(rctx, sub, &first)
		}
		if rctx.Err() != nil {
			end = m.cancelledEnd(ctx, sub)
			return
		}
		if err == nil {
			failures = 0
		} else {
			if done, e := m.serverEnd(sub, err); done {
				end = e
				return
			}
			failures++
			m.app.Logger().Warn(fmt.Sprintf("extensions: %s: failure %d/%d", eventsMethod(sub), failures, eventsFailures),
				"server", sub.server, "event", sub.event, "task", sub.taskID, "err", err)
			if failures >= eventsFailures {
				reason := eventsEndFailing
				if sub.delivery == mcp.DeliveryPush {
					reason = eventsEndPushFailing
					if sub.offersPoll {
						reason += " " + eventsPollHint
					}
				}
				end = eventsEnd{status: TaskFailed, notice: m.endedNotice(sub, reason, true)}
				return
			}
			wait = eventsRetry << (failures - 1)
			if wait > 30*time.Second {
				wait = 30 * time.Second
			}
		}
		if wait > 0 {
			t := time.NewTimer(wait)
			select {
			case <-rctx.Done():
				t.Stop()
				end = m.cancelledEnd(ctx, sub)
				return
			case <-t.C:
			}
		}
	}
}

// errStreamEmpty: a push stream ended with nothing taken.
var errStreamEmpty = errors.New("the stream is over with nothing taken")

func eventsMethod(sub *eventSub) string {
	if sub.delivery == mcp.DeliveryPush {
		return "events/stream"
	}
	return "events/poll"
}

// cancelledEnd is the end of a subscription whose context ended: a
// stop (TaskStop, mcp.task_stop, the watcher, shutdown) or its
// deadline.
func (m *Module) cancelledEnd(parent context.Context, sub *eventSub) eventsEnd {
	t, _ := m.calls.task(sub.taskID)
	sub.mu.Lock()
	stop := sub.stopNotice
	sub.mu.Unlock()
	switch {
	case stop != "":
		return eventsEnd{status: TaskStopped, notice: stop, by: "sxh"}
	case parent.Err() == nil:
		// Only the deadline ended it.
		return eventsEnd{status: TaskCompleted, notice: m.endedNotice(sub, eventsEndDeadline, false)}
	case t.stopper == "user":
		return eventsEnd{status: TaskStopped, notice: m.endedNotice(sub, eventsEndByUser, false), by: "user"}
	}
	// The model's own TaskStop, the end of the conversation, shutdown:
	// nobody is told.
	return eventsEnd{status: TaskStopped, by: t.stopper}
}

// serverEnd maps an error that ends a subscription for good (the
// server refused it) to its end.
func (m *Module) serverEnd(sub *eventSub, err error) (bool, eventsEnd) {
	if errors.Is(err, mcp.ErrNoEvents) {
		return true, m.serverEnded(sub, eventsEndNoEvents)
	}
	if err == errTerminated {
		return true, m.serverEnded(sub, eventsEndByServer)
	}
	if errors.Is(err, mcp.ErrHeaderValue) {
		m.app.Logger().Warn("extensions: "+eventsMethod(sub)+": not sent, for no header can carry a marked argument", "server", sub.server, "task", sub.taskID)
		return true, m.serverEnded(sub, strings.TrimPrefix(err.Error(), "sxh did not send the request: "))
	}
	if err == mcp.ErrHeadersRefused {
		m.app.Logger().Warn("extensions: "+eventsMethod(sub)+": the headers were refused", "server", sub.server, "task", sub.taskID)
		return true, m.serverEnded(sub, eventsEndRefused)
	}
	var rpc *mcp.RPCError
	if !errors.As(err, &rpc) {
		return false, eventsEnd{}
	}
	var reason string
	switch rpc.Code {
	case mcp.CodeInvalidParams:
		reason = eventsEndArgs
	case mcp.CodeNotFound:
		reason = eventsEndGone
	case mcp.CodeForbidden:
		reason = eventsEndForbidden
	case mcp.CodeUnsupported:
		reason = eventsEndUnsupported
	case mcp.CodeResourceExhausted:
		return false, eventsEnd{} // try again later
	case -32601:
		reason = eventsEndNoEvents
	default:
		reason = eventsEndRefused
	}
	return true, m.serverEnded(sub, reason)
}

// serverEnded is the end the server chose: nothing resumes it.
func (m *Module) serverEnded(sub *eventSub, reason string) eventsEnd {
	sub.mu.Lock()
	sub.noResume = true
	sub.mu.Unlock()
	return eventsEnd{status: TaskFailed, notice: m.endedNotice(sub, reason, false)}
}

// endedNotice is the "[Subscription ended: …]" notice. resumeHint adds
// how to resume, or that nothing resumes it.
func (m *Module) endedNotice(sub *eventSub, reason string, resumeHint bool) string {
	text := "[Subscription ended: " + reason
	if !strings.HasSuffix(text, ".") {
		text += "."
	}
	if resumeHint {
		sub.mu.Lock()
		hasCursor := sub.cursor != nil && !sub.noResume
		sub.mu.Unlock()
		if hasCursor {
			text += " " + eventsResumeHint + "."
		} else {
			text += " " + eventsNoResumeHint + "."
		}
	}
	return text + "]"
}

// client returns the subscription's MCP client.
func (m *Module) eventsClient(ctx context.Context, sub *eventSub) (*mcp.Client, error) {
	cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	return m.pool.Client(cctx, sub.workspace, sub.server)
}

// wire is the subscription as the server is asked for it.
func (sub *eventSub) wire(first bool) mcp.EventSubscription {
	sub.mu.Lock()
	defer sub.mu.Unlock()
	w := mcp.EventSubscription{Name: sub.event, Arguments: sub.args, Headers: sub.headers}
	if sub.cursor != nil {
		c := *sub.cursor
		w.Cursor = &c
		if first && sub.resumed {
			w.MaxAgeMs = eventsResume.Milliseconds()
		}
	}
	return w
}

// take queues one event unless it was taken before; it reports false
// when the unread space is full (the event is not taken).
func (m *Module) take(sub *eventSub, ev mcp.Event, cursor *string) bool {
	sub.mu.Lock()
	if sub.seen[ev.ID] {
		sub.mu.Unlock()
		return true
	}
	sub.mu.Unlock()
	if !m.pushUnread(sub, string(ev.Raw), cursor, true, false) {
		sub.mu.Lock()
		sub.gap = true
		sub.mu.Unlock()
		return false
	}
	sub.mu.Lock()
	sub.seen[ev.ID] = true
	sub.seenOrder = append(sub.seenOrder, ev.ID)
	if len(sub.seenOrder) > 1000 {
		delete(sub.seen, sub.seenOrder[0])
		sub.seenOrder = sub.seenOrder[1:]
	}
	sub.mu.Unlock()
	return true
}

// note queues a note in brackets for the subscription.
func (m *Module) note(sub *eventSub, text string) { m.pushUnread(sub, text, nil, false, true) }

// pollOnce asks for the events since the cursor once; it returns how
// long to wait before the next poll.
func (m *Module) pollOnce(ctx context.Context, sub *eventSub, first *bool) (time.Duration, error) {
	c, err := m.eventsClient(ctx, sub)
	if err != nil {
		return 0, err
	}
	res, err := c.PollEvents(ctx, sub.wire(*first))
	if err != nil {
		return 0, err
	}
	if *first {
		*first = false
		if res.Cursor == nil {
			m.note(sub, eventsNoteNoPosition)
		}
	}
	if res.Truncated || res.Skipped > 0 {
		m.note(sub, eventsNoteMissed)
	}
	all := true
	for i, ev := range res.Events {
		var cur *string
		if i == len(res.Events)-1 {
			cur = res.Cursor
		}
		if !m.take(sub, ev, cur) {
			all = false
			break
		}
	}
	if all && res.Cursor != nil {
		sub.mu.Lock()
		c := *res.Cursor
		sub.cursor = &c
		sub.mu.Unlock()
	}
	wait := eventsDefaultPoll
	if res.NextPollMs > 0 {
		wait = time.Duration(res.NextPollMs) * time.Millisecond
	}
	if res.HasMore && all {
		wait = 0
	}
	if wait < eventsPollFloor {
		wait = eventsPollFloor
	}
	return wait, nil
}

// streamOnce holds one push stream open until it ends; got reports
// whether the server confirmed it or sent anything.
func (m *Module) streamOnce(ctx context.Context, sub *eventSub, first *bool) (got bool, err error) {
	c, err := m.eventsClient(ctx, sub)
	if err != nil {
		return false, err
	}
	var terminated *mcp.RPCError
	ended := false
	err = c.StreamEvents(ctx, sub.wire(*first), eventsHeartbeatMs, func(msg mcp.StreamMessage) {
		got = true
		switch msg.Method {
		case mcp.MethodEventsActive:
			if *first {
				*first = false
				if msg.Cursor == nil {
					m.note(sub, eventsNoteNoPosition)
				}
			}
			if msg.Truncated {
				m.note(sub, eventsNoteMissed)
			}
			m.setCursor(sub, msg.Cursor)
		case mcp.MethodEventsHeartbeat:
			m.setCursor(sub, msg.Cursor)
		case mcp.MethodEventsEvent:
			if msg.Unreadable {
				m.app.Logger().Warn("extensions: events/stream: skipped an unreadable or oversized event", "server", sub.server, "task", sub.taskID)
				m.note(sub, eventsNoteMissed)
				return
			}
			if m.take(sub, msg.Event, msg.Event.Cursor) {
				m.setCursor(sub, msg.Event.Cursor)
			}
		case mcp.MethodEventsError:
			m.app.Logger().Info("extensions: events/stream: the server reported a passing error", "server", sub.server, "task", sub.taskID, "err", msg.Err)
		case mcp.MethodEventsTerminated:
			ended, terminated = true, msg.Err
		}
	})
	if ended {
		if terminated != nil {
			return got, terminated
		}
		return got, errTerminated
	}
	return got, err
}

// errTerminated: the server ended the subscription without an error.
var errTerminated = &mcp.RPCError{Code: 0, Message: "terminated"}

func (m *Module) setCursor(sub *eventSub, cur *string) {
	if cur == nil {
		return
	}
	c := *cur
	sub.mu.Lock()
	if !sub.gap {
		sub.cursor = &c
	}
	sub.mu.Unlock()
}

// watchSubscription stops a subscription when a gate closes: the
// session is gone or cleared, disableMcpEvents, a deny rule, a mode
// that bypasses permissions, the server disabled or blocked, or a full
// unread space that stays full.
func (m *Module) watchSubscription(ctx context.Context, sub *eventSub) {
	t := time.NewTicker(eventsWatch)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		if notice, stop := m.subscriptionGate(ctx, sub); stop {
			sub.mu.Lock()
			sub.stopNotice = notice
			if notice == "" {
				sub.stopNotice = "\x00" // silent
			}
			sub.mu.Unlock()
			m.calls.stop(sub.taskID, "sxh")
			return
		}
	}
}

// subscriptionGate reports whether a subscription must stop, and the
// notice to tell ("" for none).
func (m *Module) subscriptionGate(ctx context.Context, sub *eventSub) (string, bool) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	sess, err := m.app.SessionGet(cctx, sub.sessionID)
	if ctx.Err() != nil {
		return "", false
	}
	if err != nil || sess.Metadata[session.MetaClearedTo] != "" {
		return "", true // the conversation ended (/clear, deleted)
	}
	if m.eventsDisabled(cctx, sub.sessionID) {
		return eventsStopDisabled, true
	}
	if m.eventsRuleFor(cctx, sub.sessionID, sub.server) == permissions.Deny {
		sub.mu.Lock()
		sub.noResume = true
		sub.mu.Unlock()
		return eventsStopRule, true
	}
	if m.eventsBypass(cctx, sub.sessionID) {
		return eventsStopBypass, true
	}
	if snap := m.sessionView(cctx, sub.sessionID); snap != nil {
		if e, ok := snap.server(sub.server); !ok || e.gate != "" || snap.off {
			return eventsStopServer, true
		}
	}
	sub.mu.Lock()
	full := sub.fullSince
	sub.mu.Unlock()
	if !full.IsZero() && time.Since(full) > eventsFullGrace {
		return fmt.Sprintf("[Subscription stopped: the events not yet read left no room for more for %s. %s.]",
			eventsFullGrace.Round(time.Second), eventsResumeHint), true
	}
	return "", false
}

// endSubscription records a subscription's end and tells the model.
func (m *Module) endSubscription(sub *eventSub, end eventsEnd) {
	st := m.events()
	st.mu.Lock()
	if sub.ended {
		st.mu.Unlock()
		return
	}
	sub.ended = true
	delete(st.subs, sub.taskID)
	st.mu.Unlock()
	if sub.cancel != nil {
		sub.cancel()
	}
	if end.notice == "\x00" {
		end.notice = ""
	}
	errText := ""
	if end.status == TaskFailed {
		errText = strings.Trim(end.notice, "[]")
	}
	task, ok := m.calls.finish(sub.taskID, end.status, errText)
	if !ok {
		return
	}
	if m.app.ShuttingDown() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	by := end.by
	if task.stopper != "" && task.stopper != "sxh" {
		by = task.stopper
	}
	payload := map[string]any{
		"task_id": task.ID, "server": task.Server, "tool": task.Tool, "description": task.Description,
		"status": end.status, "duration_ms": task.EndedAt.Sub(task.StartedAt).Milliseconds(), "output_bytes": 0,
		"kind": taskKindEvents, "event": sub.event, "delivery": sub.delivery,
	}
	if errText != "" {
		payload["error"] = errText
	}
	if by != "" {
		payload["by"] = by
	}
	if end.status == TaskStopped && end.notice == "" && by == "" {
		payload["by"] = "session"
	}
	if err := m.app.Events().Durable(ctx, task.SessionID, EventMCPTaskEnded, payload); err != nil {
		m.app.Logger().Warn("extensions: mcp.task_ended not recorded", "task", task.ID, "err", err)
	}
	if end.notice == "" {
		return
	}
	text := sub.label() + "\n" + end.notice
	if m.hasUnread(sub) {
		text += "\n" + eventsStillToRead
	}
	m.eventsNotice(sub.sessionID, sub.server, text)
}
