package application

// Messaging lifecycle beyond send and delivery (PART-X): user-facing
// notices, idle notices (notify_when_idle), expiry and cancellation, and
// the neutralisation of framing tags in tool output. Contract:
// docs/protocol/messaging.md.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/messaging"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// appendNotice stores a message_notice item in a session's conversation
// (shown to its user, never sent to the model), attached to the
// session's current or last turn.
func (m *AgentsModule) appendNotice(ctx context.Context, sess *session.Session, c messaging.NoticeContent) {
	turnID := sess.CurrentTurnID
	// Who asked for an idle notice is told between turns (Claude Code
	// 2.1.358, live: the `∷` row follows the last turn's summary row).
	if turnID == "" && c.Kind != messaging.NoticeIdleAsked {
		if list, err := m.s.TurnList(ctx, sess.ID, 1); err == nil && len(list) > 0 {
			turnID = list[0].ID
		}
	}
	raw, _ := json.Marshal(c)
	item, err := conversation.New(sess.ID, turnID, messaging.NoticeItemType, raw)
	if err != nil {
		return
	}
	if _, err := m.s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
		return m.s.repos.Items.AppendTx(ctx, tx, item)
	}, NewEvent(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": turnID, "type": string(item.Type)})); err != nil {
		m.s.log.Warn("messaging: notice", "session", sess.ID, "err", err)
	}
}

// loopGuardNotice tells the recipient's user, once per chain, that the
// loop guard paused agent messages to it. The flag is cleared by the
// recipient's next user turn (resetHops).
func (m *AgentsModule) loopGuardNotice(ctx context.Context, to *session.Session, msg *sqlite.SessionMessage, hops int) {
	m.mu.Lock()
	if m.loopNoticed[to.ID] {
		m.mu.Unlock()
		return
	}
	m.loopNoticed[to.ID] = true
	m.mu.Unlock()
	from := "@" + msg.FromLabel
	m.appendNotice(ctx, to, messaging.NoticeContent{
		Kind: messaging.NoticeLoopGuard, Text: messaging.LoopGuardNoticeText(from, hops),
		MessageID: msg.ID, PeerSessionID: msg.FromSessionID, PeerLabel: msg.FromLabel,
	})
}

// subscribeIdle records a notify_when_idle request that carries no
// message (Claude Code 2.1.358, live: "a pure subscription that costs
// the other session nothing"): a row that is never delivered to the
// recipient's model, a line for the recipient's user saying who asked,
// and the idle notice at once when the recipient has nothing to do.
func (m *AgentsModule) subscribeIdle(ctx context.Context, to *session.Session, msg *sqlite.SessionMessage) (*SendResult, error) {
	now := msg.CreatedAt
	msg.State, msg.Wake, msg.Outcome, msg.DeliveredAt = sqlite.MessageDelivered, false, messaging.OutcomeSubscribed, &now
	msg.Notify, msg.Body = sqlite.NotifyRequested, ""
	if err := m.s.db.WithTx(ctx, func(tx *sqlTx) error { return m.msgs.InsertTx(ctx, tx, msg) }); err != nil {
		return nil, err
	}
	m.appendNotice(ctx, to, messaging.NoticeContent{
		Kind: messaging.NoticeIdleAsked, MessageID: msg.ID, PeerSessionID: msg.FromSessionID, PeerLabel: msg.FromLabel,
		Text: messaging.IdleAskedLine(msg.FromLabel),
	})
	res := &SendResult{MessageID: msg.ID, Outcome: messaging.OutcomeSubscribed, ToSessionID: to.ID, ToName: to.Name, ToHandle: handleOf(to)}
	res.RecipientStatus = m.recipientStatus(ctx, to.ID)
	if list, err := m.s.TurnList(ctx, to.ID, 1); err == nil && len(list) > 0 && list[0].Status.Terminal() {
		// Idle already: the notice comes now, after this call's result
		// (Claude Code: `∷ bob is idle — finished a turn at 16:10`
		// follows the subscribing turn).
		last, bg := list[0], context.WithoutCancel(ctx)
		time.AfterFunc(idleNoticeDelay, func() { m.notifyIfIdle(bg, to.ID, last) })
	}
	return res, nil
}

// idleNoticeDelay is how long after a subscription the notice of an
// already idle session is sent, so that it follows the call's result.
var idleNoticeDelay = 500 * time.Millisecond

// notifyIfIdle sends the idle notices senders asked for (notify_when_idle)
// once a session's turn ended and it has nothing left to do: no active or
// queued turn and no undelivered wake message. Each notice is a `notice`
// message from the idle session to the sender (wake on, counted by the
// loop guard), answering the original message, plus a message_notice
// item in the idle session saying who was told. A client relay sender has
// no session: only the item is written.
func (m *AgentsModule) notifyIfIdle(ctx context.Context, sessionID string, ended *turn.Turn) {
	due, err := m.msgs.NotifyDueTx(ctx, m.s.db.SQL(), sessionID)
	if err != nil || len(due) == 0 {
		return
	}
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil || m.activeTurnOf(ctx, sess) != nil {
		return
	}
	if q, err := m.s.repos.Turns.QueuedBySessionTx(ctx, m.s.db.SQL(), sessionID); err != nil || len(q) > 0 {
		return
	}
	if n, err := m.msgs.PendingWakeCountTx(ctx, m.s.db.SQL(), sessionID); err != nil || n > 0 {
		return
	}
	last := ended.Result
	if ended.Status != turn.Completed {
		// A turn that was cut short has no report (Claude Code 2.1.358,
		// live: `bob is idle — finished a turn at 16:24` after esc); a
		// failed one reports its error.
		last = ""
		if ended.Status == turn.Failed {
			last = ended.Error
		}
	}
	who := "@" + handleOrID(sess)
	for _, orig := range due {
		ok, err := func() (bool, error) {
			var ok bool
			err := m.s.db.WithTx(ctx, func(tx *sqlTx) error {
				var err error
				ok, err = m.msgs.MarkNotifiedTx(ctx, tx, orig.ID)
				return err
			})
			return ok, err
		}()
		if err != nil || !ok {
			continue
		}
		at := time.Now()
		if ended.CompletedAt != nil {
			at = *ended.CompletedAt
		}
		text := messaging.IdleNoticeText(strings.TrimPrefix(who, "@"), at, last)
		told := orig.FromLabel
		if orig.FromSessionID != "" {
			res, err := m.SendMessage(ctx, SendOptions{
				FromSessionID: sessionID, ToSessionID: orig.FromSessionID, Text: text, InReplyTo: orig.ID, notice: true,
			})
			if err != nil {
				m.s.log.Info("messaging: idle notice not sent", "session", sessionID, "to", orig.FromSessionID, "err", err)
				text = "Idle notice to @" + told + " not sent: " + err.Error()
			} else if res.ToHandle != "" {
				told = res.ToHandle
			}
		}
		if orig.Body == "" && orig.Outcome == messaging.OutcomeSubscribed && !strings.HasPrefix(text, "Idle notice to") {
			continue // a pure subscription: its user read who asked already
		}
		shown := text
		if line, ok := messaging.IdleNoticeLine(text); ok {
			shown = line
		}
		m.appendNotice(ctx, sess, messaging.NoticeContent{
			Kind: messaging.NoticeIdleSent, MessageID: orig.ID, PeerSessionID: orig.FromSessionID, PeerLabel: orig.FromLabel,
			Text: fmt.Sprintf("@%s asked to be told when this session is idle: %s", told, shown),
		})
	}
}

// expireIdleSubscriptions drops the notify_when_idle requests that
// waited messaging.IdleSubscriptionTTL without their session going
// idle, and tells each asking session that no idle notice will come
// (Claude Code: "expired_unfired" on the asked side, the "expired"
// notice on the asking side).
func (m *AgentsModule) expireIdleSubscriptions(ctx context.Context, now time.Time) {
	due, err := m.msgs.NotifyExpiredTx(ctx, m.s.db.SQL(), now.Add(-m.s.cfg.Agents.IdleNoticeTTL()))
	if err != nil || len(due) == 0 {
		return
	}
	for _, orig := range due {
		var ok bool
		if err := m.s.db.WithTx(ctx, func(tx *sqlTx) error {
			var err error
			ok, err = m.msgs.MarkNotifiedTx(ctx, tx, orig.ID)
			return err
		}); err != nil || !ok || orig.FromSessionID == "" {
			continue
		}
		asker, err := m.s.SessionGet(ctx, orig.FromSessionID)
		if err != nil {
			continue
		}
		label := orig.ToSessionID
		if to, err := m.s.SessionGet(ctx, orig.ToSessionID); err == nil {
			label = handleOrID(to)
		}
		m.appendNotice(ctx, asker, messaging.NoticeContent{
			Kind: messaging.NoticeIdleExpired, MessageID: orig.ID, PeerSessionID: orig.ToSessionID, PeerLabel: label,
			Text: messaging.IdleExpiredLine(label),
		})
		// The model of the asking session learns it with its next turn.
		_ = m.s.holdNotice(ctx, asker.ID, messaging.NoticeIdleExpired, messaging.IdleExpiredText(label))
	}
}

func handleOrID(s *session.Session) string {
	if h := handleOf(s); h != "" {
		return h
	}
	return s.ID
}

// ---- expiry and cancellation ----

// expireDue moves undelivered messages past their expiry to expired, with
// message.expired in the recipient's log; sessionID "" sweeps every
// session.
func (m *AgentsModule) expireDue(ctx context.Context, sessionID string) {
	due, err := m.msgs.ExpiredDueTx(ctx, m.s.db.SQL(), sessionID, time.Now().UTC())
	if err != nil || len(due) == 0 {
		return
	}
	for _, msg := range due {
		m.endPending(ctx, msg, sqlite.MessageExpired, "expired", event.MessageExpired, nil)
	}
}

// endPending moves one pending message to a final undelivered state with
// its event (compare-and-set: false when it was no longer pending).
func (m *AgentsModule) endPending(ctx context.Context, msg *sqlite.SessionMessage, state, reason, typ string, extra map[string]any) bool {
	// The payload is serialised before the transaction runs: the count
	// after this message leaves the queue is computed up front (a send
	// racing with it may make it off by one; clients re-read counts).
	queued, err := m.msgs.PendingCountTx(ctx, m.s.db.SQL(), msg.ToSessionID)
	if err != nil {
		return false
	}
	if queued > 0 {
		queued--
	}
	pl := map[string]any{"message_id": msg.ID, "from_session_id": msg.FromSessionID, "queued_messages": queued}
	for k, v := range extra {
		pl[k] = v
	}
	_, err = m.s.events.Commit(ctx, msg.ToSessionID, func(tx *sqlTx) error {
		ok, err := m.msgs.MarkEndedTx(ctx, tx, msg.ID, state, reason)
		if err != nil {
			return err
		}
		if !ok {
			return errNoop
		}
		return nil
	}, NewEvent(typ, pl))
	if err != nil {
		if !errors.Is(err, errNoop) {
			m.s.log.Warn("messaging: end message", "message", msg.ID, "state", state, "err", err)
		}
		return false
	}
	return true
}

// expiryLoop sweeps expired messages periodically.
func (m *AgentsModule) expiryLoop() {
	defer m.wg.Done()
	// The shorter of the two waits sets the pace: an undelivered
	// message's, and an idle notice request's.
	ttl := m.s.cfg.Agents.IdleNoticeTTL()
	if mt := m.s.cfg.Agents.MessageTTL(); mt > 0 && mt < ttl {
		ttl = mt
	}
	every := ttl / 4
	if every > time.Minute {
		every = time.Minute
	}
	if every < 200*time.Millisecond {
		every = 200 * time.Millisecond
	}
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-t.C:
			m.expireDue(m.ctx, "")
			m.expireIdleSubscriptions(m.ctx, time.Now().UTC())
		}
	}
}

// MessageRecipient returns the recipient session of a message (the
// session session.cancel_message is authorized against).
func (m *AgentsModule) MessageRecipient(ctx context.Context, messageID string) (string, error) {
	msg, err := m.msgs.GetTx(ctx, m.s.db.SQL(), messageID)
	if errors.Is(err, sqlite.ErrNotFound) {
		return "", fmt.Errorf("%w: message %s", ErrNotFound, messageID)
	}
	if err != nil {
		return "", err
	}
	return msg.ToSessionID, nil
}

// CancelMessage withdraws a message that is still pending (state
// cancelled, message.cancelled in the recipient's log). A message that
// was already delivered, refused, expired or cancelled is a conflict.
func (m *AgentsModule) CancelMessage(ctx context.Context, messageID, clientID string) (MessageView, error) {
	msg, err := m.msgs.GetTx(ctx, m.s.db.SQL(), messageID)
	if errors.Is(err, sqlite.ErrNotFound) {
		return MessageView{}, fmt.Errorf("%w: message %s", ErrNotFound, messageID)
	}
	if err != nil {
		return MessageView{}, err
	}
	if msg.State != sqlite.MessagePending ||
		!m.endPending(ctx, msg, sqlite.MessageCancelled, "cancelled", event.MessageCancelled, map[string]any{"by_client_id": clientID}) {
		cur, _ := m.msgs.GetTx(ctx, m.s.db.SQL(), messageID)
		state := msg.State
		if cur != nil {
			state = cur.State
		}
		return MessageView{}, NewCodedError(-32002, "conflict", map[string]any{
			"reason": "not_pending", "detail": fmt.Sprintf("message %s is %s, not pending", messageID, state)})
	}
	cur, err := m.msgs.GetTx(ctx, m.s.db.SQL(), messageID)
	if err != nil {
		return MessageView{}, err
	}
	return viewOf(cur), nil
}

// ---- tool output ----

// readWarning is a Read result that is only the tool's own warning (an
// empty file, an offset past the end).
var readWarning = regexp.MustCompile(`^<system-reminder>Warning: the file exists but [^<>]*</system-reminder>$`)

// neutralizeToolOutput is an AfterToolCall hook: framing tags inside a
// tool's output (a file, a web page, a command's output) are made inert,
// with the harness note, before the model sees them (MSG-07). The task
// tool neutralises child results itself and the messaging tools only
// return daemon text.
func neutralizeToolOutput(_ context.Context, call *agent.ToolCallInfo, res *tools.Result) {
	switch call.Name {
	case builtin.SendMessageToolName, builtin.ListAgentsToolName, builtin.TaskToolName:
		return
	}
	if call.Name == "Read" && readWarning.MatchString(res.Output) {
		return // Read's own words, not the file's
	}
	if out, changed := messaging.NeutralizeOutput(res.Output); changed {
		res.Output = out
	}
}
