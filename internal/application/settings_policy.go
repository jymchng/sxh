package application

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/settings"
)

// The model keys of the settings files (docs/config.md): availableModels,
// deniedModels, enforceAvailableModels, availableModelsMatch, effortLevel,
// modelSettings.<model>.effortLevel, maxEffortLevel and language, with the
// rules internal/settings implements (policy.go).

// validateModel refuses session.configure {model} for a model the
// settings do not allow, with Claude Code's text as the message and, as
// the error data, the line its print mode shows before it continues on
// the default model ("Model "x" is restricted by your organization's
// settings. Using <default> instead."). A family alias whose newest
// model is not allowed is accepted when the settings allow an older one
// (modelRule.named).
func (m *settingsModule) validateModel(ctx context.Context, c ConfigCheck) error {
	if c.Value == "" || c.Session == nil {
		return nil
	}
	cur := *c.Session
	cur.Config = map[string]string{ConfigProvider: c.Effective(ConfigProvider)}
	r := m.s.modelRule(&cur)
	if r == nil {
		return nil
	}
	prov, model := m.s.resolveModelRef(ctx, c.Effective(ConfigProvider), c.Value)
	if prov == "" {
		prov = m.s.provReg.DefaultName()
	}
	if strings.EqualFold(strings.TrimSpace(model), "default") {
		return nil
	}
	use, ok := r.named(prov, model)
	if ok && c.TypedModel && !r.allowed(m.s.canonicalModel(ctx, prov, use)) {
		ok = false // the exempt default model: `/model default` names it
	}
	if !ok {
		_, def, _ := r.defaultModel(prov, true)
		return NewCodedError(codeInvalidParams, settings.ModelRestricted(c.Value), settings.ModelRestrictedNotice(c.Value, def))
	}
	return nil
}

// settingsModelAllowed reports whether the settings allow a model for a
// session (true without a settings module).
func (s *Services) settingsModelAllowed(sess *session.Session, model string) bool {
	r := s.modelRule(sess)
	return r == nil || r.allowed(model)
}

// modelRule chooses models under the settings that restrict them
// (availableModels, enforceAvailableModels, availableModelsMatch,
// deniedModels), as Claude Code 2.1.354 does (offline probes of
// 2026-12-22, docs/cc-parity/captures/cc-2.1.354/model-allowlist/).
// Services.modelRule gives none (nil) when no setting restricts the
// models: every choice then stays as it is.
type modelRule struct {
	s    *Services
	sess *session.Session
	snap *settings.Snapshot
}

func (s *Services) modelRule(sess *session.Session) *modelRule {
	m := s.settingsMod()
	if m == nil || sess == nil {
		return nil
	}
	snap := m.sessionSnapshot(context.Background(), sess.ID, sess.WorkspacePath)
	if snap == nil || !snap.ModelsRestricted() {
		return nil
	}
	return &modelRule{s: s, sess: sess, snap: snap}
}

// allowed reports a model id the settings name.
func (r *modelRule) allowed(id string) bool {
	ok, _ := r.snap.ModelAllowed(id, false)
	return ok && id != ""
}

// allowedOn is allowed for the built-in models tried on provider prov,
// whose own allowedModels applies too.
func (r *modelRule) allowedOn(prov string) func(string) bool {
	pc := r.s.cfg.Providers.Registry[prov]
	return func(id string) bool { return r.allowed(id) && pc.ModelAllowed(id) }
}

// builtIn reports whether the family alias name stands for Claude
// Code's own models on provider prov: an anthropic provider none of
// whose models declares it.
func (r *modelRule) builtIn(prov, name string) bool {
	p, err := r.s.provReg.Get(prov)
	if err != nil || providerKind(p) != "anthropic" {
		return false
	}
	family, _ := strings.CutSuffix(strings.ToLower(strings.TrimSpace(name)), claudemodel.Long)
	for _, mc := range r.s.cfg.Providers.Registry[prov].Models {
		for _, a := range mc.Aliases {
			if strings.EqualFold(a, family) || strings.EqualFold(a, name) {
				return false
			}
		}
	}
	return true
}

// newest is the newest allowed model of the family alias name.
func (r *modelRule) newest(prov, name string) string {
	if !r.builtIn(prov, name) {
		return ""
	}
	return claudemodel.NewestAllowed(name, r.allowedOn(prov))
}

// exempt reports the default model of prov, which the list need not
// name unless the settings say so.
func (r *modelRule) exempt(prov, id string) bool {
	def, _ := r.s.unrestrictedDefault(r.sess, prov)
	return id != "" && sameModel(id, def) && !r.snap.ModelDenied(id) && !r.snap.DefaultModelListed()
}

func sameModel(a, b string) bool {
	trim := func(m string) string {
		return strings.TrimSuffix(strings.ToLower(strings.TrimSpace(m)), claudemodel.Long)
	}
	return trim(a) == trim(b)
}

// named is the model a session runs on when ref names it (--model,
// /model, the model setting, ANTHROPIC_MODEL): ref itself when its model
// is allowed, a family alias's newest allowed model, or the default
// model, which is exempt. ok is false when the settings refuse it: the
// default model then applies.
func (r *modelRule) named(prov, ref string) (model string, ok bool) {
	id := r.s.canonicalModel(context.Background(), prov, ref)
	if r.allowed(id) {
		return ref, true
	}
	if m := r.newest(prov, ref); m != "" {
		return m, true
	}
	if r.exempt(prov, id) && !strings.EqualFold(strings.TrimSpace(ref), "best") {
		return ref, true
	}
	return "", false
}

// skill is the model of a skill's or command's `model:` choice, whose
// model is id: id when allowed, the newest allowed model of the family
// that keeps the alias's context window, the exempt default model, else
// "" (the session's model).
func (r *modelRule) skill(prov, choice, id string) string {
	if r.allowed(id) {
		return id
	}
	if r.builtIn(prov, choice) {
		if m := claudemodel.NewestAllowedLong(choice, r.allowedOn(prov)); m != "" {
			return m
		}
	}
	if r.exempt(prov, id) {
		return id
	}
	return ""
}

// agent is the model of a subagent's choice, whose model is id: id when
// allowed, the family's newest allowed model, else "" (the next choice,
// then the parent's model). The default model is not exempt here.
func (r *modelRule) agent(prov, choice, id string) string {
	if r.allowed(id) {
		return id
	}
	return r.newest(prov, choice)
}

// plan is the model of a mode-dependent alias (opusplan, haiku) in plan
// mode, whose plan model is id: id when allowed, the family's newest
// allowed model, else "" (the alias's working model).
func (r *modelRule) plan(prov, alias, id string) string {
	if r.allowed(id) {
		return id
	}
	return r.newest(prov, claudemodel.AliasFor(alias, true))
}

// defaultModel is the default model of provider prov under the settings
// and, when they block it and everything it could give way to, Claude
// Code's refusal to start. Without pinned the session chose no provider:
// an enforced list may then name a model of another one.
func (r *modelRule) defaultModel(prov string, pinned bool) (provider, model, blocked string) {
	def, _ := r.s.unrestrictedDefault(r.sess, prov)
	provider, model = prov, def
	if r.snap.DefaultModelEnforced() && !r.allowed(def) {
		provider, model = r.enforced(prov, def, pinned)
	}
	if model == "" || !r.snap.DefaultModelBarred(model) {
		return provider, model, ""
	}
	if r.builtIn(provider, "default") {
		current := func(family string) string { return r.s.aliasModel(context.Background(), provider, family) }
		if id := claudemodel.UnblockedDefault(current, r.allowedOn(provider)); id != "" {
			return provider, id, ""
		}
	}
	for _, mc := range r.s.cfg.Providers.Registry[provider].Models {
		if r.allowed(mc.ID) {
			return provider, mc.ID, ""
		}
	}
	if p, id := r.listed(provider, pinned); id != "" {
		return p, id, ""
	}
	return provider, model, r.snap.DefaultModelBlocked(model)
}

// enforced is the default model an enforced availableModels list gives
// instead of def: the model def replaced as default when it is allowed,
// else the first entry's that gives an allowed model.
func (r *modelRule) enforced(prov, def string, pinned bool) (provider, model string) {
	claude := r.builtIn(prov, "default")
	if old := claudemodel.ReplacedDefault(def); claude && old != "" && r.allowedOn(prov)(old) {
		return prov, old
	}
	if p, id := r.listed(prov, pinned); id != "" {
		return p, id
	}
	if claude && r.s.claudeDefault(prov) {
		return prov, claudemodel.EnforcedDefault
	}
	return prov, def
}

// listed is the model of the first availableModels entry that gives an
// allowed one: a model prov lists, a Claude model on an anthropic
// provider, else the name as it is written.
func (r *modelRule) listed(prov string, pinned bool) (provider, model string) {
	models := r.s.cfg.Providers.Registry[prov].Models
	for _, e := range r.snap.AvailableModels() {
		e = strings.TrimSpace(e)
		for _, mc := range models {
			if r.snap.EntryAllows(e, mc.ID) && r.allowed(mc.ID) {
				return prov, mc.ID
			}
		}
		if r.builtIn(prov, e) {
			if id := claudemodel.EntryModel(e, r.allowedOn(prov)); id != "" {
				return prov, id
			}
			continue
		}
		if e == "" || claudemodel.IsAlias(e) || strings.Contains(e, "*") {
			continue
		}
		p, id := r.s.resolveModelRef(context.Background(), prov, e)
		if p == "" {
			p = prov
		}
		if p != prov && pinned || p == prov && len(models) > 0 {
			continue
		}
		if id = r.s.canonicalModel(context.Background(), p, id); r.allowedOn(p)(id) {
			return p, id
		}
	}
	return "", ""
}

// ModelRestriction is the line Claude Code prints when the settings do
// not allow the model a session names and another one runs instead
// ("Model "x" is restricted by your organization's settings. Using y
// instead."), "" when the session runs on what it names.
func (s *Services) ModelRestriction(sess *session.Session) string {
	c := s.chooseModel(sess)
	if c.refused == "" {
		return ""
	}
	return settings.ModelRestrictedNotice(c.refused, c.model)
}

// PolicyDefault is the default model of provider for a session under the
// settings that restrict the models (def without one).
func (s *Services) PolicyDefault(sess *session.Session, provider, def string) string {
	if r := s.modelRule(sess); r != nil {
		if _, model, _ := r.defaultModel(provider, true); model != "" {
			return model
		}
	}
	return def
}

// AllowedModel is the model a reference of the session gives on provider
// under the settings, where id is the model it stands for: id when
// allowed, a family alias's newest allowed model, else "".
func (s *Services) AllowedModel(sess *session.Session, provider, ref, id string) string {
	if r := s.modelRule(sess); r != nil {
		return r.agent(provider, ref, id)
	}
	return id
}

// AllowedPlanModel is the plan-mode model of a mode-dependent alias
// under the settings, where id is the alias's own plan model ("": the
// working model stays).
func (s *Services) AllowedPlanModel(sess *session.Session, provider, alias, id string) string {
	if r := s.modelRule(sess); r != nil && id != "" {
		return r.plan(provider, alias, id)
	}
	return id
}

// ReplacedDefaultAllowed reports that a call to the session's default
// model may step down to the model the default replaced although the
// list names neither: the default is exempt from the list, and the
// model it replaced with it.
func (s *Services) ReplacedDefaultAllowed(sess *session.Session, provider, from, to string) bool {
	r := s.modelRule(sess)
	return r != nil && r.exempt(provider, from) && sameModel(to, claudemodel.ReplacedDefault(from)) && !r.snap.ModelDenied(to)
}

// helperModel is the model of a request that picks its own (the small,
// fast model, a hook's, the advisor's): availableModels does not
// restrict it, and one deniedModels blocks is sent to the session's
// model instead.
func (s *Services) helperModel(sess *session.Session, id, own string) string {
	r := s.modelRule(sess)
	if r == nil || !r.snap.ModelDenied(id) {
		return id
	}
	s.log.Debug("[deniedModels] helper request for " + id + " sent as " + own)
	return own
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
