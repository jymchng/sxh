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
	ReasonOutOfScope      = "out_of_scope"
	// ReasonResultPending: the parent messaged a finished background
	// child whose completion notification it has not read yet.
	ReasonResultPending = "result_pending"
)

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
	Name      string
	// Relation of the candidate to the sender: parent, child, tree, peer.
	Relation string
}

// Resolve maps the `to` string of the send_message tool onto one
// candidate. Order: the keyword "parent"; an exact session id; an exact
// name (case-insensitive) when exactly one candidate has it. It never
// guesses: several matches are an ambiguous_target refusal naming the
// candidates, and no match is unknown_target.
//
// candidates is the sender's addressable scope (its session tree plus
// allow-listed peers), without the sender itself.
func Resolve(to, selfID string, candidates []Candidate) (Candidate, error) {
	to = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(to), "@"))
	if to == "" {
		return Candidate{}, Refuse(ReasonUnknownTarget, "`to` is required")
	}
	if to == selfID {
		return Candidate{}, Refuse(ReasonSelf, "a session cannot message itself")
	}
	if strings.EqualFold(to, "parent") || strings.EqualFold(to, "main") {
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
	var matches []Candidate
	for _, c := range candidates {
		if c.Name != "" && strings.EqualFold(c.Name, to) {
			matches = append(matches, c)
		}
	}
	switch len(matches) {
	case 1:
		return matches[0], nil
	case 0:
		return Candidate{}, Refuse(ReasonUnknownTarget, "no session %q in this session's tree or peer list%s", to, known(candidates))
	}
	sort.Slice(matches, func(i, j int) bool { return matches[i].SessionID < matches[j].SessionID })
	parts := make([]string, 0, len(matches))
	for _, m := range matches {
		parts = append(parts, fmt.Sprintf("%s (%s)", m.SessionID, m.Relation))
	}
	return Candidate{}, Refuse(ReasonAmbiguousTarget, "%d sessions are named %q: %s; use the session id", len(matches), to, strings.Join(parts, ", "))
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
		if c.Name != "" {
			label = fmt.Sprintf("%s %q", c.SessionID, c.Name)
		}
		parts = append(parts, label+" ("+c.Relation+")")
	}
	return "; known targets: " + strings.Join(parts, ", ")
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
	default:
		return fmt.Sprintf("Queued for %s (%d waiting). It is read at the recipient's next tool round, or at its next turn if it is idle. Do not resend.", name, queued)
	}
}
