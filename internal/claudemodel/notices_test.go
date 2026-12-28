package claudemodel

import (
	"testing"
	"time"
)

// OWN-122: Claude Code 2.1.358's own knowledge of model ids (live, -p,
// one run an id; captures/cc-2.1.358/model-notices).
func TestRecognized(t *testing.T) {
	for _, m := range []string{
		"claude-haiku-4-5", "claude-sonnet-4-6", "claude-sonnet-5", "claude-opus-4-6", "claude-opus-4-7", "claude-opus-4-8", "claude-opus-5",
		"claude-fable-5", "claude-fable-5-1", "claude-mythos-5-2", "claude-haiku-5-5", "claude-sonnet-5-5", "claude-3-haiku-20240307",
		"claude-3-sonnet-20240229", "claude-3-haiku", "claude-3-opus", "claude-opus-5-6-20261001", "us.anthropic.claude-opus-4-6-v1:0",
		"claude-opus-4-6@20250101", "claude-sonnet-4-6[1m]", "CLAUDE-3-5-SONNET-20241022", "claude-opus-4", "claude-sonnet-4",
		"claude-opus-4-1-20250805", "opus", "sonnet", "haiku",
	} {
		if !Recognized(m) {
			t.Errorf("%s: not recognized", m)
		}
	}
	for _, m := range []string{
		"claude-2.1", "claude-instant-1.2", "claude-opus-4-9", "claude-opus-5-7", "claude-haiku-5", "claude-sonnet-6", "claude-foo", "gpt-4",
		"claude-opus-9-9", "my-opus-proxy", "haiku-like", "no-such-model", "x-opus[1m]", "",
	} {
		if Recognized(m) {
			t.Errorf("%s: recognized", m)
		}
	}
}

func TestRetirementNoticeAndRemap(t *testing.T) {
	now := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	for m, want := range map[string]string{
		"claude-3-5-haiku-20241022":  "⚠ Claude 3.5 Haiku was retired on February 19, 2026. Consider switching to a newer model.",
		"claude-3-5-haiku":           "⚠ Claude 3.5 Haiku was retired on February 19, 2026. Consider switching to a newer model.",
		"claude-3-5-sonnet-20240620": "⚠ Claude 3.5 Sonnet was retired on October 28, 2025. Consider switching to a newer model.",
		"CLAUDE-3-5-SONNET-20241022": "⚠ Claude 3.5 Sonnet was retired on October 28, 2025. Consider switching to a newer model.",
		"claude-3-7-sonnet-20250219": "⚠ Claude 3.7 Sonnet was retired on February 19, 2026. Consider switching to a newer model.",
		"claude-sonnet-4-0":          "⚠ Claude Sonnet 4 was retired on June 15, 2026. Consider switching to a newer model.",
		"claude-sonnet-4-20250514":   "⚠ Claude Sonnet 4 was retired on June 15, 2026. Consider switching to a newer model.",
		"claude-sonnet-4":            "⚠ Claude Sonnet 4 was retired on June 15, 2026. Consider switching to a newer model.",
		"claude-opus-4":              "⚠ Claude Opus 4 was retired on June 15, 2026. Consider switching to a newer model.",
		"claude-sonnet-4-5-20250929": "⚠ Claude Sonnet 4.5 was retired on November 30, 2026. Consider switching to a newer model.",
		"claude-opus-4-5":            "⚠ Claude Opus 4.5 will be retired on January 22, 2027. Consider switching to a newer model.",
		"claude-3-opus-20240229":     "⚠ Claude 3 Opus was retired on January 5, 2026. Consider switching to a newer model.",
		"claude-3-haiku-20240307":    "", "claude-3-sonnet-20240229": "", "claude-haiku-4-5": "", "claude-sonnet-4-6": "", "claude-opus-4-6": "",
		"claude-opus-5-6": "", "gpt-4": "", "opus": "",
		// Remapped instead.
		"claude-opus-4-0": "", "claude-opus-4-20250514": "", "claude-opus-4-1": "", "claude-opus-4-1-20250805": "",
	} {
		if got := RetirementNotice(m, now); got != want {
			t.Errorf("%s: %q, want %q", m, got, want)
		}
	}
	if got := RetirementNotice("claude-opus-4-5", time.Date(2027, 1, 22, 0, 0, 0, 0, time.UTC)); got != "⚠ Claude Opus 4.5 was retired on January 22, 2027. Consider switching to a newer model." {
		t.Errorf("on the day: %q", got)
	}
	for m, want := range map[string]bool{
		"claude-opus-4-0": true, "claude-opus-4-20250514": true, "claude-opus-4-1": true, "claude-opus-4-1-20250805": true,
		"claude-opus-4": false, "claude-opus-4-5": false, "claude-opus-4-6": false, "claude-sonnet-4-0": false, "opus": false, "gpt-4": false,
	} {
		if to, ok := LegacyRemap(m); ok != want || (ok && to != "opus") {
			t.Errorf("LegacyRemap(%s) = %q %v", m, to, ok)
		}
	}
}

// OWN-122, live 2.1.358 (terminal start with --model): no effort mark
// for Haiku 3.5, "● high" for Opus 4.5, "◐ medium" for Opus 4.1, which
// runs as the latest Opus.
func TestEffortOfOldAndReplacedModels(t *testing.T) {
	for id, want := range map[string]bool{"claude-3-5-haiku-20241022": false, "claude-3-opus-20240229": false, "claude-3-7-sonnet-20250219": true, "claude-opus-4-5": true, "claude-opus-5-6": true} {
		if SupportsEffort(id) != want {
			t.Errorf("SupportsEffort(%s) = %v", id, !want)
		}
	}
	if got := RunsAsDefaultEffort("claude-opus-4-1"); got != DefaultEffort(FamilyModel("opus")) || got != "medium" {
		t.Errorf("claude-opus-4-1 runs with %q", got)
	}
	if got := RunsAsDefaultEffort("claude-opus-4-5"); got != "" {
		t.Errorf("claude-opus-4-5 is not replaced: %q", got)
	}
}
