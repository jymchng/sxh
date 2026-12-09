package usage

import (
	"testing"

	"github.com/sxh-io/sxh/internal/netx"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/settings"
)

func thinkSnap(t *testing.T, files map[settings.Scope]string) *settings.Snapshot {
	t.Helper()
	var infos []settings.FileInfo
	for _, sc := range settings.Precedence {
		if body, ok := files[sc]; ok {
			infos = append(infos, settings.FileInfo{File: settings.Parse(sc, string(sc)+".json", []byte(body)), Loaded: true})
		}
	}
	return settings.Merge("/w", true, infos, nil, "/home")
}

// TestThinkingResolution checks Claude Code 2.1.337's order: the
// session switch, --thinking (flag scope), MAX_THINKING_TOKENS,
// alwaysThinkingEnabled; CLAUDE_CODE_DISABLE_THINKING over everything.
func TestThinkingResolution(t *testing.T) {
	adaptive := providers.ModelInfo{ID: "claude-opus-5-5", SupportsThinking: true, SupportsEffort: true, ThinkingMode: providers.ThinkingAdaptive}
	budgetModel := providers.ModelInfo{ID: "claude-sonnet-4-5", SupportsThinking: true, SupportsEffort: true, ThinkingMode: providers.ThinkingBudget}
	userOff := map[settings.Scope]string{settings.ScopeUser: `{"alwaysThinkingEnabled": false}`}
	flagOn := map[settings.Scope]string{settings.ScopeFlag: `{"alwaysThinkingEnabled": true}`, settings.ScopeUser: `{"alwaysThinkingEnabled": false}`}
	cases := []struct {
		name   string
		env    map[string]string
		sw     string
		files  map[settings.Scope]string
		info   providers.ModelInfo
		mode   string
		always bool
		budget int
	}{
		{name: "default thinks", info: adaptive, mode: providers.ThinkingAdaptive, always: true},
		{name: "setting off", files: userOff, info: adaptive, mode: providers.ThinkingDisabled},
		{name: "switch on beats setting", sw: "on", files: userOff, info: adaptive, mode: providers.ThinkingAdaptive, always: true},
		{name: "switch off", sw: "off", info: adaptive, mode: providers.ThinkingDisabled},
		{name: "env budget beats setting", env: map[string]string{"MAX_THINKING_TOKENS": "5000"}, files: userOff, info: budgetModel, mode: providers.ThinkingBudget, always: true, budget: 5000},
		{name: "sxh name wins", env: map[string]string{"MAX_THINKING_TOKENS": "5000", "SXH_MAX_THINKING_TOKENS": "7000"}, info: budgetModel, mode: providers.ThinkingBudget, always: true, budget: 7000},
		{name: "env zero off", env: map[string]string{"MAX_THINKING_TOKENS": "0"}, info: adaptive, mode: providers.ThinkingDisabled},
		{name: "flag beats env", env: map[string]string{"MAX_THINKING_TOKENS": "0"}, files: flagOn, info: adaptive, mode: providers.ThinkingAdaptive, always: true},
		{name: "disable thinking over switch", env: map[string]string{"CLAUDE_CODE_DISABLE_THINKING": "1"}, sw: "on", info: adaptive, mode: providers.ThinkingDisabled},
		{name: "rejecting model keeps thinking", sw: "off", info: providers.ModelInfo{ID: "m", SupportsThinking: true, ThinkingMode: providers.ThinkingAdaptive, RejectsDisabledThinking: true}, mode: providers.ThinkingAdaptive, always: true},
		{name: "no adaptive for 4.6", env: map[string]string{"CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING": "1"}, info: providers.ModelInfo{ID: "claude-opus-4-6", SupportsThinking: true, ThinkingMode: providers.ThinkingAdaptive}, mode: providers.ThinkingBudget, always: true},
		{name: "no adaptive leaves 5.5", env: map[string]string{"CLAUDE_CODE_DISABLE_ADAPTIVE_THINKING": "1"}, info: adaptive, mode: providers.ThinkingAdaptive, always: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			snap := thinkSnap(t, c.files)
			th := resolveThinking(netx.Aliased(netx.Lookup(func(k string) (string, bool) { v, ok := c.env[k]; return v, ok })), c.sw, snap)
			req := providers.Request{Thinking: c.info.ThinkingMode}
			th.applyTo(&req, c.info)
			if req.Thinking != c.mode || req.ThinkingAlways != c.always || req.ThinkingBudget != c.budget {
				t.Fatalf("got mode %q always %v budget %d; want %q %v %d", req.Thinking, req.ThinkingAlways, req.ThinkingBudget, c.mode, c.always, c.budget)
			}
		})
	}
}
