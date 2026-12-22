package application

import (
	"context"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/settings"
)

// ConfigFastMode is Claude Code's fast mode (/fast): "true" asks the
// session's provider for faster output (providers.FastModeSupported,
// docs/protocol/models.md "Fast mode"), "false" turns it off, "" follows
// the settings' fastMode (ignored under fastModePerSessionOptIn).
// Feature "fast_mode".
const ConfigFastMode = "fast_mode"

// FastModeDisabled is Claude Code's CLAUDE_CODE_DISABLE_FAST_MODE.
func FastModeDisabled() bool { return envx.Get("CLAUDE_CODE_DISABLE_FAST_MODE") != "" }

// ConfigFastModeModel is the model fast mode was turned on for in the
// session (/fast): Fable 5.2 and Mythos 5.2 are fast only then
// (claudemodel.FastOptIn), and no longer after a model switch.
const ConfigFastModeModel = "fast_mode_model"

// FastModeActive reports whether a session's calls to model on prov ask
// for fast output: fast mode is on and the model has it.
func (s *Services) FastModeActive(ctx context.Context, sess *session.Session, provider, model string) bool {
	return s.FastModeOn(ctx, sess) && fastFor(sess, s.ProviderType(provider), model)
}

// fastFor reports whether fast mode, when on, speeds model up in sess.
func fastFor(sess *session.Session, providerType, model string) bool {
	if !providers.FastModeSupported(providerType, model) {
		return false
	}
	return providerType != "anthropic" || !claudemodel.FastOptIn(model) ||
		sess.Config[ConfigFastMode] == "true" && claudemodel.Canonical(sess.Config[ConfigFastModeModel]) == claudemodel.Canonical(model)
}

// Why fast mode is off (Claude Code's fast_mode_disabled_reason).
const (
	FastDisabledByEnv = "disabled_by_env"
	FastNeedsOptIn    = "sdk_opt_in_required"
)

// FastModeNeedsOptIn reports a -p session that did not opt in to fast
// mode: neither --settings nor the managed settings turn it on, or /fast
// off took it back. /fast cannot turn it on there (Claude Code 2.1.354,
// captures/cc-2.1.354/print/fast-mode.txt).
func (s *Services) FastModeNeedsOptIn(ctx context.Context, sess *session.Session) bool {
	return sess != nil && sess.Config[ConfigEntrypoint] == EntrypointHeadless && !FastModeDisabled() && !s.FastModeOn(ctx, sess)
}

// FastModeState is Claude Code's fast_mode_state ("on" or "off") of a
// session on model, and why fast mode is not available to it ("" when it
// is, also on a model without fast output).
func (s *Services) FastModeState(ctx context.Context, sess *session.Session, provider, model string) (state, reason string) {
	switch {
	case FastModeDisabled():
		return "off", FastDisabledByEnv
	case s.FastModeNeedsOptIn(ctx, sess):
		return "off", FastNeedsOptIn
	case s.FastModeActive(ctx, sess, provider, model):
		return "on", ""
	}
	return "off", ""
}

// FastModeOn reports whether a session is in fast mode. A -p session
// takes the settings' fastMode from --settings and the managed settings
// only (Claude Code 2.1.354, probes of 2026-12-22: the user's and the
// project's are ignored there).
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
	if sess.Config[ConfigEntrypoint] == EntrypointHeadless {
		if e := snap.Entry("fastMode"); e == nil || e.Scope != settings.ScopeFlag && e.Scope != settings.ScopeManaged {
			return false
		}
	}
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
	if !s.FastModeOn(context.Background(), sess) || !fastFor(sess, providerKind(prov), model) {
		return ""
	}
	return providers.SpeedFast
}

// fastDefault is the model a session in fast mode starts on instead of
// Claude Code's default Opus when that has no fast output (Claude Code
// 2.1.354: "Staying on Opus 5.5 for fast mode"): nothing names a model,
// or the user's settings name the alias opus. A model named by --model,
// /model, the environment, another settings file, and an Opus that
// ANTHROPIC_DEFAULT_OPUS_MODEL pins are left alone.
func (s *Services) fastDefault(sess *session.Session, rule *modelRule, provider, model string) (string, bool) {
	ctx := context.Background()
	if s.ProviderType(provider) != "anthropic" || claudemodel.Canonical(s.canonicalModel(ctx, provider, model)) != claudemodel.StandardSpeedOpus || !s.FastModeOn(ctx, sess) {
		return "", false
	}
	if v, ok := s.sessionLookup(ctx, sess)(claudemodel.FamilyEnv("opus")); ok && strings.TrimSpace(v) != "" {
		return "", false
	}
	if rule != nil {
		if use, ok := rule.named(provider, providers.FastModeModel); !ok || use != providers.FastModeModel {
			return "", false
		}
	}
	return providers.FastModeModel, true
}

// FastModeStartsOn reports that fast mode chose the session's model
// (fastDefault).
func (s *Services) FastModeStartsOn(sess *session.Session) bool {
	return s.chooseModel(sess).fast != ""
}

// savedOpus reports that the session's model comes from the user
// settings' alias opus.
func (s *Services) savedOpus(sess *session.Session, model string) bool {
	m := s.settingsMod()
	if m == nil || !strings.EqualFold(strings.TrimSuffix(strings.TrimSpace(model), claudemodel.Long), "opus") {
		return false
	}
	_, scope := m.sessionSnapshot(context.Background(), sess.ID, sess.WorkspacePath).String(settings.KeyModel)
	return scope == settings.ScopeUser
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
