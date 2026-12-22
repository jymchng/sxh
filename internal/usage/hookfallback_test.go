package usage_test

import (
	"context"
	"strings"
	"testing"
)

// D354-71: a prompt hook whose model the gateway refuses goes on to the
// session's model and then to the models the session falls back to
// (Claude Code 2.1.354, captures/cc-2.1.354/prompt-hook-models). The
// 404's own second request, without streaming, is left out here.
func TestPromptHookFallsBack(t *testing.T) {
	for _, c := range []struct {
		name, model, hook string
		refuse            []string
		status            int
		settings          map[string]any
		env, want         string
	}{
		{name: "default", model: "opus", refuse: []string{"claude-opus-5-6"}, want: "claude-opus-5-6 claude-opus-5-5"},
		{name: "both", model: "opus", refuse: []string{"claude-opus-5-6", "claude-opus-5-5"}, want: "claude-opus-5-6 claude-opus-5-5 claude-opus-5"},
		{name: "none left", model: "opus", refuse: []string{"claude-opus"}, want: "claude-opus-5-6 claude-opus-5-5 claude-opus-5"},
		{name: "403", model: "sonnet", refuse: []string{"claude-sonnet-5-6"}, status: 403, want: "claude-sonnet-5-6 claude-sonnet-5-5"},
		{name: "session model by id", model: "claude-opus-5-5", refuse: []string{"claude-opus"}, want: "claude-opus-5-5"},
		{name: "own model", model: "opus", hook: "claude-sonnet-5-6", refuse: []string{"claude-sonnet", "claude-opus-5-6"}, want: "claude-sonnet-5-6 claude-opus-5-6 claude-opus-5-5"},
		{name: "small fast", model: "opus", env: "claude-haiku-4-5", refuse: []string{"claude-haiku"}, want: "claude-haiku-4-5 claude-opus-5-6"},
		{name: "fallbackModel", model: "opus", refuse: []string{"claude-opus"}, settings: map[string]any{"fallbackModel": []string{"sonnet"}}, want: "claude-opus-5-6 claude-sonnet-5-6"},
		// A step the settings do not allow is not taken.
		{name: "not allowed", model: "sonnet", refuse: []string{"claude-sonnet"}, settings: map[string]any{"availableModels": []string{"claude-haiku-4-5", "claude-sonnet-5-6"}}, want: "claude-sonnet-5-6"},
		{name: "answered", model: "opus", want: "claude-opus-5-6"},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := &stepGateway{refuse: func(model string) (int, string, string) {
				for _, p := range c.refuse {
					if strings.HasPrefix(model, p) {
						if c.status != 0 {
							return c.status, "permission_error", "nope"
						}
						return 404, "not_found_error", "model: " + model
					}
				}
				return 0, "", ""
			}}
			e := stepEnv(t, g)
			t.Setenv("ANTHROPIC_SMALL_FAST_MODEL", c.env)
			if c.settings != nil {
				e.sessionSettings(t, c.settings)
			}
			e.model(t, c.model)
			for _, event := range []string{"PreToolUse", "Stop"} {
				g.mu.Lock()
				g.models = nil
				g.mu.Unlock()
				// The gateway's answer is no verdict; which models were
				// asked is what counts.
				_, _ = e.d.App.HookPrompt(context.Background(), e.sid, event, c.hook, "Is it done?")
				var asked []string
				for _, m := range strings.Fields(g.asked()) {
					if len(asked) == 0 || asked[len(asked)-1] != m {
						asked = append(asked, m)
					}
				}
				if got := strings.Join(asked, " "); got != c.want {
					t.Errorf("%s asked %q, want %q", event, got, c.want)
				}
			}
		})
	}
}
