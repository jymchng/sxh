package claudemodel

import "testing"

// Claude Code 2.1.351's aliases (probes of 2026-12-18 against the parity
// stub, docs/cc-parity/captures/cc-2.1.351/aliases/NOTES.md).
func TestResolveAlias(t *testing.T) {
	pins := map[string]string{
		"ANTHROPIC_DEFAULT_OPUS_MODEL": "x-opus", "ANTHROPIC_DEFAULT_SONNET_MODEL": "x-sonnet",
		"ANTHROPIC_DEFAULT_HAIKU_MODEL": "x-haiku", "ANTHROPIC_DEFAULT_FABLE_MODEL": "x-fable",
	}
	env := func(k string) (string, bool) { v, ok := pins[k]; return v, ok }
	for _, c := range []struct {
		name       string
		plan       bool
		want, pin  string
		notAnAlias bool
	}{
		{"sonnet", false, "claude-sonnet-5-5", "x-sonnet", false},
		{"Sonnet", false, "claude-sonnet-5-5", "x-sonnet", false},
		{"OPUS", false, "claude-opus-5-5", "x-opus", false},
		{"haiku", false, "claude-haiku-5-5", "x-haiku", false},
		{"fable", false, "claude-fable-5-2", "x-fable", false},
		{"best", false, "claude-opus-5-5", "x-opus", false},
		{"default", false, "claude-opus-5-5", "x-opus[1m]", false},
		{"sonnet[1m]", false, "claude-sonnet-5-5", "x-sonnet[1m]", false},
		{"opus[1m]", false, "claude-opus-5-5", "x-opus[1m]", false},
		{"fable[1m]", false, "claude-fable-5-2", "x-fable[1m]", false},
		{"haiku[1m]", false, "claude-haiku-5-5", "x-haiku[1m]", false},
		{"opusplan", false, "claude-sonnet-5-5", "x-sonnet", false},
		{"opusplan", true, "claude-opus-5-5", "x-opus[1m]", false},
		{"opusplan[1m]", false, "claude-sonnet-5-5", "x-sonnet[1m]", false},
		{"opusplan[1m]", true, "claude-opus-5-5", "x-opus[1m]", false},
		{"haiku", true, "claude-sonnet-5-5", "x-sonnet", false},
		{"haiku[1m]", true, "claude-haiku-5-5", "x-haiku[1m]", false},
		{"sonnet", true, "claude-sonnet-5-5", "x-sonnet", false},
		{"claude-sonnet-4-6", false, "", "", true},
		{"inherit", false, "", "", true},
	} {
		got, ok := ResolveAlias(c.name, c.plan, nil)
		if ok == c.notAnAlias || got != c.want {
			t.Errorf("ResolveAlias(%q, plan %v) = %q %v, want %q", c.name, c.plan, got, ok, c.want)
		}
		if got, _ := ResolveAlias(c.name, c.plan, env); got != c.pin {
			t.Errorf("pinned ResolveAlias(%q, plan %v) = %q, want %q", c.name, c.plan, got, c.pin)
		}
	}
	if !ModeDependent("haiku") || ModeDependent("haiku[1m]") || !ModeDependent("OpusPlan") {
		t.Error("ModeDependent")
	}
}

func TestStripLong(t *testing.T) {
	for _, c := range []struct {
		in, id string
		long   bool
	}{
		{"claude-opus-4-6[1m]", "claude-opus-4-6", true},
		{"claude-sonnet-4-6[1M]", "claude-sonnet-4-6", true},
		{"x-opus[1m]", "x-opus", true},
		{"claude-sonnet-5-5[1m]", "claude-sonnet-5-5", false},
		{"claude-opus-4-6", "claude-opus-4-6", false},
	} {
		if id, long := StripLong(c.in); id != c.id || long != c.long {
			t.Errorf("StripLong(%q) = %q %v, want %q %v", c.in, id, long, c.id, c.long)
		}
	}
}
