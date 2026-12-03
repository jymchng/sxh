package application

import (
	"context"

	"github.com/sxh-io/sxh/internal/domain/attachment"
)

// AttachmentResolver derives a client's attachment on a session when the
// client has no direct attachment there (for example: a client attached
// to a parent session acting on its subagent children). It returns nil
// when it has nothing to offer. The returned attachment is used for
// authorization only and is never persisted.
type AttachmentResolver func(ctx context.Context, sessionID, clientID string) *attachment.Attachment

// RegisterAttachmentResolver adds a resolver consulted by AttachmentFor.
// Resolvers run in registration order; the first non-nil result is the
// derived attachment, and AttachmentFor returns the stronger of it and
// the client's direct attachment. Call it from Module.Init.
func (s *Services) RegisterAttachmentResolver(r AttachmentResolver) {
	if r == nil {
		return
	}
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.attResolvers = append(s.ext.attResolvers, r)
}

func (s *Services) resolveAttachment(ctx context.Context, sessionID, clientID string) *attachment.Attachment {
	s.ext.mu.RLock()
	list := append([]AttachmentResolver(nil), s.ext.attResolvers...)
	s.ext.mu.RUnlock()
	for _, r := range list {
		if a := r(ctx, sessionID, clientID); a != nil {
			return a
		}
	}
	return nil
}

// DirectAttachment returns the client's own active attachment on a
// session, without consulting resolvers (resolvers use it to avoid
// recursion).
func (s *Services) DirectAttachment(ctx context.Context, sessionID, clientID string) (*attachment.Attachment, error) {
	atts, err := s.repos.Attachments.ActiveBySessionTx(ctx, s.db.SQL(), sessionID)
	if err != nil {
		return nil, err
	}
	for _, a := range atts {
		if a.ClientID == clientID {
			return a, nil
		}
	}
	return nil, ErrNotFound
}
