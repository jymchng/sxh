package usage

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/domain/attachment"
	"github.com/sxh-io/sxh/internal/protocol/dto"
	"github.com/sxh-io/sxh/internal/protocol/jsonrpc"
	"github.com/sxh-io/sxh/internal/protocol/methods"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/server"
)

// Capability strings advertised in runtime.capabilities.features.
var Features = []string{"model_list", "model_switch", "effort", "usage", "cost", "model_fallback",
	"provider_base_url", "cost_basis", "usage_stats", "prompt_cache",
	"api_system_items"}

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
		{Method: methods.ModelList, Role: obs, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID string `json:"session_id"`
			}
			if e := server.DecodeParams(params, &p); e != nil {
				return nil, e
			}
			m, e := mod()
			if e != nil {
				return nil, e
			}
			res, err := m.ModelList(ctx, p.SessionID)
			if err != nil {
				return nil, server.MapError(err)
			}
			return res, nil
		}},
		{Method: methods.SessionUsage, Role: obs, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				SessionID       string `json:"session_id"`
				IncludeChildren bool   `json:"include_children"`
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
			if _, err := s.App().SessionGet(ctx, p.SessionID); err != nil {
				return nil, server.MapError(err)
			}
			res, err := m.usage.Session(ctx, p.SessionID, p.IncludeChildren)
			if err != nil {
				return nil, server.MapError(err)
			}
			return res, nil
		}},
		{Method: methods.RuntimeUsage, Role: obs, Handler: func(ctx context.Context, params json.RawMessage) (any, *jsonrpc.Error) {
			var p struct {
				Since    string `json:"since"`
				Stats    bool   `json:"stats"`
				Timezone string `json:"timezone"`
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
			return res, nil
		}},
	}
}

// ModelList builds the model.list result. With sessionID the session's
// effective selection is included (the session must exist).
func (m *Module) ModelList(ctx context.Context, sessionID string) (*dto.ModelListResult, error) {
	var sessCfg map[string]string
	if sessionID != "" {
		sess, err := m.app.SessionGet(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		sessCfg = sess.Config
		// Discovery for a session goes through its project's settings
		// env (proxy, key, base URL; NET-23).
		ctx = m.app.WithSessionEnv(ctx, sess)
	}
	ctx, cancel := context.WithTimeout(ctx, listTimeout)
	defer cancel()
	levels := m.app.EffortLevels()
	defProv, defModel := m.catalog.Default()
	out := &dto.ModelListResult{
		Default:      dto.ModelRef{Provider: defProv, Model: defModel},
		Models:       []dto.Model{},
		Providers:    []dto.ModelProvider{},
		EffortLevels: levels,
	}
	for _, name := range m.catalog.Providers() {
		spec, _ := m.catalog.Spec(name)
		ms, auth := m.catalog.Models(ctx, name)
		mp := dto.ModelProvider{Name: name, Type: spec.Type, DefaultModel: spec.DefaultModel, Authoritative: auth,
			BaseURL: publicBaseURL(spec.Type, m.cfg.Providers.Registry[name].BaseURL)}
		if fp, fi, ok := m.catalog.Fallback(ctx, name); ok {
			mp.FallbackModel = &dto.ModelRef{Provider: fp, Model: fi.ID}
		}
		out.Providers = append(out.Providers, mp)
		for _, mi := range ms {
			out.Models = append(out.Models, modelDTO(mi, mi.ID == spec.DefaultModel || hasAlias(mi, spec.DefaultModel), levels))
		}
	}
	if sessCfg != nil {
		sm := m.SessionModel(ctx, sessCfg)
		out.Session = &sm
	}
	return out, nil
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
		Aliases: mi.Aliases, Priced: mi.Priced(), Source: mi.Source, Default: isDefault,
	}
	if mi.SupportsEffort {
		d.EffortLevels = append([]string(nil), levels...)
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
