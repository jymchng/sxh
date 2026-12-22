package usage

import (
	"context"
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
)

// The fallback models of a turn, as Claude Code 2.1.337 uses
// fallbackModel (and --fallback-model): models tried in order when the
// main model is overloaded or unavailable; "default" is the default
// model. Without the setting the provider's fallback_model applies.
// The main model is tried again at the start of each turn.

// fbTarget is one step of the fallback chain.
type fbTarget struct {
	provider string
	info     providers.ModelInfo
	// stepDown: the previous model of a family alias (stepDown).
	stepDown bool
}

func (t fbTarget) key() string { return t.provider + "/" + t.info.ID }

// stepMemory is what a session knows about the newest model of its
// family alias (Claude Code 2.1.353, probes of 2026-12-21, capture
// cc-2.1.353/model-step-down "after an answered turn"):
//   - once the model answered, an error that cannot be retried (any 403,
//     an unrecognized 400) no longer steps down: it is the turn's error.
//     A 404 still steps down, every turn;
//   - after a last-resort step down the later turns go to the previous
//     model without asking the refused one again, and each writes the
//     notice again.
//
// Only one model is remembered as refused: the one the latest step down
// left, and only when that step was a last resort (a model that is not
// available clears it). Two refusals in a turn (Claude Code 2.1.354,
// claude-opus-5-6 then claude-opus-5-5 with a 403) hence ask the newest
// again every turn and skip the second (capture
// cc-2.1.354/models56-step-down).
//
// A configured fallback model has no such memory. The memory lasts as
// long as the daemon runs, as Claude Code's lasts for its process.
type stepMemory struct {
	answered map[string]bool
	refused  stepRefusal
}

// stepRefusal is a remembered last-resort refusal of the model key
// ("provider/model"; "" = none).
type stepRefusal struct{ key, kind, cause, detail string }

func (m *Module) stepMem(sessionID string) *stepMemory {
	if m.steps == nil {
		m.steps = map[string]*stepMemory{}
	}
	sm := m.steps[sessionID]
	if sm == nil {
		sm = &stepMemory{answered: map[string]bool{}}
		m.steps[sessionID] = sm
	}
	return sm
}

// noteAnswered records that a model answered in the session.
func (m *Module) noteAnswered(sessionID, provider, model string) {
	if sessionID == "" || model == "" {
		return
	}
	m.mu.Lock()
	m.stepMem(sessionID).answered[provider+"/"+model] = true
	m.mu.Unlock()
}

// setRefused remembers r as the session's refused model and returns the
// one remembered before.
func (m *Module) setRefused(sessionID string, r stepRefusal) (old stepRefusal) {
	m.mu.Lock()
	defer m.mu.Unlock()
	sm := m.stepMem(sessionID)
	old, sm.refused = sm.refused, r
	return old
}

// activeSteps is the number of leading fallback steps that took over.
func activeSteps(fbs []*providers.FallbackState) int {
	n := 0
	for _, s := range fbs {
		if !s.Active() {
			break
		}
		n++
	}
	return n
}

// fallbackChain resolves the session's fallback models for a call to
// primary on provider: fallbackModel of the settings (the flag scope,
// i.e. --fallback-model, first), else the provider's fallback_model.
// References are "provider/model", aliases or ids, and "default";
// an alias stands for its family's newest allowed model;
// the primary itself, duplicates, unknown providers and models the
// settings do not allow (availableModels, deniedModels) are left out.
func (m *Module) fallbackChain(ctx context.Context, sess *session.Session, provider string, primary providers.ModelInfo, snap *settings.Snapshot) []fbTarget {
	var refs []string
	if snap != nil {
		refs = snap.FallbackModels()
	}
	if len(refs) == 0 {
		if p, info, ok := m.catalog.Fallback(ctx, provider); ok {
			return m.keepTargets(provider, primary, snap, []fbTarget{{provider: p, info: info}})
		}
		return nil
	}
	var out []fbTarget
	for _, r := range refs {
		r = strings.TrimSpace(r)
		var p, mod string
		if r == "default" {
			p, mod = m.catalog.Default()
			if mod == "" {
				mod = m.catalog.DefaultModel(p)
			}
			if m.app != nil {
				mod = m.app.PolicyDefault(sess, p, mod)
			}
		} else {
			p, mod = m.catalog.ResolveRef(ctx, provider, r)
		}
		if p == "" || mod == "" {
			continue
		}
		if m.app != nil {
			// "sonnet" is sent as the model id (Claude Code 2.1.339
			// falls back to claude-sonnet-5-5, parity harness).
			mod = m.app.CanonicalModel(ctx, p, mod)
			// An alias whose newest model is not allowed: the newest
			// allowed one of its family (Claude Code 2.1.354).
			if mod = m.app.AllowedModel(sess, p, r, mod); mod == "" {
				continue
			}
		}
		rctx, cancel := context.WithTimeout(ctx, resolveTimeout)
		info, _, _ := m.catalog.Resolve(rctx, p, mod)
		cancel()
		out = append(out, fbTarget{provider: p, info: info})
	}
	return m.keepTargets(provider, primary, snap, out)
}

// stepDown is the fallback of a call whose model a Claude Code family
// alias chose, when no fallback model is configured (or none is left
// after the primary and the models the settings refuse are taken out):
// the previous models of the family, in order (claudemodel.StepDown;
// Claude Code 2.1.354: claude-opus-5-6, claude-opus-5-5,
// claude-opus-5). Claude Code 2.1.352: "Default, opus and sonnet failed every turn when an
// ANTHROPIC_BASE_URL gateway refuses the newest model; turns now move
// to the previous one", and an agent's `model: opus` likewise; probes
// of 2.1.353 (2026-12-20): default, opus, best, opus[1m], sonnet,
// opusplan and fable step down, on api.anthropic.com too; haiku, a
// model named by its id and a family ANTHROPIC_DEFAULT_<FAMILY>_MODEL
// pins do not. The next turn tries the newest model again.
func (m *Module) stepDown(ctx context.Context, cs *agent.CallState, primary providers.ModelInfo, snap *settings.Snapshot) []fbTarget {
	if m.app == nil || cs.SessionID == "" {
		return nil
	}
	sess := m.callSession(ctx, cs)
	if sess == nil {
		return nil
	}
	alias := m.app.ModelAlias(sess)
	if alias == "" {
		return nil
	}
	lookup := netx.LookupFor(ctx)
	for _, plan := range []bool{false, true} {
		from, older, ok := claudemodel.StepDown(alias, plan, lookup)
		if !ok {
			continue
		}
		if from != primary.ID {
			// Fast mode's model instead of the alias's newest: the ones
			// after it (Claude Code 2.1.354: claude-opus-5-5 with
			// fastMode goes to claude-opus-5).
			i := slices.Index(older, primary.ID)
			if i < 0 || !m.app.FastModeStartsOn(sess) {
				continue
			}
			older = older[i+1:]
		}
		// The alias must stand for the built-in model on this provider
		// (not a model of the provider's own that declares the alias).
		if id, ok := m.catalog.ResolveAlias(ctx, cs.ProviderName, alias, plan); !ok || id != from {
			continue
		}
		var out []fbTarget
		for _, to := range older {
			rctx, cancel := context.WithTimeout(ctx, resolveTimeout)
			info, _, _ := m.catalog.Resolve(rctx, cs.ProviderName, to)
			cancel()
			rules := snap
			if m.app.ReplacedDefaultAllowed(sess, cs.ProviderName, from, to) {
				// The default model is exempt from availableModels, and
				// so is the one it replaced (not the ones before).
				rules = nil
			}
			out = append(out, m.keepTargets(cs.ProviderName, primary, rules, []fbTarget{{provider: cs.ProviderName, info: info, stepDown: true}})...)
		}
		return out
	}
	return nil
}

// sessionFallbacks lists the models the session's requests to model move
// to, for a request that is not a turn's (application.ModelFallbackFunc):
// the chain installFallback gives a turn.
func (m *Module) sessionFallbacks(ctx context.Context, sess *session.Session, provider, model string) []application.ModelTarget {
	snap, _ := m.app.SettingsForSession(ctx, sess.ID)
	rctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	primary, _, _ := m.catalog.Resolve(rctx, provider, model)
	cancel()
	if primary.ID == "" {
		primary.ID = model
	}
	chain := m.fallbackChain(ctx, sess, provider, primary, snap)
	if len(chain) == 0 {
		chain = m.stepDown(ctx, &agent.CallState{SessionID: sess.ID, ProviderName: provider}, primary, snap)
	}
	var out []application.ModelTarget
	for _, t := range chain {
		out = append(out, application.ModelTarget{Provider: t.provider, Model: t.info.ID})
	}
	return out
}

// callSession is the session of a call (nil when it has none).
func (m *Module) callSession(ctx context.Context, cs *agent.CallState) *session.Session {
	if m.app == nil || cs.SessionID == "" {
		return nil
	}
	sess, err := m.app.SessionGet(ctx, cs.SessionID)
	if err != nil {
		return nil
	}
	return sess
}

func (m *Module) keepTargets(provider string, primary providers.ModelInfo, snap *settings.Snapshot, in []fbTarget) []fbTarget {
	seen := map[string]bool{provider + "/" + primary.ID: true}
	var out []fbTarget
	for _, t := range in {
		key := t.provider + "/" + t.info.ID
		if t.info.ID == "" || seen[key] {
			continue
		}
		if _, err := m.app.Providers().Get(t.provider); err != nil {
			continue
		}
		if snap != nil {
			if ok, _ := snap.ModelAllowed(t.info.ID, false); !ok {
				continue
			}
		}
		seen[key] = true
		out = append(out, t)
	}
	return out
}

// FallbackNotice is Claude Code's notice of a switch to a fallback model.
func FallbackNotice(reason, from, to, detail string) string {
	switch reason {
	case providers.FallbackNotFound, providers.FallbackDenied:
		// Claude Code 2.1.353 (probe of 2026-12-20, a 404 whose message
		// is "model: x"): "Switched to Opus 5 because Opus 5.5 is not
		// available", with no detail.
		return "Switched to " + to + " because " + from + " is not available"
	case providers.FallbackOverloaded, providers.FallbackServerError:
		return "Switched to " + to + " due to high demand for " + from
	}
	d := ""
	if detail != "" {
		if r := []rune(detail); len(r) > 300 {
			detail = string(r[:300]) + "…"
		}
		d = " (" + detail + ")"
	}
	return "Switched to " + to + " because " + from + " returned an error that could not be retried" + d
}

// installFallback wraps the call's provider with the fallback chain.
// Steps that took over earlier in the turn are skipped: the call goes
// to the last of them directly.
func (m *Module) installFallback(ctx context.Context, cs *agent.CallState, st *turnState, snap *settings.Snapshot, primary providers.ModelInfo, want string, think thinking) {
	chain := m.fallbackChain(ctx, m.callSession(ctx, cs), cs.ProviderName, primary, snap)
	if len(chain) == 0 {
		chain = m.stepDown(ctx, cs, primary, snap)
	}
	m.mu.Lock()
	for len(st.fbs) < len(chain) {
		st.fbs = append(st.fbs, &providers.FallbackState{})
	}
	st.chain = chain
	states := append([]*providers.FallbackState(nil), st.fbs[:len(chain)]...)
	m.mu.Unlock()
	if len(chain) == 0 {
		return
	}
	sessionID, turnID, iteration := cs.SessionID, cs.TurnID, cs.Iteration
	evCtx := context.WithoutCancel(ctx)
	announce := func(prev, t fbTarget, reason, kind, cause, detail string) {
		_ = m.app.Events().Durable(evCtx, sessionID, event.ModelFallback, map[string]any{
			"turn_id": turnID, "iteration": iteration,
			"from":   dto.ModelRef{Provider: prev.provider, Model: prev.info.ID},
			"to":     dto.ModelRef{Provider: t.provider, Model: t.info.ID},
			"reason": providers.Sanitize(cause, 512), "error_kind": kind,
			"fallback_reason": reason,
			"notice":          FallbackNotice(reason, prev.info.ID, t.info.ID, providers.Sanitize(detail, 512)),
			// The same notice with the models' names, as Claude
			// Code words it ("Switched to Opus 5 because Opus 5.5
			// is not available").
			"notice_named": FallbackNotice(reason, modelLabel(prev.info), modelLabel(t.info), providers.Sanitize(detail, 512)),
		})
	}
	primaryKey := cs.ProviderName + "/" + primary.ID
	answered := map[string]bool{}
	if chain[0].stepDown && sessionID != "" {
		m.mu.Lock()
		sm := m.stepMem(sessionID)
		refusal := sm.refused
		refused := refusal.key == primaryKey
		for k := range sm.answered {
			answered[k] = true
		}
		m.mu.Unlock()
		// The session's newest model was refused as a last resort: this
		// turn goes to the previous one at once, with the notice.
		if refused && states[0].Trip() {
			announce(fbTarget{provider: cs.ProviderName, info: primary}, chain[0], providers.FallbackLastResort, refusal.kind, refusal.cause, refusal.detail)
		}
	}
	k := activeSteps(states)
	from := fbTarget{provider: cs.ProviderName, info: primary}
	if k > 0 {
		from = chain[k-1]
		fb, err := m.app.Providers().Get(from.provider)
		if err != nil {
			return
		}
		cs.Provider = fb
		m.apply(cs, from.provider, from.info, want, think)
	}
	// Wrap from the end of the chain: step i falls back to i+1.
	var next providers.Provider
	for i := len(chain) - 1; i >= k; i-- {
		t := chain[i]
		fb, err := m.app.Providers().Get(t.provider)
		if err != nil {
			return
		}
		if next != nil {
			fb = next
		}
		prev := from
		if i > k {
			prev = chain[i-1]
		}
		var primaryProv providers.Provider
		if i == k {
			primaryProv = cs.Provider
		} else {
			p, err := m.app.Providers().Get(prev.provider)
			if err != nil {
				return
			}
			primaryProv = p
		}
		next = &providers.WithFallback{
			Primary:      primaryProv,
			Fallback:     fb,
			State:        states[i],
			StepDown:     t.stepDown,
			NoLastResort: t.stepDown && answered[prev.key()],
			Rewrite: func(req *providers.Request) {
				c := agent.CallState{Request: req}
				m.apply(&c, t.provider, t.info, want, think)
			},
			OnSwitch: func(cause error) {
				reason, kind, detail := providers.FallbackReason(cause), "", ""
				if t.stepDown {
					reason = providers.StepDownReason(cause)
				}
				if pe, ok := providers.AsError(cause); ok {
					kind, detail = string(pe.Kind), pe.Msg
					if d := providers.LastResortDetail(cause); reason == providers.FallbackLastResort && d != "" {
						// Claude Code: "(400 <message>)".
						detail = d
					}
				}
				if !t.stepDown || sessionID == "" {
					announce(prev, t, reason, kind, cause.Error(), detail)
					return
				}
				now := stepRefusal{}
				if reason == providers.FallbackLastResort {
					now = stepRefusal{key: prev.key(), kind: kind, cause: cause.Error(), detail: detail}
				}
				old := m.setRefused(sessionID, now)
				announce(prev, t, reason, kind, cause.Error(), detail)
				// The model stepped down to is the remembered one: it is
				// passed over, with its notice, and stays remembered.
				if old.key == t.key() && i+1 < len(chain) && states[i+1].Trip() {
					m.setRefused(sessionID, old)
					announce(t, chain[i+1], providers.FallbackLastResort, old.kind, old.cause, old.detail)
				}
			},
		}
	}
	if next != nil {
		cs.Provider = next
	}
}

// modelLabel names a model in a notice: a Claude model's name ("Opus
// 5.5"), else the configured display name, else the id.
func modelLabel(info providers.ModelInfo) string {
	if cm, ok := ccprompt.LookupClaudeModel(info.ID); ok {
		return cm.Name
	}
	if info.Display != "" {
		return info.Display
	}
	return info.ID
}
