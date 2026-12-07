package usage

import (
	"context"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/event"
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
}

// thinking is the session's alwaysThinkingEnabled.
type thinking int

const (
	thinkingDefault thinking = iota // absent or true: think on models that support it
	thinkingOff                     // false: no reasoning
	// thinkingNoSummary: showThinkingSummaries false, reasoning without
	// its summary (Claude Code's display "omitted").
	thinkingNoSummary
)

func thinkingPref(snap *settings.Snapshot) thinking {
	if snap == nil {
		return thinkingDefault
	}
	if v, set := snap.Bool(settings.KeyThinking); set && !v {
		return thinkingOff
	}
	if v, set := snap.Bool(settings.KeyThinkingSummaries); set && !v {
		return thinkingNoSummary
	}
	return thinkingDefault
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
// the primary itself, duplicates, unknown providers and models the
// settings do not allow (availableModels, deniedModels) are left out.
func (m *Module) fallbackChain(ctx context.Context, provider string, primary providers.ModelInfo, snap *settings.Snapshot) []fbTarget {
	var refs []string
	if snap != nil {
		refs = snap.FallbackModels()
	}
	if len(refs) == 0 {
		if p, info, ok := m.catalog.Fallback(ctx, provider); ok {
			return m.keepTargets(provider, primary, snap, []fbTarget{{p, info}})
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
		} else {
			p, mod = m.catalog.ResolveRef(ctx, provider, r)
		}
		if p == "" || mod == "" {
			continue
		}
		rctx, cancel := context.WithTimeout(ctx, resolveTimeout)
		info, _, _ := m.catalog.Resolve(rctx, p, mod)
		cancel()
		out = append(out, fbTarget{p, info})
	}
	return m.keepTargets(provider, primary, snap, out)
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
		d := ""
		if reason == providers.FallbackNotFound && detail != "" {
			if r := []rune(detail); len(r) > 300 {
				detail = string(r[:300]) + "…"
			}
			d = " (" + detail + ")"
		}
		return "Switched to " + to + " because " + from + " is not available" + d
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
	chain := m.fallbackChain(ctx, cs.ProviderName, primary, snap)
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
	k := activeSteps(states)
	from := fbTarget{cs.ProviderName, primary}
	if k > 0 {
		from = chain[k-1]
		fb, err := m.app.Providers().Get(from.provider)
		if err != nil {
			return
		}
		cs.Provider = fb
		m.apply(cs, from.provider, from.info, want, think)
	}
	sessionID, turnID, iteration := cs.SessionID, cs.TurnID, cs.Iteration
	evCtx := context.WithoutCancel(ctx)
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
		fromRef := dto.ModelRef{Provider: prev.provider, Model: prev.info.ID}
		toRef := dto.ModelRef{Provider: t.provider, Model: t.info.ID}
		next = &providers.WithFallback{
			Primary:  primaryProv,
			Fallback: fb,
			State:    states[i],
			Rewrite: func(req *providers.Request) {
				c := agent.CallState{Request: req}
				m.apply(&c, t.provider, t.info, want, think)
			},
			OnSwitch: func(cause error) {
				reason, kind, detail := providers.FallbackReason(cause), "", ""
				if pe, ok := providers.AsError(cause); ok {
					kind, detail = string(pe.Kind), pe.Msg
				}
				_ = m.app.Events().Durable(evCtx, sessionID, event.ModelFallback, map[string]any{
					"turn_id": turnID, "iteration": iteration, "from": fromRef, "to": toRef,
					"reason": providers.Sanitize(cause.Error(), 512), "error_kind": kind,
					"fallback_reason": reason,
					"notice":          FallbackNotice(reason, prev.info.ID, t.info.ID, providers.Sanitize(detail, 512)),
				})
			},
		}
	}
	if next != nil {
		cs.Provider = next
	}
}
