package application

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"strings"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
)

// ModelTarget names a model of a provider.
type ModelTarget struct{ Provider, Model string }

// ModelFallbackFunc lists the models a session's requests to model move
// to when the endpoint refuses it: the configured fallback models, else
// the earlier models of the family alias that chose it.
type ModelFallbackFunc func(ctx context.Context, sess *session.Session, provider, model string) []ModelTarget

// SetModelFallbacks installs the usage module's ModelFallbackFunc.
func (s *Services) SetModelFallbacks(f ModelFallbackFunc) {
	s.ext.mu.Lock()
	defer s.ext.mu.Unlock()
	s.ext.modelFallbacks = f
}

func (s *Services) modelFallbacks(ctx context.Context, sess *session.Session, provider, model string) []ModelTarget {
	s.ext.mu.RLock()
	f := s.ext.modelFallbacks
	s.ext.mu.RUnlock()
	if f == nil || model == "" {
		return nil
	}
	return f(ctx, sess, provider, model)
}

// FirstPartyProvider reports whether the provider is the Anthropic API
// itself (Claude Code's firstParty with a first-party base URL).
func (s *Services) FirstPartyProvider(ctx context.Context, name string) bool {
	pc, ok := s.cfg.Providers.Registry[name]
	if !ok || pc.Type != "anthropic" {
		return false
	}
	lookup := netx.LookupFor(ctx)
	if v, _ := envx.Aliased(envx.Source(lookup))("_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL"); envTruthyValue(v) {
		return true
	}
	base := strings.TrimSpace(pc.BaseURLFrom(lookup))
	if base == "" {
		return true
	}
	u, err := url.Parse(base)
	return err == nil && strings.EqualFold(u.Hostname(), "api.anthropic.com")
}

func envTruthyValue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// hookDefaultModel is the model of a prompt or agent hook that names
// none (a /goal check is one): the small, fast model where the user
// chose one or the provider is the Anthropic API itself, else the
// session's model — a gateway may not serve the small, fast one (Claude
// Code 2.1.354, probes of 2026-12-22,
// captures/cc-2.1.354/prompt-hook-models). An API key of Anthropic's own
// ("sk-ant-api…") tells that what stands behind the base URL passes
// requests on to Anthropic: then the small, fast model serves too (live,
// 2026-12-23, captures/cc-2.1.354/told/zhm).
func (s *Services) hookDefaultModel(ctx context.Context, sess *session.Session, prov providers.Provider, provName, model string) string {
	if providerKind(prov) == "anthropic" && !s.FirstPartyProvider(ctx, provName) && !smallFastPinned(ctx) && !s.anthropicKey(ctx, provName) {
		return model
	}
	return s.smallFastModel(ctx, sess, prov, provName, model)
}

// anthropicKey reports whether the provider's API key is one of
// Anthropic's.
func (s *Services) anthropicKey(ctx context.Context, provName string) bool {
	return strings.HasPrefix(s.cfg.Providers.Registry[provName].APIKeyFrom(netx.LookupFor(ctx)), "sk-ant-api")
}

// smallFastPinned reports whether the environment names the small, fast
// model.
func smallFastPinned(ctx context.Context) bool {
	lookup := netx.LookupFor(ctx)
	for _, k := range smallFastVars {
		if v, ok := lookup(k); ok && strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

// ToollessRequest completes a question to a session's own model outside
// its conversation (/insights): Claude Code's identity line as the whole
// system prompt, the model's default effort and the session's metadata
// (2.1.354, live, xslash_insights).
func (s *Services) ToollessRequest(ctx context.Context, sessionID string, req providers.Request) (providers.Request, error) {
	sess, err := s.SessionGet(ctx, sessionID)
	if err != nil {
		return req, err
	}
	ms, err := s.modelSettingsNoCache(sess)
	if err != nil {
		return req, err
	}
	identity := ccprompt.IdentityInteractive
	if ms.Headless {
		identity = ccprompt.IdentityAgent
	}
	req.SystemBlocks = []providers.SystemBlock{{Text: identity, Kind: providers.SystemIdentity}}
	req.System = providers.JoinSystem(req.SystemBlocks)
	req.Interactive, req.Metadata = !ms.Headless, s.RequestMetadata(sess)
	if req.Effort == "" && strings.HasPrefix(providers.CanonicalClaude(req.Model), "claude-") {
		req.Effort = providers.DefaultEffortFor(req.Model)
	}
	return req, nil
}

// hookEval is one question to a hook evaluator.
type hookEval struct {
	system, text string
	schema       string
	// transcript puts the session's conversation before the question
	// (Stop, SubagentStop and the /goal check).
	transcript bool
	// first is the model asked first; the session's model and its
	// fallbacks follow.
	first ModelTarget
}

// hookAnswer is an evaluator's answer.
type hookAnswer struct {
	text  string
	used  ModelTarget
	usage *providers.Usage
}

// evaluateHook asks a hook evaluator, as Claude Code 2.1.354 does: the
// hook's model, then, whatever the error, the session's model, then the
// models the session itself falls back to (the configured fallback
// models, else the earlier models of its family alias): "they now also
// try the older model that the conversation falls back to" (D354-71). A
// session model named by its id has none. The last error is returned.
func (s *Services) evaluateHook(ctx context.Context, sess *session.Session, q hookEval) (hookAnswer, error) {
	ms, err := s.modelSettingsNoCache(sess)
	if err != nil {
		return hookAnswer{}, err
	}
	own := ModelTarget{Provider: ms.ProviderName, Model: ms.Model}
	targets := []ModelTarget{q.first}
	add := func(t ModelTarget) {
		for _, have := range targets {
			if have == t {
				return
			}
		}
		targets = append(targets, t)
	}
	add(own)
	for _, t := range s.modelFallbacks(ctx, sess, own.Provider, own.Model) {
		add(t)
	}
	var msgs []providers.Message
	var held int64
	if q.transcript {
		if p, err := s.PreviewRequest(ctx, sess.ID); err == nil {
			msgs = p.Messages
		}
		if last, ok := s.LastResponseUsage(ctx, sess.ID); ok {
			held = last.InputTokens + last.CacheReadTokens + last.CacheCreationTokens + last.OutputTokens
		}
	}
	// Claude Code 2.1.353 sends the evaluator's request as its other side
	// queries (parity probe r3hook, 2026-12-21): the identity line, a
	// block of its own, before the evaluator's prompt; metadata, the
	// model's default effort, an empty tools list, no claude-code beta.
	identity := ccprompt.IdentityInteractive
	if ms.Headless {
		identity = ccprompt.IdentityAgent
	}
	blocks := []providers.SystemBlock{{Text: identity, Kind: providers.SystemIdentity}, {Text: "\n", Kind: providers.SystemGap}, {Text: q.system}}
	meta := s.RequestMetadata(sess)
	var last error
	for _, t := range targets {
		prov, err := s.provReg.Get(t.Provider)
		if err != nil {
			last = err
			continue
		}
		ask := func(msgs []providers.Message) (hookAnswer, error) {
			msgs = append(msgs[:len(msgs):len(msgs)], providers.Message{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: q.text}}})
			req := providers.Request{
				Model: t.Model, System: providers.JoinSystem(blocks), SystemBlocks: blocks, Messages: msgs,
				OutputSchema: json.RawMessage(q.schema), Thinking: providers.ThinkingDisabled,
				Helper: true, Interactive: !ms.Headless, Metadata: meta,
			}
			if strings.HasPrefix(providers.CanonicalClaude(t.Model), "claude-") {
				req.Effort = providers.DefaultEffortFor(t.Model)
			}
			text, usage, err := completeTextUsage(ctx, prov, req)
			return hookAnswer{text: text, used: t, usage: usage}, err
		}
		// The transcript is cut to half the evaluator's context window
		// (Claude Code's H2i), and to a quarter when the provider still
		// finds the request too long.
		cut := msgs
		var window int64
		if len(msgs) > 0 {
			window = s.instructionWindow(ctx, sess, t.Provider, t.Model)
			cut = stopHookTranscript(msgs, held, window, hookTranscriptShare)
		}
		a, err := ask(cut)
		if err != nil && len(msgs) > 0 && promptTooLong(err) {
			// Whatever the usage said, the request did not fit.
			a, err = ask(stopHookTranscript(msgs, 1<<62, window, hookTranscriptShare/2))
		}
		if err == nil {
			return a, nil
		}
		last = err
		if ctx.Err() != nil || errors.Is(err, context.Canceled) {
			break
		}
		s.log.Debug("[hooks] the evaluator's model did not answer", "model", t.Model, "err", err)
	}
	return hookAnswer{used: targets[0]}, last
}
