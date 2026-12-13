package tools

import "context"

// HookDecision is a PreToolUse hook's permission decision for a call
// (Claude Code 2.1.337): "allow" skips the prompt unless a deny or ask
// rule, a safety check or the auto mode classifier says otherwise; "ask"
// shows the prompt even where a rule or the mode would allow the call.
type HookDecision struct {
	Decision string // "allow" or "ask"
	Reason   string
	// Hook is the hook's name ("PreToolUse:Bash"); Source where it is
	// configured: "settings", "plugin:<name>" or "skill:<name>".
	Hook   string
	Source string
	// Frontmatter marks a hook declared in the frontmatter of a skill, a
	// command or an agent (hooks.Hook.Scope "session"): auto mode
	// ignores its "allow" (Claude Code 2.1.345).
	Frontmatter bool
}

type hookDecisionKey struct{}

// WithHookDecision returns ctx carrying a PreToolUse hook's decision.
func WithHookDecision(ctx context.Context, d *HookDecision) context.Context {
	if d == nil || d.Decision == "" {
		return ctx
	}
	return context.WithValue(ctx, hookDecisionKey{}, d)
}

// HookDecisionFrom returns the PreToolUse hook decision of a call (nil
// when no hook decided).
func HookDecisionFrom(ctx context.Context) *HookDecision {
	d, _ := ctx.Value(hookDecisionKey{}).(*HookDecision)
	return d
}
