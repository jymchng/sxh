package application

// Inter-session messaging (BE-E2, backend audit D16, plan D13). A message
// is DATA from another agent: it is stored, then delivered as an
// inbound_message item at the recipient's next tool-round boundary (or
// its next turn start), framed so the model never mistakes it for the
// user. Contract: docs/protocol/messaging.md.

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/sxh-io/sxh/internal/settings"
	"path/filepath"
	"regexp"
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
	// To is a target string (parent, main, an id, a handle, a handle
	// prefix, a title or "@reply"), resolved against the sender's tree and
	// peers. Used when ToSessionID is empty. "children" is handled by
	// SendToChildren.
	To   string
	Text string
	// Kind is text (default) or task; notices are written by the daemon.
	Kind string
	// Summary is the sender's short label for previews (optional).
	Summary string
	// InReplyTo is the id of the message this one answers (set by
	// "@reply" when empty).
	InReplyTo string
	// NotifyWhenIdle asks the recipient for one idle notice (MSG-19).
	NotifyWhenIdle bool
	// Wake is nil when the sender did not say; the default then depends
	// on ViaTool (tool: wake, method: no wake).
	Wake           *bool
	IdempotencyKey string
	// ClientID labels a client relay.
	ClientID string
	// ViaTool marks a send from the SendMessage tool.
	ViaTool bool
	// FromTurnID is the sender's turn for a tool send ("" otherwise).
	FromTurnID string

	// await: the sender waits for the subagent this message resumes
	// (agents_resumewait.go).
	await bool
	// notice marks a daemon-written idle notice (kind notice; counted by
	// the loop guard like a tool send).
	notice bool
}

// SendResult is what the sender is told.
type SendResult struct {
	MessageID       string `json:"message_id"`
	Outcome         string `json:"outcome"`
	ToSessionID     string `json:"to_session_id"`
	ToName          string `json:"to_name,omitempty"`
	ToHandle        string `json:"to_handle,omitempty"`
	RecipientStatus string `json:"recipient_status"`
	QueuedMessages  int    `json:"queued_messages"`
	TurnID          string `json:"turn_id,omitempty"`
	InReplyTo       string `json:"in_reply_to,omitempty"`
	Replayed        bool   `json:"replayed,omitempty"`
	// Duplicate: an identical message of the same sender was still
	// waiting; it is answered instead of storing a second one.
	Duplicate bool `json:"duplicate,omitempty"`
	// Remote names the remote daemon the message was handed to: the
	// recipient is a running remote agent (REMOTE-19).
	Remote string `json:"remote,omitempty"`
}

// MessageView is one message as listed by session.messages.
type MessageView struct {
	MessageID       string     `json:"message_id"`
	FromSessionID   string     `json:"from_session_id"`
	FromLabel       string     `json:"from_label"`
	ToSessionID     string     `json:"to_session_id"`
	Relation        string     `json:"relation"`
	Kind            string     `json:"kind"`
	Text            string     `json:"text"`
	Summary         string     `json:"summary,omitempty"`
	InReplyTo       string     `json:"in_reply_to,omitempty"`
	State           string     `json:"state"`
	Wake            bool       `json:"wake"`
	NotifyWhenIdle  bool       `json:"notify_when_idle,omitempty"`
	Hops            int        `json:"hops"`
	Outcome         string     `json:"outcome,omitempty"`
	Failure         string     `json:"failure,omitempty"`
	DeliveredTurnID string     `json:"delivered_turn_id,omitempty"`
	DeliveredRound  int        `json:"delivered_round,omitempty"`
	ItemID          string     `json:"item_id,omitempty"`
	CreatedAt       time.Time  `json:"created_at"`
	DeliveredAt     *time.Time `json:"delivered_at,omitempty"`
	ExpiresAt       *time.Time `json:"expires_at,omitempty"`
}

func viewOf(m *sqlite.SessionMessage) MessageView {
	kind := m.Kind
	if kind == "" {
		kind = messaging.KindText
	}
	return MessageView{
		MessageID: m.ID, FromSessionID: m.FromSessionID, FromLabel: m.FromLabel, ToSessionID: m.ToSessionID,
		Relation: m.Relation, Kind: kind, Text: m.Body, Summary: m.Summary, InReplyTo: m.InReplyTo,
		State: m.State, Wake: m.Wake, NotifyWhenIdle: m.Notify != 0, Hops: m.Hops, Outcome: m.Outcome,
		Failure: m.Failure, DeliveredTurnID: m.DeliveredTurnID, DeliveredRound: m.DeliveredRound, ItemID: m.ItemID,
		CreatedAt: m.CreatedAt, DeliveredAt: m.DeliveredAt, ExpiresAt: m.ExpiresAt,
	}
}

// RefusalError maps a refusal onto a protocol conflict (-32002) whose
// data carries the stable reason.
func RefusalError(r *messaging.Refusal) error {
	return NewCodedError(-32002, "conflict", map[string]any{"reason": r.Reason, "detail": r.Error()})
}

// AsRefusal reports whether err is a message refusal.
func AsRefusal(err error) (*messaging.Refusal, bool) { return messaging.AsRefusal(err) }

// ConfigHandle is the session config key holding a session's messaging
// handle (unique among live sessions; a slug of the title when unset).
const ConfigHandle = "handle"

// handleOf is a session's messaging handle: its configured handle, else
// a slug of its title. A session nobody named (its title is the default
// `<folder>-<MMDD-HHMM>`) gets Claude Code's derived name instead:
// `<folder>-<two hex digits>` (2.1.358 live: `/list-agents` in a folder
// `zqparity` says `This session: zqparity-e4 [15f702]`, and
// sessions/<pid>.json has `"name":"zqparity-e4","nameSource":"derived"`;
// the digits could not be traced to the session id, the pid or the ids
// of .claude.json). sxh takes them from the session id, or from the
// first session of a chain of /clears, so the name stays over a /clear
// as it does there.
func handleOf(s *session.Session) string {
	if h := s.Config[ConfigHandle]; h != "" {
		return h
	}
	if base, ok := defaultNamed(s); ok {
		seed := s.Metadata[session.MetaPeerSeed]
		if seed == "" {
			seed = s.ID
		}
		sum := sha256.Sum256([]byte(seed))
		if h := messaging.Slug(base + "-" + hex.EncodeToString(sum[:1])); messaging.ValidHandle(h) == nil {
			return h
		}
	}
	return messaging.Slug(s.Name)
}

// defaultNamed reports a session whose title is the one a client gives
// a session nobody named, `<folder>-<MMDD-HHMM>`
// (daemonlink.DefaultSessionName), and that folder name.
func defaultNamed(s *session.Session) (string, bool) {
	if s.Metadata[session.MetaNameSource] == session.NameSourceUser || s.WorkspacePath == "" {
		return "", false
	}
	base := filepath.Base(filepath.Clean(s.WorkspacePath))
	rest, ok := strings.CutPrefix(s.Name, base+"-")
	if !ok || base == "" || len(rest) != len("0102-1504") || rest[4] != '-' {
		return "", false
	}
	for i, c := range rest {
		if i != 4 && (c < '0' || c > '9') {
			return "", false
		}
	}
	return base, true
}

// validateHandle checks session.configure handle: well formed and not
// used by another live session ("" clears it).
func (m *AgentsModule) validateHandle(ctx context.Context, c ConfigCheck) error {
	if c.Value == "" {
		return nil
	}
	if err := messaging.ValidHandle(c.Value); err != nil {
		return fmt.Errorf("handle: %v", err)
	}
	list, err := m.s.repos.Sessions.ListFilteredTx(ctx, m.s.db.SQL(), sqlite.SessionFilter{})
	if err != nil {
		return err
	}
	for _, s := range list {
		if s.Status == session.Archived || (c.Session != nil && s.ID == c.Session.ID) {
			continue
		}
		if s.Config[ConfigHandle] == c.Value {
			return fmt.Errorf("handle: %q is used by session %s", c.Value, s.ID)
		}
	}
	return nil
}

// refusedKeep is how many refused rows a recipient's inbox keeps.
const refusedKeep = 100

// SendMessage stores a message and decides its delivery (see
// docs/protocol/messaging.md §3, §5). A refusal is a *messaging.Refusal;
// a refusal against a known recipient (other than the sender itself and
// an archived session) is recorded as a `refused` row with
// message.refused in the recipient's log, and has no other effect.
func (m *AgentsModule) SendMessage(ctx context.Context, o SendOptions) (*SendResult, error) {
	// A notify_when_idle request of a session may come without a message
	// (subscribeIdle).
	pure := o.NotifyWhenIdle && o.FromSessionID != "" && strings.TrimSpace(o.Text) == ""
	if err := messaging.ValidateBodyMax(o.Text, m.s.cfg.Agents.MaxBytes()); err != nil && !pure {
		return nil, fmt.Errorf("%w: %v", errInvalid, err)
	}
	kind := messaging.KindNotice
	if !o.notice {
		k, err := messaging.ValidKind(o.Kind)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errInvalid, err)
		}
		kind = k
	}
	summary := messaging.Preview(o.Summary)
	var from *session.Session
	if o.FromSessionID != "" {
		s, err := m.s.SessionGet(ctx, o.FromSessionID)
		if err != nil {
			return nil, err
		}
		from = s
	}
	fromID := ""
	if from != nil {
		fromID = from.ID
	}
	toID := o.ToSessionID
	inReplyTo := o.InReplyTo
	if toID == "" {
		if from == nil {
			return nil, fmt.Errorf("%w: to_session_id is required", errInvalid)
		}
		switch messaging.TargetKeyword(o.To) {
		case messaging.TargetChildren:
			return nil, fmt.Errorf("%w: \"children\" addresses several sessions; use SendToChildren", errInvalid)
		case messaging.TargetReply:
			orig, err := m.replyTarget(ctx, from.ID, inReplyTo)
			if err != nil {
				return nil, err
			}
			inReplyTo = orig.ID
			if orig.FromSessionID == "" {
				return m.answerClient(ctx, from, orig, o, kind, summary)
			}
			toID = orig.FromSessionID
		default:
			cands, err := m.addressable(ctx, from)
			if err != nil {
				return nil, err
			}
			c, err := messaging.Resolve(o.To, from.ID, cands)
			if r, ok := messaging.AsRefusal(err); ok && r.Reason == messaging.ReasonAmbiguousTarget {
				// Several sessions of that name: the one a client has
				// open is meant (Claude Code 2.1.358, live: a session
				// that ended is not reachable, and a new one started
				// under its name gets the message).
				if open := m.openOnly(ctx, cands); len(open) < len(cands) {
					if c2, err2 := messaging.Resolve(o.To, from.ID, open); err2 == nil {
						c, err = c2, nil
					}
				}
			}
			if r, ok := messaging.AsRefusal(err); ok && r.Reason == messaging.ReasonUnknownTarget && from.Name != "" {
				t := strings.TrimPrefix(strings.TrimSpace(o.To), "@")
				self := strings.EqualFold(t, from.Name) || t == handleOf(from)
				if self && from.Kind == session.KindSubagent {
					// A subagent's message to its own name reaches it at its
					// next tool round (Claude Code 2.1.354, live, zfj_slow).
					c, err = messaging.Candidate{SessionID: from.ID}, nil
				} else if id := m.remoteChildBySession(ctx, cands, t); id != "" {
					c, err = messaging.Candidate{SessionID: id}, nil
				} else if self {
					return nil, messaging.Refuse(messaging.ReasonSelf, "%q is this session's own name; a session cannot message itself", t)
				}
			}
			if err != nil {
				return nil, err
			}
			toID = c.SessionID
		}
	}
	if from != nil && toID == from.ID && from.Kind != session.KindSubagent {
		return nil, messaging.Refuse(messaging.ReasonSelf, "a session cannot message itself")
	}
	if from != nil {
		toID = m.forkCopyOf(ctx, from.ID, toID)
	}
	to, err := m.s.SessionGet(ctx, toID)
	if err != nil {
		if o.ViaTool {
			return nil, messaging.Refuse(messaging.ReasonUnknownTarget, "no session %q", toID)
		}
		return nil, err
	}
	if inReplyTo != "" && inReplyTo != o.InReplyTo {
		// set by @reply: already checked
	} else if inReplyTo != "" {
		if err := m.checkInReplyTo(ctx, inReplyTo, fromID, toID); err != nil {
			return nil, err
		}
	}

	// Idempotent replay: the first answer, nothing stored.
	if o.IdempotencyKey != "" {
		if prev, err := m.msgs.ByIdempotencyTx(ctx, m.s.db.SQL(), toID, fromID, o.IdempotencyKey); err == nil {
			return m.replayResult(ctx, prev, to), nil
		}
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
		Relation: relation, Body: o.Text, Kind: kind, Summary: summary, InReplyTo: inReplyTo,
		IdempotencyKey: o.IdempotencyKey, CreatedAt: time.Now().UTC(),
	}
	if o.NotifyWhenIdle {
		msg.Notify = sqlite.NotifyRequested
	}
	refuse := func(r *messaging.Refusal) (*SendResult, error) {
		m.recordRefusal(ctx, msg, r)
		return nil, r
	}

	switch {
	case to.Status == session.Archived:
		return nil, messaging.Refuse(messaging.ReasonArchived, "session %s is archived", toID)
	case to.Status == session.Paused || to.Status.Terminal() || to.Closed():
		return refuse(messaging.Refuse(messaging.ReasonNotAccepting, "session %s is %s", toID, strings.ToLower(to.Status.String())))
	}
	// crossSessionInbound (Claude Code's setting of the receiving
	// session): refuse opts it out of messages from the user's other
	// sessions, hold parks them without letting the model act (queued,
	// never waking it). Unset and accept deliver (owner decision D13).
	held := false
	if from != nil && relation == messaging.RelationOther {
		if snap := m.s.sessionSettings(ctx, to.ID, to.WorkspacePath); snap != nil {
			switch v, _ := snap.String(settings.KeyCrossSession); v {
			case "refuse":
				return refuse(messaging.Refuse(messaging.ReasonNotAccepting,
					"session %s does not accept messages from other sessions (crossSessionInbound: refuse)", toID))
			case "hold":
				// "Always deliver in this session" lets them through.
				held = to.Config[ConfigAlwaysDeliver] == ""
			}
		}
	}
	if pure {
		return m.subscribeIdle(ctx, to, msg)
	}
	run, _ := m.runs.GetRunTx(ctx, m.s.db.SQL(), toID)
	remote := isRemoteChild(to)
	if remote && (run == nil || run.Status != sqlite.RunRunning) {
		return refuse(messaging.Refuse(messaging.ReasonNotAccepting, "%s", remoteTurnRefusal(to))) // REMOTE-13
	}
	if from != nil && o.Wake == nil && run != nil && run.Status != sqlite.RunRunning && run.StoppedBy == StoppedByClient {
		return refuse(messaging.Refuse(messaging.ReasonStopped,
			"%s was stopped by a user; it accepts agent messages again after a user sends it input, or pass wake explicitly", toID))
	}
	// Only a send that would wake the finished child (a resume with a
	// second completion notice) is refused; wake: false just queues it.
	if from != nil && o.ViaTool && (o.Wake == nil || *o.Wake) && run != nil && m.resultUnread(ctx, run, from.ID, o.FromTurnID) {
		name := to.Name
		if name == "" {
			name = toID
		}
		return refuse(messaging.Refuse(messaging.ReasonResultPending,
			"%s already finished (%s). Its result is in a completion notification queued for you, which starts your next turn. "+
				"Do not message it to ask for its status or result (that would resume it and notify you again); "+
				"end your turn to read the notification, and message it afterwards only to give it new work", name, run.Status))
	}
	now := msg.CreatedAt
	// Duplicate suppression: the same text from the same sender still
	// waiting for this recipient is answered with the first message.
	if win := m.s.cfg.Agents.DedupeWindow(); win > 0 {
		if prev, err := m.msgs.PendingDuplicateTx(ctx, m.s.db.SQL(), fromID, label, toID, o.Text, now.Add(-win)); err == nil {
			res := m.replayResult(ctx, prev, to)
			res.Replayed, res.Duplicate = false, true
			return res, nil
		}
	}
	queued, err := m.msgs.PendingCountTx(ctx, m.s.db.SQL(), toID)
	if err != nil {
		return nil, err
	}
	if limit := m.s.cfg.Agents.QueueCap(); queued >= limit {
		return refuse(messaging.Refuse(messaging.ReasonQueueFull, "%s already has %d undelivered messages (agents.message_queue_cap=%d)", toID, queued, limit))
	}
	if burst := m.s.cfg.Agents.Burst(); burst > 0 {
		n, err := m.msgs.PairCountSinceTx(ctx, m.s.db.SQL(), fromID, label, toID, now.Add(-time.Minute))
		if err != nil {
			return nil, err
		}
		if n >= burst {
			return refuse(messaging.Refuse(messaging.ReasonBurst,
				"%d messages to %s in the last minute (agents.message_burst=%d); wait for an answer before sending more", n, toID, burst))
		}
	}

	// Loop guard: a send by an agent extends the chain of agent messages
	// that led to the sender's current work; client input resets it.
	hops := 0
	if from != nil && (o.ViaTool || o.notice) {
		hops = m.hopsOf(from.ID) + 1
		if limit := m.s.cfg.Agents.HopLimit(); hops > limit {
			r := messaging.Refuse(messaging.ReasonLoopGuard,
				"%d agent-to-agent messages followed each other without input from a user (agents.message_hop_limit=%d); "+
					"stop messaging and finish or report to the user", hops-1, limit)
			msg.Hops = hops
			m.recordRefusal(ctx, msg, r)
			m.loopGuardNotice(ctx, to, msg, hops-1)
			return nil, r
		}
	}

	if remote {
		return m.sendToRemote(ctx, to, msg, hops, refuse)
	}

	wake := o.ViaTool || o.notice
	if o.Wake != nil {
		wake = *o.Wake
	}
	if held {
		wake = false
	}
	msg.State, msg.Wake, msg.Hops, msg.Outcome = sqlite.MessagePending, wake, hops, messaging.OutcomeQueued
	if ttl := m.s.cfg.Agents.MessageTTL(); ttl > 0 {
		exp := now.Add(ttl)
		msg.ExpiresAt = &exp
	}
	preview := messaging.Preview(o.Text)
	received := map[string]any{
		"message_id": msg.ID, "from_session_id": fromID, "from_label": label, "relation": relation,
		"preview": preview, "wake": wake, "queued_messages": queued + 1, "kind": kind,
	}
	addMsgFields(received, msg)
	_, err = m.s.events.Commit(ctx, toID, func(tx *sqlTx) error {
		return m.msgs.InsertTx(ctx, tx, msg)
	}, NewEvent(event.MessageReceived, received))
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
		started, resumed, tid := m.wakeRecipient(ctx, toID, msg.ID, fromID, o.await)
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
		pl := map[string]any{"message_id": msg.ID, "to_session_id": toID, "outcome": outcome, "preview": preview, "wake": wake, "kind": kind}
		addMsgFields(pl, msg)
		if turnID != "" {
			pl["turn_id"] = turnID
		}
		if err := m.s.events.Durable(ctx, fromID, event.MessageSent, pl); err != nil {
			m.s.log.Warn("messaging: message.sent", "message", msg.ID, "err", err)
		}
	}
	res := &SendResult{MessageID: msg.ID, Outcome: outcome, ToSessionID: toID, ToName: to.Name, ToHandle: handleOf(to),
		TurnID: turnID, InReplyTo: inReplyTo}
	res.QueuedMessages, _ = m.msgs.PendingCountTx(ctx, m.s.db.SQL(), toID)
	res.RecipientStatus = m.recipientStatus(ctx, toID)
	if outcome == messaging.OutcomeQueued {
		m.s.watchMessageMove(toID) // a minute-old command moves (sendnow.go)
	}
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
	if m.noticeTakenBy(ctx, parentID, run.ChildSessionID, callingTurnID) {
		return false // the notice was delivered into the calling turn (midturn.go)
	}
	if c, err := m.s.repos.Turns.GetTx(ctx, db, run.ChildTurnID); err == nil && c.Metadata[metaSource] == SourceUser {
		return false // a human ran the child: no notification is sent
	}
	return tr.StartedAt.Before(*run.CompletedAt)
}

// noticeTakenBy reports whether the completion notice of a child was
// taken into turn turnID of the parent (mid-turn delivery, or a queue
// drain that started another notice).
func (m *AgentsModule) noticeTakenBy(ctx context.Context, parentID, childID, turnID string) bool {
	list, err := m.s.repos.Turns.ListBySessionTx(ctx, m.s.db.SQL(), parentID, 200)
	if err != nil {
		return false
	}
	for _, t := range list {
		if isNoticeOf(t, childID) && t.Error == ErrDeliveredMidTurn && t.Metadata["delivered_to"] == turnID {
			return true
		}
	}
	return false
}

// metaSource is the turn metadata key holding the input source.
const metaSource = "source"

// isNoticeOf reports whether tr is the completion-notification turn of
// the given child.
func isNoticeOf(tr *turn.Turn, childID string) bool {
	return tr.Metadata[MetaTrigger] == TriggerTaskNotification && tr.Metadata["child_session_id"] == childID
}

// addMsgFields adds the optional fields of a message to an event payload.
func addMsgFields(pl map[string]any, msg *sqlite.SessionMessage) {
	if msg.Summary != "" {
		pl["summary"] = msg.Summary
	}
	if msg.InReplyTo != "" {
		pl["in_reply_to"] = msg.InReplyTo
	}
	if msg.Notify != 0 {
		pl["notify_when_idle"] = true
	}
}

// recordRefusal stores a refused send as a `refused` row (reason in
// failure, no idempotency key, never delivered) with message.refused in
// the recipient's log, and keeps the recipient's newest refusedKeep
// refused rows. Errors are logged: the sender's refusal stands.
func (m *AgentsModule) recordRefusal(ctx context.Context, msg *sqlite.SessionMessage, r *messaging.Refusal) {
	row := *msg
	row.State, row.Failure, row.IdempotencyKey, row.Outcome = sqlite.MessageRefused, r.Reason, "", ""
	pl := map[string]any{
		"message_id": row.ID, "from_session_id": row.FromSessionID, "from_label": row.FromLabel,
		"relation": row.Relation, "reason": r.Reason, "preview": messaging.Preview(row.Body), "kind": row.Kind,
	}
	addMsgFields(pl, &row)
	if _, err := m.s.events.Commit(ctx, row.ToSessionID, func(tx *sqlTx) error {
		if err := m.msgs.InsertTx(ctx, tx, &row); err != nil {
			return err
		}
		return m.msgs.PruneRefusedTx(ctx, tx, row.ToSessionID, refusedKeep)
	}, NewEvent(event.MessageRefused, pl)); err != nil {
		m.s.log.Warn("messaging: record refusal", "message", row.ID, "err", err)
	}
}

// replyTarget is the message "@reply" answers: inReplyTo when given (it
// must have been delivered to the replying session), else the message
// most recently delivered to it.
func (m *AgentsModule) replyTarget(ctx context.Context, fromID, inReplyTo string) (*sqlite.SessionMessage, error) {
	if inReplyTo != "" {
		orig, err := m.msgs.GetTx(ctx, m.s.db.SQL(), inReplyTo)
		if err != nil || orig.ToSessionID != fromID || orig.State != sqlite.MessageDelivered {
			return nil, messaging.Refuse(messaging.ReasonNoReplyTarget, "message %q was not delivered to this session", inReplyTo)
		}
		return orig, nil
	}
	orig, err := m.msgs.LastDeliveredToTx(ctx, m.s.db.SQL(), fromID)
	if errors.Is(err, sqlite.ErrNotFound) {
		return nil, messaging.Refuse(messaging.ReasonNoReplyTarget, "no message was delivered to this session yet; address the recipient by id, handle or name")
	}
	return orig, err
}

// checkInReplyTo accepts an explicit in_reply_to naming a message between
// the two parties (either direction).
func (m *AgentsModule) checkInReplyTo(ctx context.Context, id, fromID, toID string) error {
	orig, err := m.msgs.GetTx(ctx, m.s.db.SQL(), id)
	if err != nil {
		return fmt.Errorf("%w: in_reply_to: unknown message %q", errInvalid, id)
	}
	if (orig.ToSessionID == fromID && orig.FromSessionID == toID) || (orig.ToSessionID == toID && orig.FromSessionID == fromID) ||
		(fromID == "" && orig.ToSessionID == toID) {
		return nil
	}
	return fmt.Errorf("%w: in_reply_to: message %q is not between these sessions", errInvalid, id)
}

// answerClient records a reply to a client relay: the relaying client has
// no session to receive it, so the reply stays in the replying session's
// log (message.sent with outcome answered_client and the full text) where
// that client reads it. Nothing is queued.
func (m *AgentsModule) answerClient(ctx context.Context, from *session.Session, orig *sqlite.SessionMessage, o SendOptions, kind, summary string) (*SendResult, error) {
	id := domain.NewID("msg")
	pl := map[string]any{
		"message_id": id, "to_session_id": "", "to_client": orig.FromLabel, "outcome": messaging.OutcomeAnsweredClient,
		"preview": messaging.Preview(o.Text), "text": o.Text, "wake": false, "kind": kind, "in_reply_to": orig.ID,
	}
	if summary != "" {
		pl["summary"] = summary
	}
	if err := m.s.events.Durable(ctx, from.ID, event.MessageSent, pl); err != nil {
		return nil, err
	}
	return &SendResult{MessageID: id, Outcome: messaging.OutcomeAnsweredClient, ToName: orig.FromLabel,
		InReplyTo: orig.ID, RecipientStatus: "client"}, nil
}

// SendToChildren sends one message to every subagent child of the sender
// ("children"). Each child is one send with its own outcome; refusals are
// reported per child. No children is an unknown_target refusal.
func (m *AgentsModule) SendToChildren(ctx context.Context, o SendOptions) ([]ChildSend, error) {
	from, err := m.s.SessionGet(ctx, o.FromSessionID)
	if err != nil {
		return nil, err
	}
	cands, err := m.addressable(ctx, from)
	if err != nil {
		return nil, err
	}
	var out []ChildSend
	for _, c := range cands {
		if c.Relation != messaging.RelationChild {
			continue
		}
		one := o
		one.To, one.ToSessionID = "", c.SessionID
		if o.IdempotencyKey != "" {
			one.IdempotencyKey = o.IdempotencyKey + ":" + c.SessionID
		}
		res, err := m.SendMessage(ctx, one)
		cs := ChildSend{SessionID: c.SessionID, Name: c.Name, Handle: c.Handle, Result: res}
		if err != nil {
			r, ok := messaging.AsRefusal(err)
			if !ok {
				return nil, err
			}
			cs.Refusal = r
		}
		out = append(out, cs)
	}
	if len(out) == 0 {
		return nil, messaging.Refuse(messaging.ReasonUnknownTarget, "this session has no subagents to message")
	}
	return out, nil
}

// ChildSend is one child's part of a "children" send.
type ChildSend struct {
	SessionID string
	Name      string
	Handle    string
	Result    *SendResult
	Refusal   *messaging.Refusal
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
func (m *AgentsModule) wakeRecipient(ctx context.Context, toID, messageID, fromID string, await bool) (started, resumed bool, turnID string) {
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
	meta := map[string]string{MetaTrigger: "message_wake"}
	if run, err := m.runs.GetRunTx(ctx, m.s.db.SQL(), toID); err == nil && run.Status != sqlite.RunRunning {
		resumed = true
		if run.StoppedBy == StoppedByClient {
			meta[MetaResumedAfterStop] = "1"
		}
		if await && run.ParentSessionID == fromID {
			meta[metaAwaited] = "1"
		}
	}
	if messageID != "" {
		meta["message_id"] = messageID
	}
	if fromID != "" {
		meta["from_session_id"] = fromID
		if cc, ok := tools.CallFrom(ctx); ok && cc.CallID != "" && cc.SessionID == fromID {
			meta[MetaFromCallID] = cc.CallID
		}
	}
	tr, err := m.s.EnqueueInput(ctx, toID, messaging.WakeInput, SourceMessage, meta)
	if err != nil {
		m.s.log.Warn("messaging: wake", "session", toID, "err", err)
		return false, false, ""
	}
	return true, resumed, tr.ID
}

// wakeHasMessages reports a message wake turn whose recipient has
// messages waiting (they are delivered before its first model call).
func (s *Services) wakeHasMessages(ctx context.Context, tr *turn.Turn) bool {
	if tr.Metadata[MetaTrigger] != "message_wake" {
		return false
	}
	m := s.Agents()
	if m == nil {
		return false
	}
	pending, err := m.msgs.PendingForTx(ctx, s.db.SQL(), tr.SessionID)
	return err == nil && len(pending) > 0
}

// wakeIfPending starts a follow-up turn for wake messages that are still
// pending after the recipient's turn ended (they arrived after its last
// model call).
func (m *AgentsModule) wakeIfPending(ctx context.Context, sessionID string) {
	n, err := m.msgs.PendingWakeCountTx(ctx, m.s.db.SQL(), sessionID)
	if err != nil || n == 0 || m.s.ShuttingDown() {
		return
	}
	m.wakeRecipient(ctx, sessionID, "", "", false)
}

// relationOf returns the sender as seen by the recipient.
// forkCopyOf is the session a message from fromID to toID goes to: a
// fork's own copy of an earlier subagent (MetaForkedFromAgent) when
// toID is that subagent, or the copy it was made from, and the copy is
// a child of the sender (Claude Code 2.1.348, D348-32: after /branch the
// branch messages its copy of the agent, the original stays as it was).
// Otherwise toID.
func (m *AgentsModule) forkCopyOf(ctx context.Context, fromID, toID string) string {
	to, err := m.s.SessionGet(ctx, toID)
	if err != nil || to.Kind != session.KindSubagent || to.ParentSessionID == fromID {
		return toID
	}
	want := to.ID
	if orig := to.Metadata[MetaForkedFromAgent]; orig != "" {
		want = orig
	}
	children, err := m.s.repos.Sessions.ListFilteredTx(ctx, m.s.db.SQL(), sqlite.SessionFilter{Kind: string(session.KindSubagent), ParentSessionID: fromID})
	if err != nil {
		return toID
	}
	for _, c := range children {
		if c.Metadata[MetaForkedFromAgent] == want && c.Status != session.Archived {
			return c.ID
		}
	}
	return toID
}

func (m *AgentsModule) relationOf(ctx context.Context, from, to *session.Session) string {
	switch {
	case to.Kind == session.KindSubagent && to.ParentSessionID == from.ID:
		return messaging.RelationParent
	case from.Kind == session.KindSubagent && from.ParentSessionID == to.ID:
		return messaging.RelationChild
	case m.rootOf(ctx, from.ID) == m.rootOf(ctx, to.ID):
		return messaging.RelationTree
	}
	return messaging.RelationOther
}

// addressable lists the sessions a session's SendMessage tool can
// address: every live (not archived) session of the daemon but itself.
// Its session tree (root and every subagent descendant) comes first,
// then the other sessions (relation "other") by most recent activity.
// No session is gated (owner decision D13; Claude Code's cross-session
// messaging reaches every local session). Relation is the candidate as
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
		c := candidateOf(s, rel)
		c.Main = s.ID == root && from.Kind == session.KindSubagent
		out = append(out, c)
	}
	all, err := m.s.repos.Sessions.ListFilteredTx(ctx, m.s.db.SQL(), sqlite.SessionFilter{})
	if err != nil {
		return nil, err
	}
	for _, s := range all {
		if seen[s.ID] || s.Status == session.Archived {
			continue
		}
		seen[s.ID] = true
		out = append(out, candidateOf(s, messaging.RelationOther))
	}
	return out, nil
}

// openOnly drops the user's other sessions that no client has open.
func (m *AgentsModule) openOnly(ctx context.Context, cands []messaging.Candidate) []messaging.Candidate {
	d, err := m.loadHubData(ctx)
	if err != nil {
		return cands
	}
	var out []messaging.Candidate
	for _, c := range cands {
		if c.Relation != messaging.RelationOther || d.connectedClients(c.SessionID) > 0 {
			out = append(out, c)
		}
	}
	return out
}

func candidateOf(s *session.Session, rel string) messaging.Candidate {
	return messaging.Candidate{SessionID: s.ID, Name: s.Name, Handle: handleOf(s), Relation: rel,
		Workspace: s.WorkspacePath, State: strings.ToLower(s.Status.String())}
}

// Addressable reports whether fromID's SendMessage tool could address
// toID: any live session but itself.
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

// sendFromTool implements the SendMessage tool.
func (m *AgentsModule) sendFromTool(ctx context.Context, req builtin.SendRequest) (tools.Result, error) {
	cc, ok := tools.CallFrom(ctx)
	if !ok || cc.SessionID == "" {
		return tools.Result{Output: "message refused: no calling session", IsError: true}, nil
	}
	if from, err := m.s.SessionGet(ctx, cc.SessionID); err == nil {
		if res, ok := m.teamSendFromTool(ctx, from, req); ok { // agents_teams.go
			return res, nil
		}
	}
	o := SendOptions{FromSessionID: cc.SessionID, To: req.To, Text: req.Text, Wake: req.Wake, ViaTool: true, FromTurnID: cc.TurnID,
		Summary: req.Summary, Kind: req.Kind, InReplyTo: req.InReplyTo, NotifyWhenIdle: req.NotifyWhenIdle}
	if messaging.TargetKeyword(req.To) == messaging.TargetChildren {
		return m.sendChildrenFromTool(ctx, o)
	}
	o.await = m.s.backgroundTasksDisabled(cc.SessionID)
	res, err := m.SendMessage(ctx, o)
	if r, ok := messaging.AsRefusal(err); ok && r.Reason == messaging.ReasonUnknownTarget {
		return m.unreachable(ctx, cc.SessionID, req.To), nil
	}
	if err != nil {
		return refusalResult(err)
	}
	if o.await && res.Outcome == messaging.OutcomeResumed && m.awaited(ctx, res.TurnID) {
		return m.awaitResumed(ctx, req.To, res)
	}
	name := res.ToName
	if res.ToHandle != "" {
		name = "@" + res.ToHandle
	}
	if name == "" {
		name = res.ToSessionID
	}
	data := map[string]any{}
	raw, _ := json.Marshal(res)
	_ = json.Unmarshal(raw, &data)
	text := messaging.ResultText(res.Outcome, name, res.QueuedMessages)
	if res.Outcome == messaging.OutcomeSubscribed {
		return tools.Result{Output: sendOutcomeJSON{Success: true, Message: messaging.SubscribedText(strings.TrimPrefix(name, "@"))}.String(), Data: data}, nil
	}
	if res.Remote != "" && !res.Duplicate {
		text = messaging.QueuedForRemoteText(strings.TrimPrefix(name, "@"), res.Remote)
		data["queuedForAgent"] = true
	} else if res.Outcome == messaging.OutcomeQueued && !res.Duplicate && !res.Replayed && m.runningSubagent(ctx, res.ToSessionID) {
		// Claude Code's answer for a running subagent: its running
		// command moves out of the message's way (MSG-03).
		moved, ran := m.s.forwardAgentMessage(ctx, cc.SessionID, res.ToSessionID)
		text = messaging.QueuedForAgentText(strings.TrimPrefix(name, "@"), ForwardText(moved, ran))
		if ran {
			data["moved_to_background"] = moved
		} else {
			data["queuedForAgent"] = true // Claude Code's output field
		}
	}
	out := sendOutcomeJSON{Success: true, Pin: &sendPin{ID: res.ToSessionID, Name: strings.TrimPrefix(name, "@"), Ref: messaging.Ref(res.ToSessionID)}}
	if res.ToSessionID == "" {
		out.Pin = nil // the answer to a client: there is no session to send to
	}
	if res.Outcome == messaging.OutcomeResumed && !res.Duplicate {
		text, out.Resumed = "Resuming agent "+out.Pin.Name, res.ToSessionID
	}
	if from, err := m.s.SessionGet(ctx, cc.SessionID); err == nil && from.Kind == session.KindSubagent && !res.Duplicate &&
		messaging.TargetKeyword(req.To) == messaging.TargetParent && !o.await && res.ToSessionID == m.rootOf(ctx, cc.SessionID) {
		// To the main conversation, idle or not (2.1.354, live).
		text, out.Pin = "Message queued for the main conversation's next turn.", nil
	}
	if from, err := m.s.SessionGet(ctx, cc.SessionID); err == nil && res.MessageID != "" {
		if to, err := m.s.SessionGet(ctx, res.ToSessionID); err == nil && m.relationOf(ctx, from, to) == messaging.RelationOther {
			// Claude Code's result for another session of the user
			// carries the message's id (2.1.358, live).
			out.MsgID = res.MessageID
		}
	}
	if res.Duplicate {
		text = "Not sent again: an identical message to " + name + " is still waiting to be read (" + res.MessageID + "). " + text
	}
	out.Message = text
	return tools.Result{Output: out.String(), Data: data}, nil
}

// agentID is the form of an agent's id: sxh's, and Claude Code's.
var agentID = regexp.MustCompile(`^(?:ses_[0-9a-f]{24}|a[0-9a-f]{16})$`)

// unreachable answers a message to nobody as Claude Code 2.1.354 does
// (live, zextra): a result that says so, not an error.
func (m *AgentsModule) unreachable(ctx context.Context, from, to string) tools.Result {
	text := "No agent named '" + strings.TrimPrefix(strings.TrimSpace(to), "@") + "' is reachable.\n"
	if sess, err := m.s.SessionGet(ctx, from); err == nil && sess.Kind == session.KindSubagent && sess.Metadata[MetaForeground] == "" {
		// A background subagent has no ListAgents.
		text += "Check the spelling, or use the agent ID from a background agent's spawn result."
	} else if text += "Use " + builtin.ListAgentsToolName + " to see everyone you can message."; strings.EqualFold(strings.TrimSpace(to), messaging.TargetMain) {
		text = `You are the main conversation — "main" addresses you. Send to a named agent instead.`
	}
	if id := strings.TrimSpace(to); agentID.MatchString(id) {
		text = `Agent "` + id + `" could not be resumed: No transcript found for agent ID: ` + id +
			`. If you read this id in a message from another sxh process (e.g. the lead's subagent, seen from a teammate pane), it never ran in this session — reply through "team-lead" or the session that sent it instead of the raw id.`
	}
	return tools.Result{Output: sendOutcomeJSON{Message: text}.String(),
		Data: map[string]any{"reason": messaging.ReasonUnknownTarget, "outcome": "unreachable", "to_name": strings.TrimPrefix(strings.TrimSpace(to), "@")}}
}

// sendOutcomeJSON is Claude Code's SendMessage result (2.1.354, live,
// zsend).
type sendOutcomeJSON struct {
	Success bool     `json:"success"`
	Message string   `json:"message"`
	Resumed string   `json:"resumedAgentId,omitempty"`
	Pin     *sendPin `json:"pin,omitempty"`
	// MsgID: the message, when it went to another session of the user.
	MsgID string `json:"msg_id,omitempty"`
}

type sendPin struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Ref  string `json:"ref"`
}

func (o sendOutcomeJSON) String() string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(o)
	return strings.TrimSuffix(b.String(), "\n")
}

func refusalResult(err error) (tools.Result, error) {
	if r, ok := messaging.AsRefusal(err); ok {
		return tools.Result{Output: r.Error(), IsError: true, Data: map[string]any{"reason": r.Reason}}, nil
	}
	if IsInvalid(err) {
		return tools.Result{Output: "message refused: invalid: " + strings.TrimPrefix(err.Error(), "invalid: "), IsError: true}, nil
	}
	return tools.Result{}, err
}

// sendChildrenFromTool sends to every subagent child ("children"): one
// line per child, an error result only when nothing was sent.
func (m *AgentsModule) sendChildrenFromTool(ctx context.Context, o SendOptions) (tools.Result, error) {
	sends, err := m.SendToChildren(ctx, o)
	if err != nil {
		return refusalResult(err)
	}
	var b strings.Builder
	results := make([]map[string]any, 0, len(sends))
	sent := 0
	for _, c := range sends {
		name := "@" + c.Handle
		if c.Handle == "" {
			name = c.SessionID
		}
		entry := map[string]any{"session_id": c.SessionID}
		if c.Refusal != nil {
			fmt.Fprintf(&b, "- %s: %s\n", name, c.Refusal.Error())
			entry["reason"] = c.Refusal.Reason
		} else {
			sent++
			fmt.Fprintf(&b, "- %s: %s\n", name, messaging.ResultText(c.Result.Outcome, name, c.Result.QueuedMessages))
			entry["message_id"], entry["outcome"] = c.Result.MessageID, c.Result.Outcome
		}
		results = append(results, entry)
	}
	head := fmt.Sprintf("Sent to %d of %d subagents:\n", sent, len(sends))
	return tools.Result{Output: strings.TrimRight(head+b.String(), "\n"), IsError: sent == 0,
		Data: map[string]any{"children": results}}, nil
}

// listFromTool implements the ListAgents tool.
func (m *AgentsModule) listFromTool(ctx context.Context, cursor string) (tools.Result, error) {
	cc, ok := tools.CallFrom(ctx)
	if !ok || cc.SessionID == "" {
		return tools.Result{Output: "ListAgents: no calling session", IsError: true}, nil
	}
	p, err := m.Peers(ctx, cc.SessionID)
	if err != nil {
		return tools.Result{}, err
	}
	// Claude Code's pages: the rows an earlier page listed are left out,
	// and a long listing ends with the cursor of the next page.
	listed := m.listCursors.take(cc.SessionID, cursor)
	next := func(shown []Peer) string { return m.listCursors.issue(cc.SessionID, listed, shown) }
	text := listAgentsText(p, listed, cursor != "", next, time.Now())
	data := map[string]any{}
	raw, _ := json.Marshal(p)
	_ = json.Unmarshal(raw, &data)
	return tools.Result{Output: text, Data: data}, nil
}

// listAgentsOthersMax bounds the unrelated sessions ListAgents prints
// on one page.
const listAgentsOthersMax = 50

// listCursors are the ListAgents page cursors of each session: a cursor
// names the sessions the pages before it listed.
type listCursors struct {
	mu   sync.Mutex
	byID map[string]map[string]map[string]bool // session -> cursor -> listed ids
}

// take returns the sessions listed before cursor (nil for "" or an
// unknown cursor).
func (c *listCursors) take(sessionID, cursor string) map[string]bool {
	if cursor == "" {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.byID[sessionID][cursor]
}

// issue records a new cursor: the sessions listed before plus page.
func (c *listCursors) issue(sessionID string, before map[string]bool, page []Peer) string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	cur := hex.EncodeToString(b)
	set := map[string]bool{}
	for k := range before {
		set[k] = true
	}
	for _, e := range page {
		set[e.SessionID] = true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.byID == nil {
		c.byID = map[string]map[string]map[string]bool{}
	}
	if c.byID[sessionID] == nil || len(c.byID[sessionID]) > 32 {
		c.byID[sessionID] = map[string]map[string]bool{}
	}
	c.byID[sessionID][cur] = set
	return cur
}

func orStr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// ---- delivery ----

// inboundContent is the content of an inbound_message item.
type inboundContent struct {
	MessageID     string `json:"message_id"`
	FromSessionID string `json:"from_session_id,omitempty"`
	FromLabel     string `json:"from_label,omitempty"`
	FromAgent     string `json:"from_agent,omitempty"` // an agent's name, as SendMessage takes it
	Relation      string `json:"relation"`
	Kind          string `json:"kind,omitempty"`
	Text          string `json:"text"`
	Summary       string `json:"summary,omitempty"`
	InReplyTo     string `json:"in_reply_to,omitempty"`
	SentAt        string `json:"sent_at"`
	// Round is the model call (1-based, within the turn) the message was
	// delivered before.
	Round int `json:"round,omitempty"`
	// ResumedAfterStop: the message resumed an agent the user had
	// stopped (Claude Code 2.1.349, ResumedAfterStopText).
	ResumedAfterStop bool `json:"resumed_after_stop,omitempty"`
	// Tools are the tools the sender had used that the recipient's
	// requests did not name yet (handback.ToolsNote).
	Tools []string `json:"tools_used,omitempty"`
	// Words are the reminders of what the user typed in the sender's
	// conversation (forward_words.go).
	Words []string `json:"words,omitempty"`
}

// MetaResumedAfterStop marks a message wake that resumes a subagent the
// user stopped.
const MetaResumedAfterStop = "resumed_after_stop"

// ResumedAfterStopText is what Claude Code 2.1.349 tells a background
// agent that the user stopped and that a message resumes (D349-18).
const ResumedAfterStopText = "The user stopped the background agents, including you. You have now been resumed, so a line above that tells you to stop and wait no longer holds. A tool call that was running then may have run in part or in full, so check before you repeat it. Background commands and agents that you started may have ended, and their reports may be lost."

// DeliverAtBoundary moves a session's pending messages to delivered, one
// transaction each (compare-and-set on the row, the inbound_message item,
// message.delivered and message.created), in send order. It runs at a
// tool-round boundary (atBoundary): after every tool result of the
// previous round is stored, never between a tool call and its result. Errors are logged and
// leave the messages pending (a delivery problem never fails the turn).
func (m *AgentsModule) DeliverAtBoundary(ctx context.Context, sessionID, turnID string, round int) ([]providers.Message, error) {
	return m.deliverSentBefore(ctx, sessionID, turnID, round, time.Time{})
}

// deliverSentBefore is DeliverAtBoundary for the messages sent before a
// moment (zero: all of them).
func (m *AgentsModule) deliverSentBefore(ctx context.Context, sessionID, turnID string, round int, before time.Time) ([]providers.Message, error) {
	m.expireDue(ctx, sessionID)
	pending, err := m.msgs.PendingForTx(ctx, m.s.db.SQL(), sessionID)
	if err != nil || len(pending) == 0 {
		if err != nil {
			m.s.log.Warn("messaging: pending", "session", sessionID, "err", err)
		}
		return nil, nil
	}
	var out []providers.Message
	resumedAfterStop := false
	if round <= 1 {
		if tr, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), turnID); err == nil && tr.Metadata[MetaResumedAfterStop] != "" {
			resumedAfterStop = true
		}
	}
	for i, msg := range pending {
		if !before.IsZero() && !msg.CreatedAt.Before(before) {
			break
		}
		content := inboundContent{
			MessageID: msg.ID, FromSessionID: msg.FromSessionID, FromLabel: msg.FromLabel,
			Relation: msg.Relation, Kind: msg.Kind, Text: msg.Body, Summary: msg.Summary, InReplyTo: msg.InReplyTo,
			SentAt: msg.CreatedAt.Format(time.RFC3339Nano), Round: round,
			ResumedAfterStop: resumedAfterStop && len(out) == 0,
		}
		if msg.Relation == messaging.RelationChild || msg.Relation == messaging.RelationTree {
			content.FromAgent = m.agentNameOf(ctx, msg.FromSessionID)
			content.Tools = m.toolsUnnamed(ctx, sessionID, msg.FromSessionID, msg.CreatedAt)
		}
		if msg.Relation == messaging.RelationParent {
			if parent, err := m.s.SessionGet(ctx, msg.FromSessionID); err == nil {
				when := wordsLive
				if round <= 1 {
					when = wordsResume
				}
				content.Words = m.forwardedWords(ctx, parent, sessionID, when, "")
			}
		}
		raw, _ := json.Marshal(content)
		item, err := conversation.New(sessionID, turnID, conversation.InboundMessage, raw)
		if err != nil {
			continue
		}
		remaining := len(pending) - i - 1
		_, err = m.s.events.Commit(ctx, sessionID, func(tx *sqlTx) error {
			ok, err := m.msgs.MarkDeliveredTx(ctx, tx, msg.ID, turnID, item.ID, round, time.Now().UTC())
			if err != nil {
				return err
			}
			if !ok {
				return errNoop
			}
			return m.s.repos.Items.AppendTx(ctx, tx, item)
		}, NewEvent(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": turnID, "type": string(item.Type)}),
			NewEvent(event.MessageDelivered, map[string]any{
				"message_id": msg.ID, "from_session_id": msg.FromSessionID, "turn_id": turnID, "round": round,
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
		m.s.slow.drop(sessionID)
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
	delete(m.loopNoticed, sessionID)
}

// agentNameOf is the name a session was started with as an agent, "" for
// none.
func (m *AgentsModule) agentNameOf(ctx context.Context, sessionID string) string {
	sess, err := m.s.SessionGet(ctx, sessionID)
	if err != nil {
		return ""
	}
	return sess.Metadata[MetaAgentName]
}

// frameMessage is what the model reads of a message. One that arrives
// while the model works is a reminder after the tool results, one that
// starts a turn is the user's message (Claude Code 2.1.354, live:
// captures cc-2.1.354/told/agent-messages).
func frameMessage(c inboundContent) providers.Message {
	text := messaging.Frame(messaging.Envelope{
		MessageID: c.MessageID, FromSessionID: c.FromSessionID, FromLabel: c.FromLabel, FromAgent: c.FromAgent, Relation: c.Relation, Body: c.Text,
		Kind: c.Kind, InReplyTo: c.InReplyTo, MidTurn: c.Round > 1,
	})
	if c.Round > 1 && c.Relation != messaging.RelationClient {
		text = systemReminder(text)
	}
	blocks := []providers.ContentBlock{providers.TextBlock{Text: text}}
	if t := toolsNotice(c.Tools); t != "" {
		blocks = append([]providers.ContentBlock{providers.TextBlock{Text: t}}, blocks...)
	}
	for i := len(c.Words) - 1; i >= 0; i-- {
		blocks = append([]providers.ContentBlock{providers.TextBlock{Text: c.Words[i]}}, blocks...)
	}
	if c.ResumedAfterStop {
		blocks = append([]providers.ContentBlock{providers.TextBlock{Text: "<system-reminder>\n" + ResumedAfterStopText + "\n</system-reminder>"}}, blocks...)
	}
	return providers.Message{Role: providers.RoleUser, Blocks: blocks}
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
	return m.DeliverAtBoundary(ctx, cs.SessionID, cs.TurnID, cs.Iteration)
}

// onArchived fails the pending messages of an archived session.
func (m *AgentsModule) onArchived(ctx context.Context, env events.Envelope) {
	m.failPending(ctx, env, messaging.ReasonArchived)
}

// onTerminated fails the pending messages of a session closed by
// session.terminate (it reads no further input).
func (m *AgentsModule) onTerminated(ctx context.Context, env events.Envelope) {
	m.failPending(ctx, env, messaging.ReasonNotAccepting)
}

func (m *AgentsModule) failPending(ctx context.Context, env events.Envelope, reason string) {
	pending, err := m.msgs.PendingForTx(ctx, m.s.db.SQL(), env.SessionID)
	if err != nil {
		return
	}
	for i, msg := range pending {
		_, err := m.s.events.Commit(ctx, env.SessionID, func(tx *sqlTx) error {
			ok, err := m.msgs.MarkFailedTx(ctx, tx, msg.ID, reason)
			if err != nil {
				return err
			}
			if !ok {
				return errNoop
			}
			return nil
		}, NewEvent(event.MessageFailed, map[string]any{
			"message_id": msg.ID, "reason": reason, "queued_messages": len(pending) - i - 1,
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
	m.expireDue(ctx, "")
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
	case "queued":
		f.State = sqlite.MessagePending
	case "", sqlite.MessagePending, sqlite.MessageDelivered, sqlite.MessageFailed, sqlite.MessageRefused,
		sqlite.MessageExpired, sqlite.MessageCancelled:
	default:
		return nil, 0, fmt.Errorf("%w: state must be pending (alias queued), delivered, failed, refused, expired or cancelled", errInvalid)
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

// AgentMessagesRefused reports whether agents' messages to a session are
// refused with target_stopped: it is a subagent whose last run a human
// stopped, until a human sends it input (MSG-04). Clients show a banner.
func (m *AgentsModule) AgentMessagesRefused(ctx context.Context, sessionID string) bool {
	run, err := m.runs.GetRunTx(ctx, m.s.db.SQL(), sessionID)
	return err == nil && run.Status != sqlite.RunRunning && run.StoppedBy == StoppedByClient
}

// runningSubagent reports a session that is a subagent whose run is
// running (Claude Code's "agent-live" recipient with a running task).
func (m *AgentsModule) runningSubagent(ctx context.Context, sessionID string) bool {
	run, err := m.runs.GetRunTx(ctx, m.s.db.SQL(), sessionID)
	return err == nil && run.Status == sqlite.RunRunning
}
