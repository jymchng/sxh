package usage

import (
	"context"
	"strconv"
	"strings"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/settings"
)

// Thinking of a session's model calls, as Claude Code 2.1.337 decides it
// (its launch code and Aws/vPe):
//
//   - the session's switch (session.configure thinking, Alt+T) wins;
//   - then --thinking (alwaysThinkingEnabled in the flag scope);
//   - then MAX_THINKING_TOKENS (SXH_MAX_THINKING_TOKENS): above 0 turns
//     thinking on with that budget, 0 turns it off;
//   - then alwaysThinkingEnabled: false turns it off;
//   - else models that support thinking think.
//
// Claude Code 2.1.339 sends adaptive thinking to the models that always
// think adaptively (every adaptive model but the 4.6 ones) even with
// alwaysThinkingEnabled: false or MAX_THINKING_TOKENS=0 (parity harness,
// 2026-12-09: thinking/off still sends {type:"adaptive"}, the effort and
// context_management); the session switch, --thinking and
// CLAUDE_CODE_DISABLE_THINKING still turn it off.
//
// CLAUDE_CODE_DISABLE_THINKING (SXH_DISABLE_THINKING) sends no thinking
// at all, over everything else. A model that rejects disabled thinking
// keeps thinking when it is turned off otherwise.
// CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING (SXH_DISABLE_ADAPTIVE_THINKING)
// makes the 4.6 models (opus-4-6, sonnet-4-6) take a thinking budget
// instead of adaptive thinking.

// Environment variables of thinking (envx aliases).
const (
	EnvMaxThinkingTokens       = "MAX_THINKING_TOKENS"
	EnvDisableThinking         = "CLAUDE_CODE_DISABLE_THINKING"
	EnvDisableAdaptiveThinking = "CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING"
)

// thinking is the thinking decision of a session's calls.
type thinking struct {
	off bool // no reasoning (a model that rejects disabling still thinks)
	// forced: CLAUDE_CODE_DISABLE_THINKING, off for every model.
	forced bool
	// summaries: showThinkingSummaries true, reasoning with its summary
	// (Claude Code's display "summarized" in an interactive session).
	summaries bool
	// budget is MAX_THINKING_TOKENS when above 0 (budget thinking).
	budget int
	// noAdaptive: CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING.
	noAdaptive bool
	// soft: off comes from alwaysThinkingEnabled or MAX_THINKING_TOKENS=0,
	// which the always-adaptive models ignore.
	soft bool
}

// envTrue is Claude Code's truthy variable test (1, true, yes, on).
func envTrue(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// thinkingFor resolves the thinking of a session's next call. ctx
// carries the session's environment (netx.WithEnv).
func (m *Module) thinkingFor(ctx context.Context, sessionID string, snap *settings.Snapshot) thinking {
	switchValue := ""
	if m.app != nil && sessionID != "" {
		if sess, err := m.app.SessionGet(ctx, sessionID); err == nil && sess != nil {
			switchValue = sess.Config[application.ConfigThinking]
		}
	}
	return resolveThinking(netx.LookupFor(ctx), switchValue, snap)
}

// resolveThinking is thinkingFor over its inputs.
func resolveThinking(lookup netx.Lookup, switchValue string, snap *settings.Snapshot) thinking {
	var t thinking
	get := func(name string) string {
		if lookup == nil {
			return ""
		}
		v, _ := lookup(name)
		return v
	}
	if envTrue(get(EnvDisableThinking)) {
		t.off, t.forced = true, true
	}
	t.noAdaptive = envTrue(get(EnvDisableAdaptiveThinking))
	if v, set := snap.Bool(settings.KeyThinkingSummaries); set && v {
		t.summaries = true
	}
	budget, hasBudget := 0, false
	if v := strings.TrimSpace(get(EnvMaxThinkingTokens)); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n >= 0 {
			budget, hasBudget = n, true
		}
	}
	if budget > 0 {
		t.budget = budget
	}
	if t.forced {
		return t
	}
	switch switchValue {
	case "on":
		return t
	case "off":
		t.off = true
		return t
	}
	if e := snap.Entry(settings.KeyThinking); e != nil && e.Set && e.Scope == settings.ScopeFlag {
		if v, ok := e.Value.(bool); ok {
			t.off = !v
			return t
		}
	}
	if hasBudget {
		t.off = budget == 0
		t.soft = t.off
		return t
	}
	if v, set := snap.Bool(settings.KeyThinking); set && !v {
		t.off, t.soft = true, true
	}
	return t
}

// applyTo writes the decision into a request for model info.
func (t thinking) applyTo(req *providers.Request, info providers.ModelInfo) {
	req.ThinkingBudget = 0
	// --thinking-display (session config) wins over the setting; the
	// adapter decides the display (anthropic/betas.go resolveDisplay).
	req.ThinkingSummaries = t.summaries
	if t.noAdaptive && req.Thinking == providers.ThinkingAdaptive && adaptiveOptional(info.ID) {
		req.Thinking = providers.ThinkingBudget
	}
	off := t.off && (t.forced || !info.RejectsDisabledThinking)
	if off && t.soft && info.ThinkingMode == providers.ThinkingAdaptive && !adaptiveOptional(info.ID) {
		off = false
	}
	switch {
	case off:
		req.Thinking = providers.ThinkingDisabled
	case info.SupportsThinking:
		req.ThinkingAlways = true
		if t.budget > 0 {
			req.ThinkingBudget = t.budget
		}
	}
}

// adaptiveOptional reports the models CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING
// moves to budget thinking (Claude Code's O8e: opus-4-6 and sonnet-4-6).
func adaptiveOptional(id string) bool {
	l := strings.ToLower(id)
	return strings.Contains(l, "opus-4-6") || strings.Contains(l, "sonnet-4-6")
}

// EnvEffortLevel is Claude Code's CLAUDE_CODE_EFFORT_LEVEL: the effort of
// every call of the session ("auto" or "unset": the model's default).
const EnvEffortLevel = "CLAUDE_CODE_EFFORT_LEVEL"

// envEffort reads CLAUDE_CODE_EFFORT_LEVEL (Claude Code's VE): set=false
// when it is unset or not a level; level "" for auto.
func envEffort(lookup netx.Lookup) (level string, set bool) {
	v, ok := lookup(EnvEffortLevel)
	v = strings.ToLower(strings.TrimSpace(v))
	if !ok || v == "" {
		return "", false
	}
	switch v {
	case "auto", "unset":
		return "", true
	case "low", "medium", "high", "xhigh", "max":
		return v, true
	}
	return "", false
}

// envEffortFor is envEffort in the session's environment.
func envEffortFor(ctx context.Context) (string, bool) { return envEffort(netx.LookupFor(ctx)) }

// capDefaultEffort is the effort to ask for when the session asks for
// the model's default ("auto") under an effort ceiling: the ceiling
// when the model's default is above it, else "" (the default itself).
func capDefaultEffort(model, ceiling string) string {
	c := providers.EffortRank(ceiling)
	if c < 0 {
		return ""
	}
	if providers.EffortRank(providers.DefaultEffortFor(model)) > c {
		return ceiling
	}
	return ""
}

// EnvAlwaysEffort is Claude Code's CLAUDE_CODE_ALWAYS_ENABLE_EFFORT:
// set to anything, effort is sent to models not known to take it.
const EnvAlwaysEffort = "CLAUDE_CODE_ALWAYS_ENABLE_EFFORT"

// alwaysEffort is the variable's part of Claude Code's `AT` (2.1.337):
// with it set, a model nothing declares takes effort, unless it is one
// of the Claude models that take none (claude-3-*, Opus 4.0 and 4.1,
// Sonnet 4.0 and 4.5, Haiku 4.5). A model the configuration declares is
// left as declared.
func alwaysEffort(lookup netx.Lookup, info providers.ModelInfo) bool {
	if v, _ := lookup(EnvAlwaysEffort); v == "" {
		return false
	}
	if info.Source == providers.SourceConfig {
		return false
	}
	l := strings.ToLower(info.ID)
	for _, old := range []string{"claude-3-", "claude-opus-4-0", "claude-opus-4-1", "claude-sonnet-4-0", "claude-sonnet-4-5", "claude-haiku-4-5"} {
		if strings.Contains(l, old) {
			return false
		}
	}
	return true
}
