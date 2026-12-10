// Package wire gives the daemon's mod hosts area 4's UI record
// (internal/mods/render.Session) through application.RegisterModsUI:
// the application package cannot import render (render → protocol/dto
// → application).
package wire

import (
	"context"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/mods/render"
)

func init() {
	application.RegisterModsUI(func(id string, s *application.Services, debugf, errorf func(string)) application.ModsUI {
		return ui{render.NewSession(id, s.Events(), debugf, errorf)}
	})
}

type ui struct{ *render.Session }

func (u ui) SetAsk(fn func(ctx context.Context, e host.Value) (host.Value, error)) { u.Ask = fn }
