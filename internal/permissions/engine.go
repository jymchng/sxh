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
	// Resource optionally narrows the rule to matching resources (see
	// PolicyRule.ResourcePattern); ToolEffects to tools declaring one of
	// these effect classes.
	Resource    string
	ToolEffects []string
}

// ErrBadPattern is returned for invalid glob patterns.
var ErrBadPattern = errors.New("permissions: bad tool pattern")

// Engine evaluates tool execution requests against ALL matching rules
// (B18); rule order in the configuration does not matter. The winner is
// chosen by, in order:
//
//  1. specificity: an exact tool name beats any glob; among globs, the
//     pattern with more literal (non-wildcard) characters wins
//     ("git_*" beats "g*" beats "*");
//  2. on equal specificity, the most restrictive effect wins:
//     deny > ask > allow.
//
// Requests no rule matches take the configured default effect.
type Engine struct {
	rules      []Rule
	defaultEff Effect
}

// specificity ranks a pattern: exact names (no glob metacharacters) rank
// above every glob; globs rank by their number of literal characters
// (characters outside *, ? and [...] classes; an escaped character counts
// as literal).
func specificity(pattern string) (exact bool, literals int) {
	exact = true
	for i := 0; i < len(pattern); i++ {
		switch c := pattern[i]; c {
		case '*', '?':
			exact = false
		case '[':
			exact = false
			// Skip the character class (path.Match syntax was validated).
			j := i + 1
			if j < len(pattern) && pattern[j] == '^' {
				j++
			}
			if j < len(pattern) && pattern[j] == ']' {
				j++
			}
			for j < len(pattern) && pattern[j] != ']' {
				if pattern[j] == '\\' {
					j++
				}
				j++
			}
			i = j
		case '\\':
			exact = false
			if i+1 < len(pattern) {
				i++
				literals++
			}
		default:
			literals++
		}
	}
	return exact, literals
}

// restrictiveness orders effects for tie-breaking: deny > ask > allow.
func restrictiveness(e Effect) int {
	switch e {
	case Deny:
		return 3
	case Ask:
		return 2
	default:
		return 1
	}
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
		tools := rc.Tools
		if len(tools) == 0 && len(rc.Effects) > 0 {
			tools = []string{"*"} // selected by effect only
		}
		resources := rc.Resources
		if len(resources) == 0 {
			resources = []string{""}
		}
		for _, pattern := range tools {
			if _, err := path.Match(pattern, "probe"); err != nil {
				return nil, fmt.Errorf("permissions: rule %d pattern %q: %w", i, pattern, ErrBadPattern)
			}
			for _, res := range resources {
				e.rules = append(e.rules, Rule{Pattern: pattern, Effect: eff, Resource: res,
					ToolEffects: append([]string(nil), rc.Effects...)})
			}
		}
	}
	return e, nil
}

// DefaultEngine returns a permissive-with-approval-for-shell engine,
// matching the documented daemon defaults.
func DefaultEngine() *Engine {
	e, _ := NewEngine(config.Permissions{
		DefaultEffect: "allow",
		Rules:         config.DefaultPermissionRules(),
	})
	return e
}

// Evaluate classifies a tool execution by tool name only: the most
// specific matching rule wins, ties go to the most restrictive effect (see
// Engine). Rules scoped by resource or tool effect are skipped here; the
// service evaluates the full policy (modes, grants, resources, effects)
// with the package-level Evaluate.
func (e *Engine) Evaluate(tool, resource string) Decision {
	var best *Rule
	var bestExact bool
	var bestLit, bestRestr int
	for i := range e.rules {
		r := &e.rules[i]
		if r.Resource != "" || len(r.ToolEffects) > 0 {
			continue // resource- and effect-scoped rules need the full policy (see Evaluate in rules.go)
		}
		if ok, err := path.Match(r.Pattern, tool); err != nil || !ok {
			continue
		}
		exact, lit := specificity(r.Pattern)
		restr := restrictiveness(r.Effect)
		better := best == nil
		if !better {
			switch {
			case exact != bestExact:
				better = exact
			case lit != bestLit:
				better = lit > bestLit
			default:
				better = restr > bestRestr
			}
		}
		if better {
			best, bestExact, bestLit, bestRestr = r, exact, lit, restr
		}
	}
	if best != nil {
		return Decision{Effect: best.Effect, Reason: fmt.Sprintf("matched rule %q", best.Pattern)}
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
