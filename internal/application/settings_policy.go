package application

import (
	"context"

	"github.com/sxh-io/sxh/internal/settings"

	"github.com/sxh-io/sxh/internal/domain/session"
)

// The model keys of the settings files (docs/config.md): availableModels,
// deniedModels, enforceAvailableModels, availableModelsMatch, effortLevel,
// modelSettings.<model>.effortLevel, maxEffortLevel and language, with the
// rules internal/settings implements (policy.go).

// validateModel refuses session.configure {model} for a model the
// settings do not allow, with Claude Code's text as the message and, as
// the error data, the line its print mode shows before it continues on
// the default model ("Model "x" is restricted by your organization's
// settings. Using <default> instead.").
func (m *settingsModule) validateModel(ctx context.Context, c ConfigCheck) error {
	if c.Value == "" || c.Session == nil {
		return nil
	}
	snap := m.sessionSnapshot(ctx, c.Session.ID, c.Session.WorkspacePath)
	prov, model := m.s.resolveModelRef(ctx, c.Effective(ConfigProvider), c.Value)
	if prov == "" {
		prov = m.s.provReg.DefaultName()
	}
	defProv := m.s.provReg.DefaultName()
	def := m.s.providerModel(defProv)
	isDefault := prov == defProv && model == def
	if ok, _ := snap.ModelAllowed(model, isDefault); !ok {
		return NewCodedError(codeInvalidParams, settings.ModelRestricted(c.Value), settings.ModelRestrictedNotice(c.Value, def))
	}
	return nil
}

// settingsModelAllowed reports whether the settings allow a model for a
// session (true without a settings module).
func (s *Services) settingsModelAllowed(sess *session.Session, model string, isDefault bool) bool {
	m := s.settingsMod()
	if m == nil || sess == nil {
		return true
	}
	ok, _ := m.sessionSnapshot(context.Background(), sess.ID, sess.WorkspacePath).ModelAllowed(model, isDefault)
	return ok
}

// settingsEffort is the effort of a session's call to model: its own
// effort, else the settings' (modelSettings, then effortLevel), clamped
// to maxEffortLevel.
func (s *Services) settingsEffort(sess *session.Session, model string) string {
	m := s.settingsMod()
	if m == nil || sess == nil {
		return sess.Config[ConfigEffort]
	}
	return m.sessionSnapshot(context.Background(), sess.ID, sess.WorkspacePath).Effort(model, sess.Config[ConfigEffort])
}

// systemWithLanguage appends the "language" section of the settings to a
// session's system prompt.
func (s *Services) systemWithLanguage(sess *session.Session, system string) string {
	m := s.settingsMod()
	if m == nil || sess == nil {
		return system
	}
	sec := m.sessionSnapshot(context.Background(), sess.ID, sess.WorkspacePath).LanguageSection()
	if sec == "" {
		return system
	}
	if system == "" {
		return sec
	}
	return system + "\n\n" + sec
}
