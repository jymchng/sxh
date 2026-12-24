package usage

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/sxh-io/sxh/internal/netx"
	"net/url"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/server"
	"github.com/sxh-io/sxh/internal/settings"
)

// Capability strings advertised in runtime.capabilities.features.
var Features = []string{"model_list", "model_switch", "effort", "usage", "cost", "model_fallback", "model_default_effort", "effort_source",
	"provider_base_url", "cost_basis", "usage_stats", "model_refresh", "model_ref", "model_picker", "model_notice", "prompt_cache", "api_key_fingerprint", "per_turn_effort",
	"api_system_items", "fast_mode", "fast_mode_price", "session_fast_mode_state", "prompt_cache_state", "rate_limits", "usage_attribution", "usage_web_search", "usage_safety_stops", "usage_default_max_tokens", "model_aliases", "usage_until_turn"}

// controllerRole is the role of the session-changing methods.
const controllerRole = attachment.Controller

// listTimeout bounds model.list (discovery is cached and per-fetch
// bounded; this caps the worst case of several providers).
const listTimeout = 5 * time.Second

func init() {
	server.RegisterRoutes("models", routes)
	server.RegisterFeatures(Features...)
}

func routes(s *server.Server) []server.RouteSpec {
	obs := attachment.Observer
	mod := func() (*Module, *jsonrpc.Error) {
		m := FromServices(s.App())
		if m == nil {
			return nil, jsonrpc.InternalError("usage module not loaded")
		}
		return m, nil
	}
	return []server.RouteSpec{
		fastModeRoute(s, mod),
		{Method: methods.ModelList, Role: obs, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
				// Refresh fetches the endpoint listings again before
				// answering; Provider limits that to one provider.
				Refresh  bool   `json:"refresh"`
				Provider string `json:"provider"`
			}
			if e := server.DecodeParams(params, &p); e != nil {
				return nil, e
			}
			m, e := mod()
			if e != nil {
				return nil, e
			}
			if p.Provider != "" {
				if _, ok := m.catalog.Spec(p.Provider); !ok {
					return nil, jsonrpc.InvalidParams("unknown provider " + p.Provider)
				}
			}
			res, err := m.modelList(ctx, p.SessionID, p.Refresh, p.Provider)
			if err != nil {
				return nil, server.MapError(err)
			}
			return res, nil
		}},
		{Method: methods.SessionUsage, Role: obs, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID       string `json:"session_id"`
				IncludeChildren bool   `json:"include_children"`
				UntilTurn       string `json:"until_turn"`
			}
			if e := server.DecodeParams(params, &p); e != nil {
				return nil, e
			}
			if p.SessionID == "" {
				return nil, jsonrpc.InvalidParams("session_id is required")
			}
			m, e := mod()
			if e != nil {
				return nil, e
			}
			sess, err := s.App().SessionGet(ctx, p.SessionID)
			if err != nil {
				return nil, server.MapError(err)
			}
			res, err := m.usage.SessionUntil(ctx, p.SessionID, p.IncludeChildren, p.UntilTurn)
			if err != nil {
				return nil, server.MapError(err)
			}
			m.fillDefaultMaxTokens(ctx, res.ByModel)
			res.PromptCache = m.PromptCache(p.SessionID)
			prov, _ := m.app.ModelSelection(sess)
			res.RateLimits = RateLimitWindows(m.defaultProvider(prov))
			return res, nil
		}},
		{Method: methods.RuntimeUsage, Role: obs, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Since    string `json:"since"`
				Stats    bool   `json:"stats"`
				Timezone string `json:"timezone"`
				// Attribution adds the 24-hour and 7-day breakdown;
				// SessionID tunes its recommendations to that session.
				Attribution bool   `json:"attribution"`
				SessionID   string `json:"session_id"`
			}
			if e := server.DecodeParams(params, &p); e != nil {
				return nil, e
			}
			since, err := ParseSince(p.Since, time.Now())
			if err != nil {
				return nil, jsonrpc.InvalidParams(err.Error())
			}
			loc := time.UTC
			if p.Timezone != "" {
				if loc, err = time.LoadLocation(p.Timezone); err != nil || p.Timezone == "Local" {
					return nil, jsonrpc.InvalidParams("timezone: unknown IANA time zone " + p.Timezone)
				}
			}
			m, e := mod()
			if e != nil {
				return nil, e
			}
			res, err := m.usage.Runtime(ctx, since)
			if err != nil {
				return nil, server.MapError(err)
			}
			if p.Stats {
				if res.Stats, err = m.usage.Stats(ctx, since, loc); err != nil {
					return nil, server.MapError(err)
				}
			}
			res.RateLimits = RateLimitWindows("")
			if p.Attribution {
				opt := AttributionOptions{}
				if p.SessionID != "" {
					sess, err := s.App().SessionGet(ctx, p.SessionID)
					if err != nil {
						return nil, server.MapError(err)
					}
					opt.Effort = sess.Config[application.ConfigEffort]
				}
				if res.Attribution, err = m.usage.Attribution(ctx, opt); err != nil {
					return nil, server.MapError(err)
				}
			}
			return res, nil
		}},
	}
}

// ModelList builds the model.list result. With sessionID the session's
// effective selection is included (the session must exist).
func (m *Module) ModelList(ctx context.Context, sessionID string) (*dto.ModelListResult, error) {
	return m.modelList(ctx, sessionID, false, "")
}

// refreshTimeout bounds the fetches of model.list {refresh: true}.
const refreshTimeout = 15 * time.Second

// modelList is ModelList; refresh fetches the endpoint listings again
// first (of one provider, or of all when provider is "").
func (m *Module) modelList(ctx context.Context, sessionID string, refresh bool, provider string) (*dto.ModelListResult, error) {
	var sessCfg map[string]string
	// The default model of a provider under the session's settings.
	policy := func(_, def string) string { return def }
	chosen := false
	if sessionID != "" {
		sess, err := m.app.SessionGet(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		policy = func(prov, def string) string { return m.app.PolicyDefault(sess, prov, def) }
		// What the next call uses: the session's configuration, then
		// the "model" of its settings files.
		sessCfg = map[string]string{application.ConfigEffort: sess.Config[application.ConfigEffort]}
		sessCfg[application.ConfigProvider], sessCfg[application.ConfigModel] = m.app.ModelSelection(sess) // an alias stays one ("configured")
		// A model the session, ANTHROPIC_MODEL or the settings chose,
		// not the provider's default: reported as configured.
		chosen = sess.Config[application.ConfigModel] != "" ||
			sessCfg[application.ConfigModel] != policy(sessCfg[application.ConfigProvider],
				m.catalog.EffectiveDefault(m.app.WithSessionEnv(ctx, sess), sessCfg[application.ConfigProvider]))
		// Discovery for a session goes through its project's settings
		// env (proxy, key, base URL; NET-23).
		ctx = m.app.WithSessionEnv(ctx, sess)
	}
	if refresh {
		rctx, rcancel := context.WithTimeout(ctx, refreshTimeout)
		m.catalog.Refresh(rctx, provider) // failures show in providers[].discovery
		rcancel()
	}
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	levels := m.app.EffortLevels()
	defProv, defModel := m.catalog.DefaultFor(ctx)
	defModel = policy(defProv, defModel)
	out := &dto.ModelListResult{
		Default:      dto.ModelRef{Provider: defProv, Model: defModel},
		Models:       []dto.Model{},
		Providers:    []dto.ModelProvider{},
		EffortLevels: levels,
	}
	for _, name := range m.catalog.Providers() {
		spec, _ := m.catalog.Spec(name)
		ms, auth := m.catalog.Models(ctx, name)
		pc := m.cfg.Providers.Registry[name]
		def := m.catalog.EffectiveDefault(ctx, name)
		if def == "" && len(ms) > 0 {
			def = ms[0].ID // a provider that only discovers its models
		}
		def = policy(name, def)
		mp := dto.ModelProvider{Name: name, Type: spec.Type, DefaultModel: def, Authoritative: auth,
			BaseURL: publicBaseURL(spec.Type, pc.BaseURL), AllowedModels: pc.AllowedModels, Auth: authSource(pc)}
		if mp.Auth == "env" {
			mp.AuthEnv = pc.APIKeyEnv
		}
		var dst *providers.DiscoveryStatus
		if st, ok := m.catalog.Discovery(ctx, name); ok {
			mp.Discovery = discoveryDTO(st)
			dst = &st
		}
		m.keyProblem(ctx, &mp, pc, lookupOf(ctx), dst)
		if fp, fi, ok := m.catalog.Fallback(ctx, name); ok {
			mp.FallbackModel = &dto.ModelRef{Provider: fp, Model: fi.ID}
		}
		out.Providers = append(out.Providers, mp)
		if m.catalog.ClaudeFamilies(ctx, name) {
			// Claude Code's family rows (feature model_aliases).
			out.Models = append(out.Models, withFamilyRows(m.familyRows(ctx, name, def, levels), ms, def, levels)...)
			continue
		}
		for _, mi := range ms {
			out.Models = append(out.Models, modelDTO(mi, mi.ID == def || hasAlias(mi, def), levels))
		}
	}
	if out.Default.Model == "" {
		out.Default.Model = m.catalog.EffectiveDefault(ctx, defProv)
	}
	if sessCfg != nil {
		sm := m.SessionModel(ctx, sessCfg)
		if sm.Configured == "" && chosen {
			sm.Configured = sessCfg[application.ConfigModel]
		}
		sm.FastModel, sm.FastPreview, sm.FastPrice = m.fastTarget(ctx, sm.Provider, sm.Model)
		if sess, err := m.app.SessionGet(ctx, sessionID); err == nil && sess != nil {
			sm.FastModeState, sm.FastModeDisabledReason = m.app.FastModeState(ctx, sess, sm.Provider, sm.Model)
			sm.KeyFingerprint = m.app.KeyFingerprint(ctx, sess)
			sm.KeyFingerprintAtStart = sess.Config[application.ConfigAPIKeyFingerprint]
			lookup := netx.Aliased(nil)
			if e := m.app.SessionNetEnv(ctx, sess); e != nil && e.Lookup() != nil {
				lookup = netx.Aliased(e.Lookup())
			}
			if level, set := envEffort(lookup); set {
				// CLAUDE_CODE_EFFORT_LEVEL overrides the session's effort.
				raw, _ := lookup(EnvEffortLevel)
				sm.EffortEnv, sm.EffortEnvLevel = raw, level
				if level == "" {
					sm.EffortEnvLevel = "auto"
				}
			}
		}
		snap, serr := m.app.SettingsForSession(ctx, sessionID)
		if serr != nil {
			snap = nil
		}
		sm.EffortLevel, sm.EffortSource = effectiveEffort(snap, sm)
		out.Session = &sm
		if snap != nil {
			m.applyPickerSettings(ctx, out, snap)
			applyFamilyNames(out, m.app.SessionEnvLookup(ctx, sessionID))
		}
	}
	return out, nil
}

// lookupOf is the environment of ctx's requests (nil: the daemon's).
func lookupOf(ctx context.Context) func(string) (string, bool) {
	if e := netx.EnvFrom(ctx); e != nil && e.Lookup() != nil {
		return e.Lookup()
	}
	return nil
}

// keyProblem fills the provider's key source when it is the stored key,
// and why its models cannot be listed for lack of a key or because the
// endpoint refused it (/model shows KeyHint under the provider).
func (m *Module) keyProblem(ctx context.Context, mp *dto.ModelProvider, pc config.ProviderConfig, lookup func(string) (string, bool), st *providers.DiscoveryStatus) {
	if pc.Type != "openai" && pc.Type != "anthropic" {
		return
	}
	fix := "run `sxh auth set " + mp.Name + "`"
	if pc.APIKeyEnv != "" {
		// A session takes the keys of the shell that starts or resumes
		// it (OWN-100).
		fix = "export " + pc.APIKeyEnv + " and start sxh from that shell, or " + fix
	}
	if m.app.ProviderKeyMissing(ctx, mp.Name, lookup) {
		mp.KeyProblem = "missing"
		mp.KeyHint = "no API key · " + fix
		return
	}
	if pc.APIKeyHelper == "" && pc.CustomHeadersHelper == "" && pc.APIKeyFrom(lookup) == "" && !pc.HasAuthHeader() {
		mp.Auth = "stored"
	}
	if st != nil && !st.OK && (st.HTTPStatus == 401 || st.HTTPStatus == 403) {
		mp.KeyProblem = "rejected"
		mp.KeyHint = fmt.Sprintf("the API key was refused (%d) · %s", st.HTTPStatus, fix)
	}
}

// authSource names where a provider's credentials come from.
func authSource(pc config.ProviderConfig) string {
	switch {
	case pc.APIKeyHelper != "":
		return "helper"
	case pc.APIKeyEnv != "":
		return "env"
	case pc.HasAuthHeader():
		return "headers"
	}
	return ""
}

func discoveryDTO(st providers.DiscoveryStatus) *dto.ModelDiscovery {
	d := &dto.ModelDiscovery{State: "pending", Error: st.Err}
	switch {
	case st.OK && st.Stale:
		d.State = "stale"
	case st.OK:
		d.State = "ok"
	case st.Err != "":
		d.State = "failed"
	}
	if !st.FetchedAt.IsZero() {
		d.FetchedAt = st.FetchedAt.UTC().Format(time.RFC3339)
	}
	return d
}

// publicBaseURL is the endpoint a provider adapter calls, for display:
// the configured base_url (else the adapter default) without user
// info, query or fragment, so no credential leaks to clients.
func publicBaseURL(typ, configured string) string {
	raw := strings.TrimSpace(configured)
	if raw == "" {
		switch typ {
		case "openai":
			raw = "https://api.openai.com/v1"
		case "anthropic":
			raw = "https://api.anthropic.com"
		default:
			return ""
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	u.User, u.RawQuery, u.Fragment, u.ForceQuery = nil, "", "", false
	return strings.TrimSuffix(u.String(), "/")
}

// nativeDefaultEffort is the level a model reasons at when a call sends
// no effort: the Anthropic API's default for models with adaptive
// thinking is high (Claude Code's "High effort (default)"), medium for
// the 5.5 models (providers.DefaultEffortFor); an
// OpenAI-compatible reasoning model defaults to medium
// (reasoning_effort). "" when the provider's default is not known or is
// not one of the daemon's levels.
func nativeDefaultEffort(mi providers.ModelInfo, levels []string) string {
	want := ""
	switch mi.ThinkingMode {
	case providers.ThinkingAdaptive:
		want = providers.DefaultEffortFor(mi.ID)
	case providers.ThinkingNone:
		want = "medium"
	}
	for _, l := range levels {
		if l == want {
			return want
		}
	}
	return ""
}

func hasAlias(mi providers.ModelInfo, name string) bool {
	for _, a := range mi.Aliases {
		if a == name {
			return true
		}
	}
	return false
}

func modelDTO(mi providers.ModelInfo, isDefault bool, levels []string) dto.Model {
	d := dto.Model{
		Provider: mi.Provider, Model: mi.ID, Display: mi.Display,
		ContextWindow: mi.ContextWindow, MaxOutput: mi.MaxOutput,
		SupportsEffort: mi.SupportsEffort, SupportsThinking: mi.SupportsThinking,
		RejectsDisabledThinking: mi.RejectsDisabledThinking,
		Aliases:                 mi.Aliases, Priced: mi.Priced(), Source: mi.Source, Default: isDefault,
	}
	if mi.SupportsEffort {
		d.EffortLevels = append([]string(nil), levels...)
		d.DefaultEffort = nativeDefaultEffort(mi, levels)
		d.EffortCostIndex = mi.EffortCostIndex
	}
	if p := mi.Pricing; p != nil {
		d.Pricing = &dto.ModelPricing{
			InputPerMTok: p.InputPerMTok, OutputPerMTok: p.OutputPerMTok,
			CacheReadPerMTok: p.CacheReadPerMTok, CacheWritePerMTok: p.CacheWritePerMTok,
			CacheWrite1hPerMTok: p.CacheWrite1hPerMTok,
		}
		if f := p.Factor(); f != 1 {
			d.Pricing.Multiplier = &f
		}
	}
	return d
}

// effectiveEffort is the level a session's calls use and its source
// (model.list's effort_level and effort_source): the environment
// override, else the session's pick, the per-model setting or
// effortLevel, each clamped by maxEffortLevel (source "cap").
func effectiveEffort(snap *settings.Snapshot, sm dto.SessionModel) (string, string) {
	if snap != nil && snap.LockedEffort() != "" {
		return snap.EffortSource(sm.Model, "")
	}
	if sm.EffortEnv != "" {
		if sm.EffortEnvLevel == "auto" {
			return "", "env"
		}
		if snap == nil {
			return sm.EffortEnvLevel, "env"
		}
		if e := snap.Effort(sm.Model, sm.EffortEnvLevel); e != sm.EffortEnvLevel {
			return e, settings.EffortFromCap
		}
		return sm.EffortEnvLevel, "env"
	}
	if snap == nil {
		if sm.Effort != "" {
			return sm.Effort, settings.EffortFromSession
		}
		return "", ""
	}
	return snap.EffortSource(sm.Model, sm.Effort)
}
