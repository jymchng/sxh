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
	opus46 := providers.ModelInfo{ID: "claude-opus-4-6", SupportsThinking: true, SupportsEffort: true, ThinkingMode: providers.ThinkingAdaptive}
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
		{name: "setting off", files: userOff, info: opus46, mode: providers.ThinkingDisabled},
		// Claude Code 2.1.339 (parity harness): the always-adaptive
		// models think with alwaysThinkingEnabled false or
		// MAX_THINKING_TOKENS=0.
		{name: "setting off ignored by 5.5", files: userOff, info: adaptive, mode: providers.ThinkingAdaptive, always: true},
		{name: "env zero ignored by 5.5", env: map[string]string{"MAX_THINKING_TOKENS": "0"}, info: adaptive, mode: providers.ThinkingAdaptive, always: true},
		{name: "switch on beats setting", sw: "on", files: userOff, info: adaptive, mode: providers.ThinkingAdaptive, always: true},
		{name: "switch off", sw: "off", info: adaptive, mode: providers.ThinkingDisabled},
		{name: "env budget beats setting", env: map[string]string{"MAX_THINKING_TOKENS": "5000"}, files: userOff, info: budgetModel, mode: providers.ThinkingBudget, always: true, budget: 5000},
		{name: "sxh name wins", env: map[string]string{"MAX_THINKING_TOKENS": "5000", "SXH_MAX_THINKING_TOKENS": "7000"}, info: budgetModel, mode: providers.ThinkingBudget, always: true, budget: 7000},
		{name: "env zero off", env: map[string]string{"MAX_THINKING_TOKENS": "0"}, info: opus46, mode: providers.ThinkingDisabled},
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

// CLAUDE_CODE_EFFORT_LEVEL (and SXH_EFFORT_LEVEL) as Claude Code's VE.
func TestEnvEffort(t *testing.T) {
	for v, want := range map[string]struct {
		level string
		set   bool
	}{"": {"", false}, "auto": {"", true}, "Unset": {"", true}, "MAX": {"max", true}, "medium": {"medium", true}, "bogus": {"", false}} {
		env := map[string]string{}
		if v != "" {
			env["CLAUDE_CODE_EFFORT_LEVEL"] = v
		}
		l, set := envEffort(netx.Aliased(func(k string) (string, bool) { x, ok := env[k]; return x, ok }))
		if l != want.level || set != want.set {
			t.Errorf("%q: %q %v", v, l, set)
		}
	}
	l, _ := envEffort(netx.Aliased(func(k string) (string, bool) {
		x, ok := map[string]string{"CLAUDE_CODE_EFFORT_LEVEL": "low", "SXH_EFFORT_LEVEL": "high"}[k]
		return x, ok
	}))
	if l != "high" {
		t.Errorf("SXH_ alias: %q", l)
	}
}

// D346-23: under maxEffortLevel, "auto" caps the model's default too.
func TestCapDefaultEffort(t *testing.T) {
	def := providers.DefaultEffortFor("claude-opus-4-8")
	if providers.EffortRank(def) < 0 {
		t.Fatalf("no default effort for the model: %q", def)
	}
	for ceiling, want := range map[string]string{"": "", "max": "", def: "", "bogus": ""} {
		if got := capDefaultEffort("claude-opus-4-8", ceiling); got != want {
			t.Errorf("ceiling %q: %q, want %q", ceiling, got, want)
		}
	}
	if providers.EffortRank(def) > 0 {
		if got := capDefaultEffort("claude-opus-4-8", "low"); got != "low" {
			t.Errorf("a default of %s under low: %q", def, got)
		}
	}
}

// Fact 16:7: CLAUDE_CODE_ALWAYS_ENABLE_EFFORT sends effort to models not
// known to take it, as Claude Code's AT does.
func TestAlwaysEnableEffort(t *testing.T) {
	on := netx.Aliased(func(k string) (string, bool) {
		v, ok := map[string]string{"CLAUDE_CODE_ALWAYS_ENABLE_EFFORT": "1"}[k]
		return v, ok
	})
	off := netx.Aliased(func(string) (string, bool) { return "", false })
	for id, want := range map[string]bool{
		"my-gateway-model": true, "bedrock/claude-fable-5": true,
		"claude-3-5-sonnet-20241022": false, "claude-opus-4-1": false, "claude-haiku-4-5-20251001": false, "claude-sonnet-4-5": false,
	} {
		if got := alwaysEffort(on, providers.ModelInfo{ID: id}); got != want {
			t.Errorf("%s: %v", id, got)
		}
		if alwaysEffort(off, providers.ModelInfo{ID: id}) {
			t.Errorf("%s: on without the variable", id)
		}
	}
	if alwaysEffort(on, providers.ModelInfo{ID: "my-gateway-model", Source: providers.SourceConfig}) {
		t.Error("a model the configuration declares without effort got it")
	}
}
