package main

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/pkg/client"
)

// initialize's models and /effort's hint follow the session's own model
// (Claude Code 2.1.358, live, 2026-12-30: the entries below are its
// answers to --model with these names).
func TestCCOwnModel(t *testing.T) {
	levels := []string{"low", "medium", "high", "xhigh", "max"}
	alias := func(name, display, resolved, desc string) client.Model {
		return client.Model{Provider: "anthropic", Model: name, Display: display, Resolved: resolved, Description: desc, Source: "alias", EffortLevels: levels, SupportsEffort: true, SupportsThinking: true}
	}
	rows := []client.Model{
		alias("opus", "Opus", "claude-opus-5-6", "Opus 5.6 · For complex work and everyday tasks"),
		alias("fable", "Fable", "claude-fable-5-2", "Fable 5.2 · For your toughest challenges"),
		alias("sonnet", "Sonnet", "claude-sonnet-5-6", "Sonnet 5.6 · Efficient for routine tasks"),
		alias("haiku", "Haiku", "claude-haiku-5-5", "Haiku 5.5 · Fastest for quick answers"),
	}
	const all, noX = `["low","medium","high","xhigh","max"]`, `["low","medium","high","max"]`
	for _, c := range []struct {
		setting, model, want string // want "": no entry of its own
		at                   int
		ultracode            bool
	}{
		{"claude-opus-5-6", "claude-opus-5-6", "", 0, true},
		{"haiku", "claude-haiku-5-5", "", 0, true},
		{"claude-opus-4-1", "claude-opus-4-1", "", 0, true},
		{"claude-sonnet-4-6", "claude-sonnet-4-6", `{"description":"Newer version available · select Sonnet for Sonnet 5.6","displayName":"Sonnet 4.6","resolvedModel":"claude-sonnet-4-6","supportedEffortLevels":` + noX + `,"supportsAdaptiveThinking":true,"supportsAutoMode":true,"supportsEffort":true,"supportsThinkingOff":true,"value":"claude-sonnet-4-6"}`, 5, false},
		{"claude-opus-4-8", "claude-opus-4-8", `{"description":"Newer version available · select Opus for Opus 5.6","displayName":"Opus 4.8","resolvedModel":"claude-opus-4-8","supportedEffortLevels":` + all + `,"supportsAdaptiveThinking":true,"supportsAutoMode":true,"supportsEffort":true,"supportsFastMode":true,"supportsThinkingOff":true,"value":"claude-opus-4-8"}`, 5, true},
		{"claude-opus-4-5", "claude-opus-4-5", `{"description":"Newer version available · select Opus for Opus 5.6","displayName":"Opus 4.5","resolvedModel":"claude-opus-4-5","supportedEffortLevels":["low","medium","high"],"supportsEffort":true,"supportsThinkingOff":true,"value":"claude-opus-4-5"}`, 5, false},
		{"claude-haiku-4-5", "claude-haiku-4-5", `{"description":"Newer version available · select Haiku for Haiku 5.5","displayName":"Haiku 4.5","resolvedModel":"claude-haiku-4-5","supportsThinkingOff":true,"value":"claude-haiku-4-5"}`, 5, false},
		{"claude-3-5-haiku-20241022", "claude-3-5-haiku-20241022", `{"description":"Newer version available · select Haiku for Haiku 5.5","displayName":"Claude 3.5 Haiku","resolvedModel":"claude-3-5-haiku-20241022","supportsThinkingOff":true,"value":"claude-3-5-haiku-20241022"}`, 5, false},
		{"claude-fable-5", "claude-fable-5", `{"description":"Fable 5 · For your toughest challenges","displayName":"Fable 5","resolvedModel":"claude-fable-5","supportedEffortLevels":` + all + `,"supportsAdaptiveThinking":true,"supportsAutoMode":true,"supportsEffort":true,"supportsThinkingOff":false,"value":"claude-fable-5"}`, 3, true},
		{"claude-mythos-5", "claude-mythos-5", `{"description":"Custom model (claude-mythos-5)","displayName":"Mythos 5","resolvedModel":"claude-mythos-5","supportedEffortLevels":` + all + `,"supportsAdaptiveThinking":true,"supportsAutoMode":true,"supportsEffort":true,"supportsThinkingOff":true,"value":"claude-mythos-5"}`, 5, true},
		{"my-custom", "my-custom", `{"description":"Custom model","displayName":"my-custom","resolvedModel":"my-custom","supportedEffortLevels":` + all + `,"supportsAdaptiveThinking":true,"supportsAutoMode":true,"supportsEffort":true,"supportsThinkingOff":true,"value":"my-custom"}`, 5, true},
		{"opusplan", "claude-sonnet-5-6", `{"description":"Use Opus in plan mode, Sonnet otherwise","displayName":"Opus Plan Mode","resolvedModel":"claude-sonnet-5-6","supportedEffortLevels":` + all + `,"supportsAdaptiveThinking":true,"supportsAutoMode":true,"supportsEffort":true,"supportsThinkingOff":false,"value":"opusplan"}`, 5, true},
	} {
		ml := client.ModelList{Default: client.ModelRef{Provider: "anthropic", Model: "claude-opus-5-6"}, Models: rows,
			Session: &client.SessionModel{Provider: "anthropic", Model: c.model, Configured: c.setting}}
		if got := ccTakesXHigh(ml); got != c.ultracode {
			t.Errorf("%s: ultracode %v", c.setting, got)
		}
		out := ccModelOptions(ml)
		if c.want == "" {
			if len(out) != 5 {
				t.Errorf("%s: %d models", c.setting, len(out))
			}
			continue
		}
		if len(out) != 6 {
			t.Errorf("%s: %d models", c.setting, len(out))
			continue
		}
		if b, _ := json.Marshal(out[c.at]); string(b) != c.want {
			t.Errorf("%s:\n got %s\nwant %s", c.setting, b, c.want)
		}
	}
}
