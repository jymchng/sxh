// Package wire gives the daemon's mod hosts area 4's UI record
// (internal/mods/render.Session) through application.RegisterModsUI:
// the application package cannot import render (render → protocol/dto
// → application).
package wire

import (
	"context"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/history"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/mods/nouns"
	"github.com/sxh-io/sxh/internal/mods/render"
)

func init() {
	application.RegisterModsUI(func(id string, s *application.Services, debugf, errorf func(string)) application.ModsUI {
		nouns.Bind(id, backend{s})
		rs := render.NewSession(id, s.Events(), debugf, errorf)
		rs.SetAttached(func(ctx context.Context, sessionID string) bool { return controllerAttached(ctx, s, sessionID) })
		return ui{rs, id}
	})
}

type ui struct {
	*render.Session
	id string
}

func (u ui) Close() {
	u.Session.Close()
	nouns.Unbind(u.id)
}

func (u ui) SetAsk(fn func(ctx context.Context, e host.Value) (host.Value, error)) { u.Ask = fn }

// backend is the daemon's nouns.Backend: the application's, with the
// history module's compaction.
type backend struct {
	*application.Services
}

func (b backend) ModsCompact(ctx context.Context, sessionID, instructions string) error {
	m, ok := b.Module("history").(*history.Module)
	if !ok {
		return b.Services.ModsCompact(ctx, sessionID, instructions)
	}
	_, err := m.Compact(ctx, history.CompactOptions{SessionID: sessionID, Instructions: instructions})
	return err
}

// controllerAttached reports whether a controller client is attached to
// the session now, asked of the session's own daemon.
func controllerAttached(ctx context.Context, s *application.Services, sessionID string) bool {
	list, err := s.SessionAttachments(ctx, sessionID)
	if err != nil {
		return false
	}
	for _, a := range list {
		if a.DetachedAt == nil && a.Role == attachment.Controller {
			return true
		}
	}
	return false
}
