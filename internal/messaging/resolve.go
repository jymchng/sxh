package messaging

import (
	"errors"
	"fmt"
	"sort"
	"strings"
)

// Delivery states of a stored message.
const (
	StatePending   = "pending"
	StateDelivered = "delivered"
	StateFailed    = "failed"
)

// Outcomes reported to the sender of a message.
const (
	// OutcomeQueued: stored; the recipient reads it at its next tool-round
	// boundary (running) or at its next turn start (idle, no wake).
	OutcomeQueued = "queued"
	// OutcomeStartedTurn: the recipient was idle and a turn was started.
	OutcomeStartedTurn = "started_turn"
	// OutcomeResumed: the recipient is a finished subagent and was resumed.
	OutcomeResumed = "resumed"
)

// Refusal reasons (the Reason of a *Refusal).
const (
	ReasonUnknownTarget   = "unknown_target"
	ReasonAmbiguousTarget = "ambiguous_target"
	ReasonSelf            = "self"
	ReasonArchived        = "target_archived"
	ReasonStopped         = "target_stopped"
	ReasonNotAccepting    = "target_not_accepting"
	ReasonQueueFull       = "queue_full"
	ReasonLoopGuard       = "loop_guard"
	// ReasonResultPending: the parent messaged a finished background
	// child whose completion notification it has not read yet.
	ReasonResultPending = "result_pending"
	// ReasonNoReplyTarget: "@reply" with nothing to answer.
	ReasonNoReplyTarget = "no_reply_target"
	// ReasonBurst: the sender stored agents.message_burst messages for
	// this recipient in the last minute.
	ReasonBurst = "burst_limit"
)

// OutcomeAnsweredClient: a reply to a message relayed by a client (no
// sender session). Nothing is queued: the reply is recorded in the
// replying session's own log, where that client reads it.
const OutcomeAnsweredClient = "answered_client"

// OutcomeSubscribed: a notify_when_idle request without a message; the
// recipient's model is told nothing.
const OutcomeSubscribed = "subscribed"

// Kinds of message.
const (
	KindText     = "text"
	KindTask     = "task"     // a work request
	KindNotice   = "notice"   // an automated notice (idle notice, loop guard)
	KindProtocol = "protocol" // team protocol messages (reserved, MSG-22)
)

// ValidKind normalises a kind a sender passed ("" is text). Senders may
// use text and task; notice is written by the daemon and protocol is
// reserved for teams.
func ValidKind(kind string) (string, error) {
	switch kind {
	case "", KindText:
		return KindText, nil
	case KindTask:
		return KindTask, nil
	case KindNotice, KindProtocol:
		return "", fmt.Errorf("kind %q is written by the daemon only", kind)
	}
	return "", fmt.Errorf("kind must be text or task")
}

// MaxSummaryRunes bounds a message summary.
const MaxSummaryRunes = 120

// Refusal is a message that was not accepted. Nothing was stored.
type Refusal struct {
	Reason string
	Detail string
}

func (r *Refusal) Error() string {
	if r.Detail == "" {
		return "message refused: " + r.Reason
	}
	return "message refused: " + r.Reason + ": " + r.Detail
}

// AsRefusal unwraps a *Refusal.
func AsRefusal(err error) (*Refusal, bool) {
	var r *Refusal
	if errors.As(err, &r) {
		return r, true
	}
	return nil, false
}

// Refuse builds a refusal.
func Refuse(reason, format string, args ...any) *Refusal {
	return &Refusal{Reason: reason, Detail: fmt.Sprintf(format, args...)}
}

// Candidate is a session the sender may address.
type Candidate struct {
	SessionID string
	// Name is the session's title.
	Name string
	// Handle is the session's address for humans and models: its
	// configured handle, else a slug of its title ("" when the title has
	// no letters or digits).
	Handle string
	// Relation of the candidate to the sender: parent, child, tree, peer.
	Relation string
	// Workspace and State are shown when a target is ambiguous.
	Workspace string
	State     string
	// Main: the main conversation the sender's agents belong to.
	Main bool
}

// Target keywords of the SendMessage tool.
const (
	TargetParent   = "parent"
	TargetMain     = "main" // the main conversation, for an agent at any depth
	TargetChildren = "children"
	TargetReply    = "reply" // written "@reply"
)

// MaxHandleBytes bounds a session handle.
const MaxHandleBytes = 48

// Slug turns a title into a handle: lowercase ASCII letters, digits and
// single dashes ("API worker #2" -> "api-worker-2"). Other characters
// separate words. The result may be empty.
func Slug(title string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(title) {
		if b.Len() >= MaxHandleBytes {
			break
		}
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		default:
			dash = true
		}
	}
	return strings.TrimRight(b.String(), "-")
}

// ValidHandle reports whether s is a well-formed handle: 1 to
// MaxHandleBytes of lowercase letters, digits and inner dashes, not a
// target keyword and not shaped like a session id.
func ValidHandle(s string) error {
	switch {
	case s == "":
		return fmt.Errorf("handle is empty")
	case len(s) > MaxHandleBytes:
		return fmt.Errorf("handle is longer than %d bytes", MaxHandleBytes)
	case s != Slug(s):
		return fmt.Errorf("handle must be lowercase letters, digits and single dashes (for example %q)", Slug(s))
	case s == TargetParent || s == TargetMain || s == TargetChildren || s == TargetReply:
		return fmt.Errorf("%q is a reserved target keyword", s)
	case strings.HasPrefix(s, "ses-"):
		return fmt.Errorf("handle must not look like a session id")
	}
	return nil
}

// TargetKeyword returns the keyword a `to` string names ("" when it names
// a session): parent (also for main), children or reply (for "@reply").
func TargetKeyword(to string) string {
	raw := strings.TrimSpace(to)
	t := strings.ToLower(strings.TrimPrefix(raw, "@"))
	switch t {
	case TargetParent, TargetMain:
		return TargetParent
	case TargetChildren:
		return TargetChildren
	case TargetReply:
		if strings.HasPrefix(raw, "@") {
			return TargetReply
		}
	}
	return ""
}

// Resolve maps the `to` string of the SendMessage tool onto one
// candidate. Order: the keywords "parent" and "main"; an exact session
// id; an exact handle; a unique handle prefix; a unique title
// (case-insensitive). It never guesses: several matches at the deciding
// step are an ambiguous_target refusal that lists the candidates (id,
// handle, title, state, workspace), and no match is unknown_target. The
// keywords "children" and "@reply" are resolved by the caller
// (TargetKeyword).
//
// candidates is the sender's addressable scope (its session tree plus
// allow-listed peers), without the sender itself.
func Resolve(to, selfID string, candidates []Candidate) (Candidate, error) {
	to = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(to), "@"))
	// "name [ref]" (as ListAgents prints colliding names) narrows the
	// candidates to the session whose short ref matches.
	if name, ref, ok := splitRef(to); ok {
		var narrowed []Candidate
		for _, c := range candidates {
			if strings.EqualFold(Ref(c.SessionID), ref) {
				narrowed = append(narrowed, c)
			}
		}
		if len(narrowed) == 0 {
			return Candidate{}, Refuse(ReasonUnknownTarget, "no session with ref [%s]%s", ref, known(candidates))
		}
		to, candidates = strings.TrimPrefix(name, "@"), narrowed
		if len(narrowed) == 1 && to == "" {
			return narrowed[0], nil
		}
	}
	if to == "" {
		return Candidate{}, Refuse(ReasonUnknownTarget, "`to` is required")
	}
	if to == selfID {
		return Candidate{}, Refuse(ReasonSelf, "a session cannot message itself")
	}
	if strings.EqualFold(to, TargetParent) || strings.EqualFold(to, TargetMain) {
		if strings.EqualFold(to, TargetMain) {
			for _, c := range candidates {
				if c.Main {
					return c, nil
				}
			}
		}
		for _, c := range candidates {
			if c.Relation == RelationParent {
				return c, nil
			}
		}
		return Candidate{}, Refuse(ReasonUnknownTarget, "this session has no parent session")
	}
	for _, c := range candidates {
		if c.SessionID == to {
			return c, nil
		}
	}
	lower := strings.ToLower(to)
	steps := []struct {
		what  string
		match func(Candidate) bool
	}{
		{"have the handle", func(c Candidate) bool { return c.Handle != "" && c.Handle == lower }},
		{"have a handle starting with", func(c Candidate) bool { return c.Handle != "" && strings.HasPrefix(c.Handle, lower) }},
		{"are titled", func(c Candidate) bool { return c.Name != "" && strings.EqualFold(c.Name, to) }},
	}
	for _, step := range steps {
		var matches []Candidate
		for _, c := range candidates {
			if step.match(c) {
				matches = append(matches, c)
			}
		}
		switch len(matches) {
		case 0:
			continue
		case 1:
			return matches[0], nil
		}
		sort.Slice(matches, func(i, j int) bool { return matches[i].SessionID < matches[j].SessionID })
		parts := make([]string, 0, len(matches))
		for _, m := range matches {
			parts = append(parts, describe(m))
		}
		return Candidate{}, Refuse(ReasonAmbiguousTarget, "%d sessions %s %q: %s; use the session id or \"name [ref]\"",
			len(matches), step.what, to, strings.Join(parts, "; "))
	}
	return Candidate{}, Refuse(ReasonUnknownTarget, "no live session %q%s", to, known(candidates))
}

// RefLen is the length of a session's short ref.
const RefLen = 6

// Ref is the short ref of a session id: its last RefLen characters
// (ListAgents writes " [ref]" after each name).
func Ref(sessionID string) string {
	if len(sessionID) <= RefLen {
		return sessionID
	}
	return sessionID[len(sessionID)-RefLen:]
}

// splitRef splits "name [ref]" (or "[ref]" alone).
func splitRef(to string) (name, ref string, ok bool) {
	if !strings.HasSuffix(to, "]") {
		return "", "", false
	}
	i := strings.LastIndex(to, "[")
	if i < 0 {
		return "", "", false
	}
	ref = strings.TrimSpace(to[i+1 : len(to)-1])
	if ref == "" || strings.ContainsAny(ref, " []") {
		return "", "", false
	}
	return strings.TrimSpace(to[:i]), ref, true
}

// describe is one candidate of an ambiguous_target refusal.
func describe(c Candidate) string {
	var b strings.Builder
	b.WriteString(c.SessionID)
	if c.Handle != "" {
		b.WriteString(" @" + c.Handle)
	}
	b.WriteString(" [" + Ref(c.SessionID) + "]")
	if c.Name != "" {
		fmt.Fprintf(&b, " %q", c.Name)
	}
	b.WriteString(" (" + c.Relation)
	if c.State != "" {
		b.WriteString(", " + c.State)
	}
	if c.Workspace != "" {
		b.WriteString(", " + c.Workspace)
	}
	b.WriteString(")")
	return b.String()
}

func known(candidates []Candidate) string {
	if len(candidates) == 0 {
		return " (it can message nobody yet)"
	}
	const max = 12
	parts := make([]string, 0, max)
	for i, c := range candidates {
		if i == max {
			parts = append(parts, fmt.Sprintf("… %d more", len(candidates)-max))
			break
		}
		label := c.SessionID
		if c.Handle != "" {
			label += " @" + c.Handle
		}
		if c.Name != "" {
			label = fmt.Sprintf("%s %q", label, c.Name)
		}
		parts = append(parts, label+" ("+c.Relation+")")
	}
	return "; known targets: " + strings.Join(parts, ", ")
}

// QueuedForAgentText is Claude Code 2.1.337's answer to a message for a
// running subagent; moved is what it adds about the recipient's running
// tool calls ("" when nothing was tried).
func QueuedForAgentText(name, moved string) string {
	if name == "" {
		name = "the recipient"
	}
	return "Message queued for delivery to " + name + " at its next tool round." + moved +
		" If it finishes first, it is resumed with the message and notifies again, so wait for that notification before resending."
}

// QueuedForRemoteText is the answer for a message handed to a running
// remote agent: unlike a local one it is never resumed (REMOTE-13).
func QueuedForRemoteText(name, remote string) string {
	if name == "" {
		name = "the recipient"
	}
	return "Message queued for delivery to " + name + " on the remote sxh daemon \"" + remote + "\" at its next tool round." +
		" If it finishes first, the message is not read: a remote agent cannot be resumed. Wait for its notification before resending."
}

// ResultText is the model-facing text of a successful send.
func ResultText(outcome, name string, queued int) string {
	if name == "" {
		name = "the recipient"
	}
	switch outcome {
	case OutcomeStartedTurn:
		return fmt.Sprintf("Delivered: %s was idle and started a turn with your message. Any answer arrives as a separate message; do not wait for it by polling.", name)
	case OutcomeResumed:
		return fmt.Sprintf("Resumed %s with your message. Its answer arrives as a notification; wait for that before resending.", name)
	case OutcomeAnsweredClient:
		return fmt.Sprintf("Answered %s. The message came from a client without a session, so your reply is recorded in this session, where that client reads it.", name)
	default:
		return fmt.Sprintf("Queued for %s (%d waiting). It is read at the recipient's next tool round, or at its next turn if it is idle. Do not resend.", name, queued)
	}
}
