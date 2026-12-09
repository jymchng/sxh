package config

import "testing"

// AGENT-01: Claude Code's subagent limits (depth 3, 20 running) and its
// digits-only environment variables, the SXH_ name winning.
func TestAgentLimitsAsClaudeCode(t *testing.T) {
	var a Agents
	if a.Depth() != 3 || a.Parallel() != 20 {
		t.Fatalf("defaults depth %d parallel %d, want 3 and 20", a.Depth(), a.Parallel())
	}
	cases := []struct {
		env          map[string]string
		depth, paral int
	}{
		{map[string]string{"CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH": "1", "CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS": "5"}, 1, 5},
		{map[string]string{"CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH": "1", "SXH_MAX_SUBAGENT_SPAWN_DEPTH": "2"}, 2, 20},
		{map[string]string{"CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH": "0", "CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS": "-3"}, 3, 20},
		{map[string]string{"SXH_MAX_SUBAGENT_SPAWN_DEPTH": "2x", "SXH_MAX_CONCURRENT_SUBAGENTS": " 4"}, 3, 20},
		{map[string]string{"SXH_MAX_SUBAGENT_SPAWN_DEPTH": "99", "SXH_MAX_CONCURRENT_SUBAGENTS": "100000"}, 8, 256},
	}
	for _, c := range cases {
		for _, n := range []string{"SXH_MAX_SUBAGENT_SPAWN_DEPTH", "CLAUDE_CODE_MAX_SUBAGENT_SPAWN_DEPTH", "SXH_MAX_CONCURRENT_SUBAGENTS", "CLAUDE_CODE_MAX_CONCURRENT_SUBAGENTS"} {
			t.Setenv(n, c.env[n])
		}
		cfg, err := Load("", nil)
		if err != nil {
			t.Fatal(err)
		}
		if cfg.Agents.Depth() != c.depth || cfg.Agents.Parallel() != c.paral {
			t.Errorf("%v: depth %d parallel %d, want %d %d", c.env, cfg.Agents.Depth(), cfg.Agents.Parallel(), c.depth, c.paral)
		}
	}
}
