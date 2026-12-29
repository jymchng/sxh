package anthropic

import (
	"net/http"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/providers"
)

// The betas of a Messages request, as Claude Code 2.1.339 sends them to
// a base URL the user configured (bundle 2.1.337: the f0 and _0 tables,
// ffr, and the request builder next to "thinking_and_connector_text";
// captures: docs/cc-parity/captures/prompt-caching and prompts).
//
// A headless main call sends, in this order:
//
//	claude-code-20250219, interleaved-thinking-2025-05-14,
//	context-management-2025-06-27, per-turn-control-2026-07-01,
//	mid-conversation-tool-changes-2026-07-01, thinking-token-count-2026-05-13,
//	advanced-tool-use-2025-11-20, effort-2025-11-24
//
// (parity harness, 2026-12-09: 2.1.339 sends neither inline-tools nor
// advisor-tool by default; inline-tools only with CLAUDE_CODE_INLINE_TOOLS
// set). A call with thinking.display "updates" (stream-json and
// interactive sessions) adds thinking-display-updates-2026-08-18 and a
// call on the main conversation in auto mode
// dangerous-tool-use-2026-09-03, interactively and under -p (2.1.351,
// parity harness 2026-12-17; not outside auto mode, nor in a subagent's
// call). An interactive call without a thinking
// display (the one-prompt helpers: title, namer, summary) sends
// redact-thinking-2026-02-12 after interleaved-thinking. The first-party
// API adds prompt-caching-scope, thinking-binding-controls and
// cache-diagnosis (last of all); Anthropic's own host also gets
// mid-conversation-system-clear-at and
// cyber-verification-status-2026-10-26 after advanced-tool-use (2.1.351,
// parity harness plain/api*; the cyber beta by owner decision
// 2026-12-17, docs/differences-from-cc.md). With CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS only
// claude-code, interleaved-thinking and effort are left.
//
// A compaction (summary) request adds fallback-credit-2026-06-01 before
// thinking-display-updates (parity harness, 2026-12-10) for the
// per-turn-control models (providers.PerTurnModel; 2.1.358, live,
// 2026-12-29), except to
// Anthropic's own API host, where sxh sends nothing of Claude Code's
// billing (docs/differences-from-cc.md).
//
// In auto mode a main conversation call carries the "safeguards" body
// field (Claude Code's classifier context) and afk-mode-2026-01-31,
// last in the list (owner decision 2026-12-13, OWN-030; sendsSafeguards).
// ANTHROPIC_BETAS adds its names after context-management.
//
// "metadata.user_id" goes out through an LLM gateway as Claude Code
// 2.1.346 writes it, never to Anthropic's own API host, where only the
// members of CLAUDE_CODE_EXTRA_METADATA are sent (owner decisions
// 2026-12-10 and 2026-12-13, OWN-031; providers.WithMetadata). The
// "diagnostics" body field (telemetry) is never sent.
//
// A beta the endpoint refuses (HTTP 400 or 403 naming it) is dropped for the
// rest of the process and the request is retried once, as Claude Code
// heals a rejected beta.
const (
	betaClaudeCode              = "claude-code-20250219"
	betaContext1M               = "context-1m-2025-08-07"
	betaInterleavedThinking     = "interleaved-thinking-2025-05-14"
	betaRedactThinking          = "redact-thinking-2026-02-12"
	betaMidConvToolChanges      = "mid-conversation-tool-changes-2026-07-01"
	betaInlineTools             = "inline-tools-2026-09-15"
	betaPerTurnControl          = "per-turn-control-2026-07-01"
	betaMidConvSystemClear      = "mid-conversation-system-clear-at-2026-08-21"
	betaThinkingTokenCount      = "thinking-token-count-2026-05-13"
	betaEffort                  = "effort-2025-11-24"
	betaDangerousToolUse        = "dangerous-tool-use-2026-09-03"
	betaThinkingDisplayUpdates  = "thinking-display-updates-2026-08-18"
	betaThinkingBindingControls = "thinking-binding-controls-2026-08-01"
	betaFallbackCredit          = "fallback-credit-2026-06-01"
	// betaCyberVerification goes to api.anthropic.com only (2.1.351).
	betaCyberVerification = "cyber-verification-status-2026-10-26"
	// betaAFKMode goes with the safeguards body field (auto mode).
	betaAFKMode = "afk-mode-2026-01-31"
)

// Environment variables of the beta set (envx aliases).
const (
	envDisableExperimentalBetas = "CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS"
	envDisableInterleaved       = "DISABLE_INTERLEAVED_THINKING"
	envThinkingDisplayUpdates   = "CLAUDE_CODE_THINKING_DISPLAY_UPDATES"
	envInlineTools              = "CLAUDE_CODE_INLINE_TOOLS"
	// envDisableStructuredOutputs turns structured outputs off for a
	// gateway that refuses them (any value, as Claude Code tests it).
	envDisableStructuredOutputs = "CLAUDE_CODE_DISABLE_STRUCTURED_OUTPUTS"
	// envBetas is Claude Code's ANTHROPIC_BETAS: comma-separated beta
	// names added to every request, after context-management (probe
	// 2026-12-13, captures/cc-2.1.346/auth-and-betas).
	envBetas = "ANTHROPIC_BETAS"
	// envAuthToken is Claude Code's ANTHROPIC_AUTH_TOKEN, sent as
	// "Authorization: Bearer <token>" (beside x-api-key when
	// ANTHROPIC_API_KEY is set too; same probe).
	envAuthToken = "ANTHROPIC_AUTH_TOKEN"
	envAPIKey    = "ANTHROPIC_API_KEY"
)

// refusedBetas is the set of betas the endpoint refused.
type refusedBetas struct {
	mu  sync.Mutex
	set map[string]bool
}

func (r *refusedBetas) has(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.set[name]
}

func (r *refusedBetas) add(name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.set == nil {
		r.set = map[string]bool{}
	}
	r.set[name] = true
}

// interleavedThinking is Claude Code's rfr for the Anthropic API: every
// model but claude-3-*.
func interleavedThinking(model string) bool {
	return !strings.Contains(strings.ToLower(model), "claude-3-")
}

// thinkingModel reports a model that thinks: every model but claude-3-*
// (the rule of interleavedThinking, whatever the environment says).
func thinkingModel(model string) bool { return interleavedThinking(model) }

// offersToolSearch reports a tool list that holds ToolSearch.
func offersToolSearch(ts []anthropicTool) bool {
	for _, t := range ts {
		if t.Name == "ToolSearch" {
			return true
		}
	}
	return false
}

// envFalse reports whether name is set to a false value.
func envFalse(lookup func(string) (string, bool), name string) bool {
	if lookup == nil {
		return false
	}
	v, ok := lookup(name)
	if !ok {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "0", "false", "no", "off":
		return true
	}
	return false
}

// wireFacts are the facts of one request its betas depend on.
type wireFacts struct {
	model string
	// long1m: the model was named with the [1m] tag and its window is
	// not 1M already (context-1m-2025-08-07, after claude-code).
	long1m bool
	// experimental: CLAUDE_CODE_DISABLE_EXPERIMENTAL_BETAS is not set.
	experimental bool
	// firstParty: the first-party API with experimental betas.
	firstParty bool
	// anthropicHost: the request goes to Anthropic's own API host
	// (api.anthropic.com), whatever the experimental betas. sxh does not
	// send claude-code-20250219 there: it marks the request as Claude
	// Code's, and Anthropic refuses it for an API key whose account does
	// not cover Claude Code ("Your credit balance is too low", owner's
	// report 2026-12-09; the same request without it is accepted). A
	// gateway at another base URL still gets Claude Code's exact list.
	anthropicHost bool
	// scopeBeta: prompt-caching-scope was not refused.
	scopeBeta bool
	// interleaved: the model takes interleaved thinking and
	// DISABLE_INTERLEAVED_THINKING is not set.
	interleaved bool
	// thinkingDisplayed: the body's thinking carries a display.
	thinkingDisplayed bool
	// updates: thinking.display is "updates".
	updates bool
	// contextManagement: the model takes API context management.
	contextManagement bool
	// midConversation: the model accepts mid-conversation changes.
	midConversation bool
	// inlineTools: CLAUDE_CODE_INLINE_TOOLS is set to a true value.
	inlineTools bool
	// perTurn: per-turn-control was not refused.
	perTurn bool
	// toolSearch: the request defers tools behind ToolSearch.
	toolSearch bool
	effort     bool
	// envBetas: the names of ANTHROPIC_BETAS.
	envBetas []string
	// safeguards: the body carries the auto-mode safeguards field.
	safeguards bool
}

// requestBetas lists the betas of a request in Claude Code's order,
// before the ones of the cache (cacheBetas), of structured outputs and
// fast mode, and the caller's own (Request.Betas).
func requestBetas(req providers.Request, f wireFacts) (head, tail []string) {
	if !f.anthropicHost && !req.Helper {
		head = append(head, betaClaudeCode)
	}
	if f.long1m {
		head = append(head, betaContext1M)
	}
	if f.interleaved {
		head = append(head, betaInterleavedThinking)
	}
	if f.experimental {
		// Claude Code lists redact-thinking for an interactive session
		// that shows no thinking summaries, and takes it out of every
		// request whose thinking carries a display.
		if f.interleaved && req.Interactive && !req.ThinkingSummaries && !f.thinkingDisplayed {
			head = append(head, betaRedactThinking)
		}
		if f.contextManagement {
			head = append(head, betaContextManagement)
		}
		if f.firstParty && f.scopeBeta {
			head = append(head, betaPromptCachingScope)
		}
	}
	head = append(head, f.envBetas...)
	if f.experimental {
		if f.midConversation {
			// 2.1.340 and later list per-turn-control before the
			// mid-conversation betas (probes of 2.1.340 and 2.1.346,
			// 2026-12-13; 2.1.339 had it after them).
			if f.perTurn {
				head = append(head, betaPerTurnControl)
			}
			if !req.Simple {
				head = append(head, betaMidConvToolChanges)
			}
			if f.inlineTools {
				head = append(head, betaInlineTools)
			}
		}
		// Not for a model without thinking (2.1.358, live, parity runs
		// oddcli/model-odd3 and oddcli2/model-retired, model-claude3:
		// claude-3-5-sonnet, claude-3-5-haiku and claude-3-haiku get
		// claude-code-20250219 alone).
		if thinkingModel(f.model) {
			head = append(head, betaThinkingTokenCount)
		}
		if f.toolSearch {
			head = append(head, betaAdvancedToolUse)
		}
		// Anthropic's own API host only (2.1.351, parity harness
		// plain/api*, 2026-12-17: not on a base URL taken as first party
		// with _CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL):
		// mid-conversation-system-clear-at and the cyber verification
		// beta, after advanced-tool-use and before effort.
		if f.anthropicHost && f.firstParty && f.midConversation {
			head = append(head, betaMidConvSystemClear)
		}
		if f.anthropicHost {
			// Owner decision 2026-12-17: sent as Claude Code sends it.
			head = append(head, betaCyberVerification)
		}
	}
	if f.effort {
		head = append(head, betaEffort)
	}
	if f.experimental {
		if req.Fork && !f.anthropicHost {
			// A side question (/btw): fallback-credit goes before
			// dangerous-tool-use (2.1.353, live: "…,effort-2025-11-24,
			// fallback-credit-2026-06-01,dangerous-tool-use-2026-09-03,
			// thinking-display-updates-2026-08-18").
			tail = append(tail, betaFallbackCredit)
		}
		if req.AutoMode && !req.Subagent && (len(req.Tools) > 0 || req.Helper) {
			// Interactive and under -p (2.1.351, parity harness
			// bash/auto.stream-json, 2026-12-17); a side query (the
			// title) after the session's first model call in auto mode
			// too (probe 2026-12-17).
			tail = append(tail, betaDangerousToolUse)
		}
		if req.Compaction && !req.Fork && !f.anthropicHost && providers.PerTurnModel(f.model) {
			tail = append(tail, betaFallbackCredit)
		}
		if f.updates {
			tail = append(tail, betaThinkingDisplayUpdates)
		}
		if f.safeguards && !req.Fork && !req.Compaction {
			// A side question (/btw) carries the safeguards without
			// this beta (2.1.353, live), and so does a compaction's
			// summary request (2.1.358, live, parity run
			// autocompact/failed-tui).
			tail = append(tail, betaAFKMode)
		}
	}
	return head, tail
}

// setBetas writes the anthropic-beta header: the provider's configured
// values first, then names in order, none twice and none of the refused
// ones.
func (a *Adapter) setBetas(h http.Header, names []string) {
	seen := map[string]bool{}
	var all []string
	add := func(b string, own bool) {
		if b = strings.TrimSpace(b); b == "" || seen[b] || (own && a.refused.has(b)) {
			return
		}
		seen[b] = true
		all = append(all, b)
	}
	for _, v := range h.Values("anthropic-beta") {
		for _, b := range strings.Split(v, ",") {
			add(b, false)
		}
	}
	for _, b := range names {
		add(b, true)
	}
	if len(all) == 0 {
		h.Del("anthropic-beta")
		return
	}
	h.Set("anthropic-beta", strings.Join(all, ","))
}

// healableBetas are the betas dropped when the endpoint refuses them.
var healableBetas = []string{
	betaClaudeCode, betaInterleavedThinking, betaRedactThinking,
	betaMidConvToolChanges, betaInlineTools, betaPerTurnControl, betaMidConvSystemClear,
	betaThinkingTokenCount, betaEffort, betaDangerousToolUse,
	betaThinkingDisplayUpdates, betaThinkingBindingControls, betaFallbackCredit, betaAFKMode,
	betaCyberVerification,
}

// envSet reports a variable set to any non-empty value.
func envSet(lookup func(string) (string, bool), name string) bool {
	if lookup == nil {
		return false
	}
	v, ok := lookup(name)
	return ok && v != ""
}

// splitBetas reads a comma-separated list of beta names.
func splitBetas(v string) []string {
	var out []string
	for _, b := range strings.Split(v, ",") {
		if b = strings.TrimSpace(b); b != "" {
			out = append(out, b)
		}
	}
	return out
}

// sendsSafeguards reports whether a request carries Claude Code's
// auto-mode safeguards field and the afk-mode beta (2.1.337 queryModel
// and `dfr`; parity harness plain.tui and bash/auto.stream-json): a
// main conversation call with tools in auto mode whose caller built the
// context, with experimental betas allowed, on any host, until the
// endpoint refuses the field or the beta.
func (a *Adapter) sendsSafeguards(req providers.Request, experimental bool) bool {
	return experimental && req.AutoMode && !req.Subagent && len(req.Tools) > 0 && len(req.Safeguards) > 0 &&
		!a.safeguardsRefused.Load() && !a.refused.has(betaAFKMode)
}

// refusesSafeguards reports whether an HTTP 400 refuses the safeguards
// field ("safeguards: Extra inputs are not permitted").
func refusesSafeguards(status int, body []byte) bool {
	return status == http.StatusBadRequest && strings.Contains(string(body), "safeguards")
}

// refuseBetas records the betas of ours an HTTP 400 or 403 names
// ("Unexpected value(s) `x` for the `anthropic-beta` header") and
// reports whether there was one, so the request is retried without
// them. Claude Code 2.1.348 and later heal a 403 naming a beta as a 400
// (D348-07; probe of 2.1.351, 2026-12-17: one retry without it).
func (a *Adapter) refuseBetas(status int, body []byte) bool {
	if status != http.StatusBadRequest && status != http.StatusForbidden {
		return false
	}
	t := string(body)
	found := false
	for _, b := range healableBetas {
		if strings.Contains(t, b) && !a.refused.has(b) {
			a.refused.add(b)
			found = true
		}
	}
	return found
}

// refusesThinkingDisplay reports whether an HTTP 400 refuses the
// thinking display ("thinking.display: ...").
func refusesThinkingDisplay(status int, body []byte) bool {
	return status == http.StatusBadRequest && strings.Contains(string(body), "thinking.display")
}

// resolveDisplay is thinking.display as Claude Code decides it (bundle
// 2.1.337 ltl, CTo and the request builder):
//
//   - no display at all without experimental betas or on a model
//     without interleaved thinking;
//   - --thinking-display (Request.ThinkingDisplay) is the explicit
//     display; else an interactive session sends "summarized" with
//     showThinkingSummaries and nothing otherwise, and a headless one
//     "omitted";
//   - "summarized" is sent as it is, and so is the headless default
//     "omitted";
//   - every other case (no display, or an explicit "omitted") becomes
//     "updates" with the thinking-display-updates beta, unless
//     CLAUDE_CODE_THINKING_DISPLAY_UPDATES is false or the endpoint
//     refused it.
func (a *Adapter) resolveDisplay(req providers.Request, f wireFacts, lookup func(string) (string, bool)) (display string, updates bool) {
	if !f.experimental || !f.interleaved || a.displayRefused.Load() {
		return "", false
	}
	d, explicit := req.ThinkingDisplay, req.ThinkingDisplay != ""
	if d == providers.ThinkingUpdates {
		// A headless session whose output shows thinking (-p
		// --output-format stream-json): "updates", as interactively.
		if envFalse(lookup, envThinkingDisplayUpdates) || a.refused.has(betaThinkingDisplayUpdates) {
			return providers.ThinkingOmitted, false
		}
		return d, true
	}
	if !explicit {
		switch {
		case !req.Interactive:
			d = providers.ThinkingOmitted
		case req.ThinkingSummaries:
			d = "summarized"
		}
	}
	switch {
	case d == "summarized" || d == "highlights":
		return d, false
	case d == providers.ThinkingOmitted && !explicit:
		return d, false
	case d != providers.ThinkingOmitted && req.ThinkingSummaries:
		return d, false
	}
	if envFalse(lookup, envThinkingDisplayUpdates) || a.refused.has(betaThinkingDisplayUpdates) {
		return d, false
	}
	return "updates", true
}
