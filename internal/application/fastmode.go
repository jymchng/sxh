package application

import (
	"context"
	"fmt"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/providers"
)

// ConfigFastMode is Claude Code's fast mode (/fast): "true" asks the
// session's provider for faster output (providers.FastModeSupported,
// docs/protocol/models.md "Fast mode"), "false" turns it off, "" follows
// the settings' fastMode (ignored under fastModePerSessionOptIn).
// Feature "fast_mode".
const ConfigFastMode = "fast_mode"

// FastModeDisabled is Claude Code's CLAUDE_CODE_DISABLE_FAST_MODE.
func FastModeDisabled() bool { return envx.Get("CLAUDE_CODE_DISABLE_FAST_MODE") != "" }

// FastModeOn reports whether a session is in fast mode.
func (s *Services) FastModeOn(ctx context.Context, sess *session.Session) bool {
	if sess == nil || FastModeDisabled() {
		return false
	}
	switch sess.Config[ConfigFastMode] {
	case "true":
		return true
	case "false":
		return false
	}
	m := s.settingsMod()
	if m == nil {
		return false
	}
	snap := m.sessionSnapshot(ctx, sess.ID, sess.WorkspacePath)
	if perSession, _ := snap.Bool("fastModePerSessionOptIn"); perSession {
		return false
	}
	on, _ := snap.Bool("fastMode")
	return on
}

// ProviderType names the wire format of a configured provider:
// "anthropic", "openai" or "" (fake, unknown).
func (s *Services) ProviderType(name string) string {
	p, err := s.provReg.Get(name)
	if err != nil {
		return ""
	}
	return providerKind(p)
}

// fastSpeed is the Request.Speed of a session's call to model.
func (s *Services) fastSpeed(sess *session.Session, prov providers.Provider, model string) string {
	if !s.FastModeOn(context.Background(), sess) || !providers.FastModeSupported(providerKind(prov), model) {
		return ""
	}
	return providers.SpeedFast
}

func validateFastMode(_ context.Context, c ConfigCheck) error {
	switch c.Value {
	case "", "true", "false":
		if c.Value == "true" && FastModeDisabled() {
			return fmt.Errorf("Fast mode is not available")
		}
		return nil
	}
	return fmt.Errorf(`fast_mode must be "true" or "false"`)
}
