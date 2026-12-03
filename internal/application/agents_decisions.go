package application

import (
	"context"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

// Child decisions (capability hub_child_decisions). A client attached to
// a session as approver or controller decides the approvals and
// interactions of the session's subagent descendants with the ordinary
// methods (permission.approve/deny, interaction.answer/cancel), without
// attaching to them. Access comes from the subagent attachment fallback
// (resolveAttachment): only kind=subagent links count (forks and
// primaries end the chain), and the strongest of the client's direct
// attachment on the child and its ancestor attachments applies. This
// file records which ancestor authorized a decision.

// DecidedFromKey is the payload field naming the ancestor session whose
// attachment authorized a decision on a descendant's prompt. It is
// absent when the decider was attached to the session itself.
const DecidedFromKey = "decided_from_session_id"

// decisionEvents are the durable events stampDecider annotates.
var decisionEvents = []string{
	event.PermissionApproved, event.PermissionDenied,
	event.InteractionAnswered, event.InteractionCancelled,
}

// stampDecider is a commit hook on decision events: when the request
// that decides a prompt was authorized through an ancestor's attachment,
// it adds DecidedFromKey to the event (atomically with the decision) and
// logs the decision with the deciding session. System resolutions
// (expiry, cancellation by a turn ending) carry no caller for the
// prompt's session and are left alone. A lookup failure never blocks the
// decision.
func (m *AgentsModule) stampDecider(ctx context.Context, r sqlite.Runner, sessionID string, p map[string]any) error {
	c, ok := CallerFrom(ctx)
	if !ok || c.ClientID == "" || c.SessionID != sessionID {
		return nil
	}
	via, err := m.decidingAncestor(ctx, r, sessionID, c.ClientID)
	if err != nil {
		m.s.log.Warn("agents: decider lookup", "session", sessionID, "client", c.ClientID, "err", err)
		return nil
	}
	if via == "" {
		return nil
	}
	p[DecidedFromKey] = via
	m.s.log.Info("agents: descendant prompt decided from an ancestor session",
		"session", sessionID, "decided_from", via, "client", c.ClientID, "role", string(c.Role))
	return nil
}

// decidingAncestor returns the ancestor whose attachment gives the
// client its role on sessionID, or "" when the client's own attachment
// there is at least as strong (the rule AttachmentFor applies).
func (m *AgentsModule) decidingAncestor(ctx context.Context, r sqlite.Runner, sessionID, clientID string) (string, error) {
	direct, err := m.activeAttachment(ctx, r, sessionID, clientID)
	if err != nil {
		return "", err
	}
	var best *attachment.Attachment
	for _, anc := range m.ancestorsWith(ctx, r, sessionID) {
		a, err := m.activeAttachment(ctx, r, anc, clientID)
		if err != nil {
			return "", err
		}
		if a != nil && (best == nil || a.Role.Level() > best.Role.Level()) {
			best = a
		}
	}
	if best == nil || (direct != nil && direct.Role.Level() >= best.Role.Level()) {
		return "", nil
	}
	return best.SessionID, nil
}

func (m *AgentsModule) activeAttachment(ctx context.Context, r sqlite.Runner, sessionID, clientID string) (*attachment.Attachment, error) {
	atts, err := m.s.repos.Attachments.ActiveBySessionTx(ctx, r, sessionID)
	if err != nil {
		return nil, err
	}
	for _, a := range atts {
		if a.ClientID == clientID {
			return a, nil
		}
	}
	return nil, nil
}
