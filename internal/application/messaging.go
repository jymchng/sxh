package application

// Inter-session messaging (BE-E2, backend audit D16, plan D13). A message
// is DATA from another agent: it is stored, then delivered as an
// inbound_message item at the recipient's next tool-round boundary (or
// its next turn start), framed so the model never mistakes it for the
// user. Contract: docs/protocol/messaging.md.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/messaging"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// SendOptions is one message to send.
type SendOptions struct {
	// FromSessionID is the sending session ("" for a client relay).
	FromSessionID string
	// ToSessionID is the recipient (method form; exact id).
	ToSessionID string
	// To is the tool form target (parent, id or name), resolved against
	// the sender's tree and peers. Used when ToSessionID is empty.
	To   string
	Text string
	// Wake is nil when the sender did not say; the default then depends
	// on ViaTool (tool: wake, method: no wake).
	Wake           *bool
	IdempotencyKey string
	// ClientID labels a client relay.
	ClientID string
	// ViaTool marks a send from the send_message tool.
	ViaTool bool
	// FromTurnID is the sender's turn for a tool send ("" otherwise).
	FromTurnID string
}

// SendResult is what the sender is told.
type SendResult struct {
	MessageID       string `json:"message_id"`
	Outcome         string `json:"outcome"`
	ToSessionID     string `json:"to_session_id"`
	ToName          string `json:"to_name,omitempty"`
	RecipientStatus string `json:"recipient_status"`
	QueuedMessages  int    `json:"queued_messages"`
	TurnID          string `json:"turn_id,omitempty"`
	Replayed        bool   `json:"replayed,omitempty"`
}

// MessageView is one message as listed by session.messages.
type MessageView struct {
	MessageID       string     `json:"message_id"`
	FromSessionID   string     `json:"from_session_id"`
	FromLabel       string     `json:"from_label"`
	ToSessionID     string     `json:"to_session_id"`
	Relation        string     `json:"relation"`
	Text            string     `json:"text"`
	State           string     `json:"state"`
	Wake            bool       `json:"wake"`
	Hops            int        `json:"hops"`
	Outcome         string     `json:"outcome,omitempty"`
	Failure         string     `json:"failure,omitempty"`
	DeliveredTurnID string     `json:"delivered_turn_id,omitempty"`
	ItemID          string     `json:"item_id,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	DeliveredAt     *time.Time `json:"delivered_at,omitempty"`
}

func viewOf(m *sqlite.SessionMessage) MessageView {
	return MessageView{
		MessageID: m.ID, FromSessionID: m.FromSessionID, FromLabel: m.FromLabel, ToSessionID: m.ToSessionID,
		Relation: m.Relation, Text: m.Body, State: m.State, Wake: m.Wake, Hops: m.Hops, Outcome: m.Outcome,
		Failure: m.Failure, DeliveredTurnID: m.DeliveredTurnID, ItemID: m.ItemID,
		CreatedAt: m.CreatedAt, DeliveredAt: m.DeliveredAt,
	}
}

// RefusalError maps a refusal onto a protocol conflict (-32002) whose
// data carries the stable reason.
func RefusalError(r *messaging.Refusal) error {
	return NewCodedError(-32002, "conflict", map[string]any{"reason": r.Reason, "detail": r.Error()})
}

// AsRefusal reports whether err is a message refusal.
func AsRefusal(err error) (*messaging.Refusal, bool) { return messaging.AsRefusal(err) }

// SendMessage stores a message and decides its delivery (see
// docs/protocol/messaging.md §3, §5). A refusal is a *messaging.Refusal
// and stores nothing.
func (m *AgentsModule) SendMessage(ctx context.Context, o SendOptions) (*SendResult, error) {
	if err := messaging.ValidateBody(o.Text); err != nil {
		return nil, fmt.Errorf("%w: %v", errInvalid, err)
	}
	var from *session.Session
	if o.FromSessionID != "" {
		s, err := m.s.SessionGet(ctx, o.FromSessionID)
		if err != nil {
			return nil, err
		}
		from = s
	}
	toID := o.ToSessionID
	if toID == "" {
		if from == nil {
			return nil, fmt.Errorf("%w: to_session_id is required", errInvalid)
		}
		cands, err := m.addressable(ctx, from)
		if err != nil {
			return nil, err
		}
		c, err := messaging.Resolve(o.To, from.ID, cands)
		if r, ok := messaging.AsRefusal(err); ok && r.Reason == messaging.ReasonUnknownTarget && from.Name != "" &&
			strings.EqualFold(strings.TrimPrefix(strings.TrimSpace(o.To), "@"), from.Name) {
			return nil, messaging.Refuse(messaging.ReasonSelf, "%q is this session's own name; a session cannot message itself", from.Name)
		}
		if err != nil {
			return nil, err
		}
		toID = c.SessionID
	}
	if from != nil && toID == from.ID {
		return nil, messaging.Refuse(messaging.ReasonSelf, "a session cannot message itself")
	}
	to, err := m.s.SessionGet(ctx, toID)
	if err != nil {
		if o.ViaTool {
			return nil, messaging.Refuse(messaging.ReasonUnknownTarget, "no session %q", toID)
		}
		return nil, err
	}
	fromID := ""
	if from != nil {
		fromID = from.ID
	}

	// Idempotent replay: the first answer, nothing stored.
	if o.IdempotencyKey != "" {
		if prev, err := m.msgs.ByIdempotencyTx(ctx, m.s.db.SQL(), toID, fromID, o.IdempotencyKey); err == nil {
			return m.replayResult(ctx, prev, to), nil
		}
	}

	switch {
	case to.Status == session.Archived:
		return nil, messaging.Refuse(messaging.ReasonArchived, "session %s is archived", toID)
	case to.Status == session.Paused || to.Status.Terminal():
		return nil, messaging.Refuse(messaging.ReasonNotAccepting, "session %s is %s", toID, strings.ToLower(to.Status.String()))
	}
	run, _ := m.runs.GetRunTx(ctx, m.s.db.SQL(), toID)
	if from != nil && o.Wake == nil && run != nil && run.Status != sqlite.RunRunning && run.StoppedBy == StoppedByClient {
		return nil, messaging.Refuse(messaging.ReasonStopped,
			"%s was stopped by a user; it accepts agent messages again after a user sends it input, or pass wake explicitly", toID)
	}
	if from != nil && o.ViaTool && run != nil && m.resultUnread(ctx, run, from.ID, o.FromTurnID) {
		name := to.Name
		if name == "" {
			name = toID
		}
		return nil, messaging.Refuse(messaging.ReasonResultPending,
			"%s already finished (%s). Its result is in a completion notification queued for you, which starts your next turn. "+
				"Do not message it to ask for its status or result (that would resume it and notify you again); "+
				"end your turn to read the notification, and message it afterwards only to give it new work", name, run.Status)
	}
	queued, err := m.msgs.PendingCountTx(ctx, m.s.db.SQL(), toID)
	if err != nil {
		return nil, err
	}
	if limit := m.s.cfg.Agents.QueueCap(); queued >= limit {
		return nil, messaging.Refuse(messaging.ReasonQueueFull, "%s already has %d undelivered messages (agents.message_queue_cap=%d)", toID, queued, limit)
	}

	// Loop guard: a send by an agent extends the chain of agent messages
	// that led to the sender's current work; client input resets it.
	hops := 0
	if from != nil && o.ViaTool {
		hops = m.hopsOf(from.ID) + 1
		if limit := m.s.cfg.Agents.HopLimit(); hops > limit {
			return nil, messaging.Refuse(messaging.ReasonLoopGuard,
				"%d agent-to-agent messages followed each other without input from a user (agents.message_hop_limit=%d); "+
					"stop messaging and finish or report to the user", hops-1, limit)
		}
	}

	wake := o.ViaTool
	if o.Wake != nil {
		wake = *o.Wake
	}
	relation, label := messaging.RelationClient, messaging.CleanLabel(o.ClientID)
	if from != nil {
		relation = m.relationOf(ctx, from, to)
		label = messaging.CleanLabel(from.Name)
	}
	if label == "" {
		label = "client"
		if from != nil {
			label = from.ID
		}
	}
	msg := &sqlite.SessionMessage{
		ID: domain.NewID("msg"), FromSessionID: fromID, FromLabel: label, ToSessionID: toID,
		Relation: relation, Body: o.Text, State: sqlite.MessagePending, Wake: wake,
		IdempotencyKey: o.IdempotencyKey, Outcome: messaging.OutcomeQueued, CreatedAt: time.Now().UTC(), Hops: hops,
	}
	preview := messaging.Preview(o.Text)
	_, err = m.s.events.Commit(ctx, toID, func(tx *sqlTx) error {
		return m.msgs.InsertTx(ctx, tx, msg)
	}, NewEvent(event.MessageReceived, map[string]any{
		"message_id": msg.ID, "from_session_id": fromID, "from_label": label, "relation": relation,
		"preview": preview, "wake": wake, "queued_messages": queued + 1,
	}))
	if err != nil {
		if o.IdempotencyKey != "" && strings.Contains(err.Error(), "UNIQUE") {
			if prev, gerr := m.msgs.ByIdempotencyTx(ctx, m.s.db.SQL(), toID, fromID, o.IdempotencyKey); gerr == nil {
				return m.replayResult(ctx, prev, to), nil
			}
		}
		return nil, err
	}

	outcome, turnID := messaging.OutcomeQueued, ""
	if wake {
		started, resumed, tid := m.wakeRecipient(ctx, toID, msg.ID, fromID)
		if started {
			outcome, turnID = messaging.OutcomeStartedTurn, tid
			if resumed {
				outcome = messaging.OutcomeResumed
			}
		}
	}
	if err := m.s.db.WithTx(ctx, func(tx *sqlTx) error {
		return m.msgs.SetOutcomeTx(ctx, tx, msg.ID, outcome, turnID)
	}); err != nil {
		m.s.log.Warn("messaging: record outcome", "message", msg.ID, "err", err)
	}
	if from != nil {
		pl := map[string]any{"message_id": msg.ID, "to_session_id": toID, "outcome": outcome, "preview": preview, "wake": wake}
		if turnID != "" {
			pl["turn_id"] = turnID
		}
		if err := m.s.events.Durable(ctx, fromID, event.MessageSent, pl); err != nil {
			m.s.log.Warn("messaging: message.sent", "message", msg.ID, "err", err)
		}
	}
	res := &SendResult{MessageID: msg.ID, Outcome: outcome, ToSessionID: toID, ToName: to.Name, TurnID: turnID}
	res.QueuedMessages, _ = m.msgs.PendingCountTx(ctx, m.s.db.SQL(), toID)
	res.RecipientStatus = m.recipientStatus(ctx, toID)
	return res, nil
}

// resultUnread reports whether a finished background run's completion
// notification has not reached the parent model yet: the notification is
// still a queued turn of the parent, or the parent's calling turn started
// before the run finished (the notification is being queued). A message
// from the parent then would resume the child for a status ping and
// produce a second completion notice and an extra parent turn (AGENT-20,
// side-by-side 2026-12-03 row 11.3). A send from the notification turn of
// that child, or after it, is a real follow-up and resumes the child.
func (m *AgentsModule) resultUnread(ctx context.Context, run *sqlite.SubagentRun, parentID, callingTurnID string) bool {
	if run.ParentSessionID != parentID || !run.Background || run.Status == sqlite.RunRunning ||
		run.Status == sqlite.RunInterrupted || run.StoppedBy != "" || run.CompletedAt == nil {
		return false
	}
	db := m.s.db.SQL()
	if q, err := m.s.repos.Turns.QueuedBySessionTx(ctx, db, parentID); err == nil {
		for _, tr := range q {
			if isNoticeOf(tr, run.ChildSessionID) {
				return true
			}
		}
	}
	if callingTurnID == "" {
		return false
	}
	tr, err := m.s.repos.Turns.GetTx(ctx, db, callingTurnID)
	if err != nil || tr.StartedAt == nil || isNoticeOf(tr, run.ChildSessionID) {
		return false
	}
	if c, err := m.s.repos.Turns.GetTx(ctx, db, run.ChildTurnID); err == nil && c.Metadata[metaSource] == SourceUser {
		return false // a human ran the child: no notification is sent
	}
	return tr.StartedAt.Before(*run.CompletedAt)
}

// metaSource is the turn metadata key holding the input source.
const metaSource = "source"

// isNoticeOf reports whether tr is the completion-notification turn of
// the given child.
func isNoticeOf(tr *turn.Turn, childID string) bool {
	return tr.Metadata[MetaTrigger] == "task_notification" && tr.Metadata["child_session_id"] == childID
}

// errInvalid marks invalid parameters (mapped to invalid params).
var errInvalid = errors.New("invalid")

// IsInvalid reports a send rejected for invalid parameters.
func IsInvalid(err error) bool { return errors.Is(err, errInvalid) }

func (m *AgentsModule) replayResult(ctx context.Context, prev *sqlite.SessionMessage, to *session.Session) *SendResult {
	res := &SendResult{
		MessageID: prev.ID, Outcome: prev.Outcome, ToSessionID: prev.ToSessionID, ToName: to.Name,
		TurnID: prev.OutcomeTurnID, Replayed: true,
	}
	if res.Outcome == "" {
		res.Outcome = messaging.OutcomeQueued
	}
	res.QueuedMessages, _ = m.msgs.PendingCountTx(ctx, m.s.db.SQL(), prev.ToSessionID)
	res.RecipientStatus = m.recipientStatus(ctx, prev.ToSessionID)
	return res
}

// recipientStatus is running when a turn occupies the session, else the
// lowercase session status.
func (m *AgentsModule) recipientStatus(ctx context.Context, id string) string {
	sess, err := m.s.SessionGet(ctx, id)
	if err != nil {
		return ""
	}
	if m.activeTurnOf(ctx, sess) != nil {
		return "running"
	}
	return strings.ToLower(sess.Status.String())
}

func (m *AgentsModule) activeTurnOf(ctx context.Context, sess *session.Session) *turn.Turn {
	if sess.CurrentTurnID == "" {
		return nil
	}
	tr, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), sess.CurrentTurnID)
	if err != nil || !tr.Status.Active() {
		return nil
	}
	return tr
}

func (m *AgentsModule) wakeLock(sessionID string) *sync.Mutex {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.wakeLocks[sessionID]
	if l == nil {
		l = &sync.Mutex{}
		m.wakeLocks[sessionID] = l
	}
	return l
}

// wakeRecipient starts a turn on an idle recipient so its pending
// messages are delivered. A running recipient, or one with queued turns,
// reads them at its next boundary or turn start instead (and a turn that
// ends with wake messages still pending gets a follow-up, see
// wakeIfPending). The decision is serialised per recipient.
func (m *AgentsModule) wakeRecipient(ctx context.Context, toID, messageID, fromID string) (started, resumed bool, turnID string) {
	l := m.wakeLock(toID)
	l.Lock()
	defer l.Unlock()
	sess, err := m.s.SessionGet(ctx, toID)
	if err != nil || sess.Status == session.Paused || sess.Status.Terminal() || m.activeTurnOf(ctx, sess) != nil {
		return false, false, ""
	}
	if q, err := m.s.repos.Turns.QueuedBySessionTx(ctx, m.s.db.SQL(), toID); err != nil || len(q) > 0 {
		return false, false, ""
	}
	if run, err := m.runs.GetRunTx(ctx, m.s.db.SQL(), toID); err == nil && run.Status != sqlite.RunRunning {
		resumed = true
	}
	meta := map[string]string{MetaTrigger: "message_wake"}
	if messageID != "" {
		meta["message_id"] = messageID
	}
	if fromID != "" {
		meta["from_session_id"] = fromID
	}
	tr, err := m.s.EnqueueInput(ctx, toID, messaging.WakeInput, SourceMessage, meta)
	if err != nil {
		m.s.log.Warn("messaging: wake", "session", toID, "err", err)
		return false, false, ""
	}
	return true, resumed, tr.ID
}

// wakeIfPending starts a follow-up turn for wake messages that are still
// pending after the recipient's turn ended (they arrived after its last
// model call).
func (m *AgentsModule) wakeIfPending(ctx context.Context, sessionID string) {
	n, err := m.msgs.PendingWakeCountTx(ctx, m.s.db.SQL(), sessionID)
	if err != nil || n == 0 || m.s.ShuttingDown() {
		return
	}
	m.wakeRecipient(ctx, sessionID, "", "")
}

// relationOf returns the sender as seen by the recipient.
func (m *AgentsModule) relationOf(ctx context.Context, from, to *session.Session) string {
	switch {
	case to.Kind == session.KindSubagent && to.ParentSessionID == from.ID:
		return messaging.RelationParent
	case from.Kind == session.KindSubagent && from.ParentSessionID == to.ID:
		return messaging.RelationChild
	case m.rootOf(ctx, from.ID) == m.rootOf(ctx, to.ID):
		return messaging.RelationTree
	}
	return messaging.RelationPeer
}

// addressable lists the sessions a session's send_message tool can
// address: its session tree (root and every subagent descendant) plus
// the allow-listed peers, without itself. Relation is the candidate as
// seen by the sender.
func (m *AgentsModule) addressable(ctx context.Context, from *session.Session) ([]messaging.Candidate, error) {
	root := m.rootOf(ctx, from.ID)
	members := []*session.Session{}
	if root != from.ID {
		if r, err := m.s.SessionGet(ctx, root); err == nil {
			members = append(members, r)
		}
	}
	desc, err := m.descendants(ctx, root)
	if err != nil {
		return nil, err
	}
	members = append(members, desc...)
	seen := map[string]bool{from.ID: true}
	var out []messaging.Candidate
	for _, s := range members {
		if seen[s.ID] || s.Status == session.Archived {
			continue
		}
		seen[s.ID] = true
		rel := messaging.RelationTree
		switch {
		case s.ID == from.ParentSessionID && from.Kind == session.KindSubagent:
			rel = messaging.RelationParent
		case s.ParentSessionID == from.ID && s.Kind == session.KindSubagent:
			rel = messaging.RelationChild
		}
		out = append(out, messaging.Candidate{SessionID: s.ID, Name: s.Name, Relation: rel})
	}
	for _, id := range splitIDs(from.Config[ConfigMessagePeers]) {
		if seen[id] {
			continue
		}
		s, err := m.s.SessionGet(ctx, id)
		if err != nil || s.Status == session.Archived {
			continue
		}
		seen[id] = true
		out = append(out, messaging.Candidate{SessionID: s.ID, Name: s.Name, Relation: messaging.RelationPeer})
	}
	return out, nil
}

// Addressable reports whether toID is in fromID's tree or message_peers,
// i.e. whether fromID's send_message tool could address it.
func (m *AgentsModule) Addressable(ctx context.Context, fromID, toID string) (bool, error) {
	from, err := m.s.SessionGet(ctx, fromID)
	if err != nil {
		return false, err
	}
	cands, err := m.addressable(ctx, from)
	if err != nil {
		return false, err
	}
	for _, c := range cands {
		if c.SessionID == toID {
			return true, nil
		}
	}
	return false, nil
}

func splitIDs(raw string) []string {
	var out []string
	for _, p := range strings.Split(raw, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// validatePeers checks session.configure message_peers: existing session
// ids, not the session itself.
func (m *AgentsModule) validatePeers(ctx context.Context, c ConfigCheck) error {
	ids := splitIDs(c.Value)
	if len(ids) > 64 {
		return fmt.Errorf("message_peers: at most 64 sessions")
	}
	for _, id := range ids {
		if c.Session != nil && id == c.Session.ID {
			return fmt.Errorf("message_peers: a session cannot list itself")
		}
		if _, err := m.s.SessionGet(ctx, id); err != nil {
			return fmt.Errorf("message_peers: unknown session %q", id)
		}
	}
	return nil
}

// sendFromTool implements the send_message tool.
func (m *AgentsModule) sendFromTool(ctx context.Context, req builtin.SendRequest) (tools.Result, error) {
	cc, ok := tools.CallFrom(ctx)
	if !ok || cc.SessionID == "" {
		return tools.Result{Output: "message refused: no calling session", IsError: true}, nil
	}
	res, err := m.SendMessage(ctx, SendOptions{FromSessionID: cc.SessionID, To: req.To, Text: req.Text, Wake: req.Wake, ViaTool: true, FromTurnID: cc.TurnID})
	if err != nil {
		if r, ok := messaging.AsRefusal(err); ok {
			return tools.Result{Output: r.Error(), IsError: true, Data: map[string]any{"reason": r.Reason}}, nil
		}
		if IsInvalid(err) {
			return tools.Result{Output: "message refused: invalid: " + strings.TrimPrefix(err.Error(), "invalid: "), IsError: true}, nil
		}
		return tools.Result{}, err
	}
	name := res.ToName
	if name == "" {
		name = res.ToSessionID
	}
	data := map[string]any{}
	raw, _ := json.Marshal(res)
	_ = json.Unmarshal(raw, &data)
	return tools.Result{Output: messaging.ResultText(res.Outcome, name, res.QueuedMessages), Data: data}, nil
}

// listFromTool implements the list_agents tool.
func (m *AgentsModule) listFromTool(ctx context.Context) (tools.Result, error) {
	cc, ok := tools.CallFrom(ctx)
	if !ok || cc.SessionID == "" {
		return tools.Result{Output: "list_agents: no calling session", IsError: true}, nil
	}
	p, err := m.Peers(ctx, cc.SessionID)
	if err != nil {
		return tools.Result{}, err
	}
	var b strings.Builder
	line := func(e Peer) {
		name := messaging.CleanLabel(e.Name)
		if name == "" {
			name = "(unnamed)"
		}
		fmt.Fprintf(&b, "- %s %q, %s, %s", e.SessionID, name, e.Relation, e.Status)
		if e.Description != "" {
			fmt.Fprintf(&b, ", task: %s", messaging.Preview(e.Description))
		}
		if e.QueuedMessages > 0 {
			fmt.Fprintf(&b, ", %d undelivered messages", e.QueuedMessages)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "You are %s %q. Sessions you can message (send_message to: session id, name, or \"parent\"):\n", p.Self.SessionID, messaging.CleanLabel(p.Self.Name))
	n := 0
	if p.Parent != nil {
		line(*p.Parent)
		n++
	}
	for _, list := range [][]Peer{p.Children, p.Tree, p.Peers} {
		for _, e := range list {
			line(e)
			n++
		}
	}
	if n == 0 {
		b.WriteString("(none: this session has no parent, subagents, tree members or allow-listed peers)\n")
	}
	data := map[string]any{}
	raw, _ := json.Marshal(p)
	_ = json.Unmarshal(raw, &data)
	return tools.Result{Output: strings.TrimRight(b.String(), "\n"), Data: data}, nil
}

// ---- delivery ----

// inboundContent is the content of an inbound_message item.
type inboundContent struct {
	MessageID     string `json:"message_id"`
	FromSessionID string `json:"from_session_id,omitempty"`
	FromLabel     string `json:"from_label,omitempty"`
	Relation      string `json:"relation"`
	Text          string `json:"text"`
	SentAt        string `json:"sent_at"`
}

// DeliverAtBoundary moves a session's pending messages to delivered, one
// transaction each (compare-and-set on the row, the inbound_message item,
// message.delivered and message.created), in send order. It runs at a
// tool-round boundary (atBoundary): after every tool result of the
// previous round is stored, never between a tool call and its result. Errors are logged and
// leave the messages pending (a delivery problem never fails the turn).
func (m *AgentsModule) DeliverAtBoundary(ctx context.Context, sessionID, turnID string) ([]providers.Message, error) {
	pending, err := m.msgs.PendingForTx(ctx, m.s.db.SQL(), sessionID)
	if err != nil || len(pending) == 0 {
		if err != nil {
			m.s.log.Warn("messaging: pending", "session", sessionID, "err", err)
		}
		return nil, nil
	}
	var out []providers.Message
	for i, msg := range pending {
		content := inboundContent{
			MessageID: msg.ID, FromSessionID: msg.FromSessionID, FromLabel: msg.FromLabel,
			Relation: msg.Relation, Text: msg.Body, SentAt: msg.CreatedAt.Format(time.RFC3339Nano),
		}
		raw, _ := json.Marshal(content)
		item, err := conversation.New(sessionID, turnID, conversation.InboundMessage, raw)
		if err != nil {
			continue
		}
		remaining := len(pending) - i - 1
		_, err = m.s.events.Commit(ctx, sessionID, func(tx *sqlTx) error {
			ok, err := m.msgs.MarkDeliveredTx(ctx, tx, msg.ID, turnID, item.ID, time.Now().UTC())
			if err != nil {
				return err
			}
			if !ok {
				return errNoop
			}
			return m.s.repos.Items.AppendTx(ctx, tx, item)
		}, NewEvent(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": turnID, "type": string(item.Type)}),
			NewEvent(event.MessageDelivered, map[string]any{
				"message_id": msg.ID, "from_session_id": msg.FromSessionID, "turn_id": turnID,
				"item_id": item.ID, "queued_messages": remaining,
			}))
		if errors.Is(err, errNoop) {
			continue
		}
		if err != nil {
			m.s.log.Warn("messaging: deliver", "message", msg.ID, "err", err)
			break
		}
		m.raiseHops(sessionID, msg.Hops)
		out = append(out, frameMessage(content))
	}
	return out, nil
}

// ---- loop guard ----

func (m *AgentsModule) hopsOf(sessionID string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.hops[sessionID]
}

func (m *AgentsModule) raiseHops(sessionID string, n int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if n > m.hops[sessionID] {
		m.hops[sessionID] = n
	}
}

func (m *AgentsModule) resetHops(sessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.hops, sessionID)
}

func frameMessage(c inboundContent) providers.Message {
	return providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: messaging.Frame(messaging.Envelope{
		MessageID: c.MessageID, FromSessionID: c.FromSessionID, FromLabel: c.FromLabel, Relation: c.Relation, Body: c.Text,
	})}}}
}

// mapInboundMessage renders a stored inbound_message item for the model.
func mapInboundMessage(it conversation.Item) ([]providers.Message, bool) {
	var c inboundContent
	if it.Decode(&c) != nil || c.Text == "" {
		return nil, false
	}
	return []providers.Message{frameMessage(c)}, true
}

// atBoundary is the module's AtToolRoundBoundary hook. Module hooks run
// after the core steering hook, so at a boundary steered input comes
// first, then messages. DeliverAtBoundary persists each message as an
// inbound_message item before it is returned, as the hook contract
// requires (a history rebuild after compaction keeps them).
func (m *AgentsModule) atBoundary(ctx context.Context, cs *agent.CallState) ([]providers.Message, error) {
	return m.DeliverAtBoundary(ctx, cs.SessionID, cs.TurnID)
}

// onArchived fails the pending messages of an archived session.
func (m *AgentsModule) onArchived(ctx context.Context, env events.Envelope) {
	pending, err := m.msgs.PendingForTx(ctx, m.s.db.SQL(), env.SessionID)
	if err != nil {
		return
	}
	for i, msg := range pending {
		_, err := m.s.events.Commit(ctx, env.SessionID, func(tx *sqlTx) error {
			ok, err := m.msgs.MarkFailedTx(ctx, tx, msg.ID, messaging.ReasonArchived)
			if err != nil {
				return err
			}
			if !ok {
				return errNoop
			}
			return nil
		}, NewEvent(event.MessageFailed, map[string]any{
			"message_id": msg.ID, "reason": messaging.ReasonArchived, "queued_messages": len(pending) - i - 1,
		}))
		if err != nil && !errors.Is(err, errNoop) {
			m.s.log.Warn("messaging: fail on archive", "message", msg.ID, "err", err)
		}
	}
}

// ---- reads ----

// Messages lists a session's inbox (default) or sent messages, newest
// first, plus its undelivered count.
func (m *AgentsModule) Messages(ctx context.Context, sessionID, direction, state string, limit int) ([]MessageView, int, error) {
	if _, err := m.s.SessionGet(ctx, sessionID); err != nil {
		return nil, 0, err
	}
	f := sqlite.MessageFilter{State: state, Limit: limit}
	switch direction {
	case "", "inbox":
		f.ToSessionID = sessionID
	case "sent":
		f.FromSessionID = sessionID
	default:
		return nil, 0, fmt.Errorf("%w: direction must be inbox or sent", errInvalid)
	}
	switch state {
	case "", sqlite.MessagePending, sqlite.MessageDelivered, sqlite.MessageFailed:
	default:
		return nil, 0, fmt.Errorf("%w: state must be pending, delivered or failed", errInvalid)
	}
	if f.Limit <= 0 || f.Limit > 500 {
		f.Limit = 100
	}
	rows, err := m.msgs.ListTx(ctx, m.s.db.SQL(), f)
	if err != nil {
		return nil, 0, err
	}
	out := make([]MessageView, 0, len(rows))
	for _, r := range rows {
		out = append(out, viewOf(r))
	}
	n, err := m.msgs.PendingCountTx(ctx, m.s.db.SQL(), sessionID)
	return out, n, err
}
