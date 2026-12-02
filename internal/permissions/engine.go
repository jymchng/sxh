// Package permissions implements the policy engine and the durable
// approval workflow. Policies classify tool executions as allow, deny or
// require-approval; approval requests are persisted before they are
// published, survive daemon restarts, time out, and can only be resolved
// once. A client connection is never an authorisation boundary: approval
// authority comes from the session attachment role, checked by the
// protocol layer before Decide is called.
package permissions

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/sxh-io/sxh/internal/config"
)

// Effect is the outcome of a policy evaluation.
type Effect string

const (
	Allow Effect = "allow"
	Deny  Effect = "deny"
	Ask   Effect = "ask"
)

// ParseEffect converts config strings.
func ParseEffect(s string) (Effect, error) {
	switch Effect(s) {
	case Allow, Deny, Ask:
		return Effect(s), nil
	}
	return "", fmt.Errorf("permissions: unknown effect %q", s)
}

// Decision is one policy evaluation result.
type Decision struct {
	Effect Effect
	Reason string
}

// Rule is one policy rule: a tool-name pattern (glob, * allowed) mapping
// to an effect.
type Rule struct {
	Pattern string
	Effect  Effect
}

// ErrBadPattern is returned for invalid glob patterns.
var ErrBadPattern = errors.New("permissions: bad tool pattern")

// Engine evaluates tool execution requests. First matching rule wins;
// unmatched requests take the configured default effect.
type Engine struct {
	rules      []Rule
	defaultEff Effect
}

// NewEngine builds an engine from configuration.
func NewEngine(cfg config.Permissions) (*Engine, error) {
	def, err := ParseEffect(cfg.DefaultEffect)
	if err != nil {
		return nil, err
	}
	e := &Engine{defaultEff: def}
	for i, rc := range cfg.Rules {
		eff, err := ParseEffect(rc.Effect)
		if err != nil {
			return nil, fmt.Errorf("permissions: rule %d: %w", i, err)
		}
		for _, pattern := range rc.Tools {
			if _, err := path.Match(pattern, "probe"); err != nil {
				return nil, fmt.Errorf("permissions: rule %d pattern %q: %w", i, pattern, ErrBadPattern)
			}
			e.rules = append(e.rules, Rule{Pattern: pattern, Effect: eff})
		}
	}
	return e, nil
}

// DefaultEngine returns a permissive-with-approval-for-shell engine,
// matching the documented daemon defaults.
func DefaultEngine() *Engine {
	e, _ := NewEngine(config.Permissions{
		DefaultEffect: "allow",
		Rules:         []config.RuleConfig{{Tools: []string{"execute_shell"}, Effect: "ask"}},
	})
	return e
}

// Evaluate classifies a tool execution.
func (e *Engine) Evaluate(tool, resource string) Decision {
	for _, r := range e.rules {
		if ok, err := path.Match(r.Pattern, tool); err == nil && ok {
			return Decision{Effect: r.Effect, Reason: fmt.Sprintf("matched rule %q", r.Pattern)}
		}
	}
	return Decision{Effect: e.defaultEff, Reason: "default policy"}
}

// Rules exposes the compiled rule list (for introspection endpoints).
func (e *Engine) Rules() []Rule { return append([]Rule{}, e.rules...) }

// DefaultEffect exposes the default effect.
func (e *Engine) DefaultEffect() Effect { return e.defaultEff }

// String renders a decision for logs.
func (d Decision) String() string {
	return strings.TrimSpace(fmt.Sprintf("%s (%s)", d.Effect, d.Reason))
}
