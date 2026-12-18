package usage_test

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/usage"
)

// Claude Code 2.1.351's /model rows on an anthropic provider without
// family aliases of its own (feature model_aliases): Opus, Fable,
// Sonnet, Haiku, the alias as the row's model and the id it stands for
// as resolved; a pin moves a row and names it "Custom Sonnet model";
// _NAME and _DESCRIPTION replace the row's text.
func TestFamilyRows(t *testing.T) {
	for _, k := range []string{"ANTHROPIC_DEFAULT_OPUS_MODEL", "ANTHROPIC_DEFAULT_FABLE_MODEL", "ANTHROPIC_DEFAULT_HAIKU_MODEL",
		"SXH_ANTHROPIC_DEFAULT_OPUS_MODEL", "SXH_ANTHROPIC_DEFAULT_FABLE_MODEL", "SXH_ANTHROPIC_DEFAULT_HAIKU_MODEL", "SXH_ANTHROPIC_DEFAULT_SONNET_MODEL"} {
		t.Setenv(k, "")
	}
	t.Setenv("ANTHROPIC_DEFAULT_SONNET_MODEL", "claude-sonnet-4-6")
	t.Setenv("ANTHROPIC_DEFAULT_HAIKU_MODEL", "x-haiku")
	t.Setenv("ANTHROPIC_DEFAULT_HAIKU_MODEL_NAME", "Tiny")
	e := start(t, func(c *config.Config) {
		c.Providers.Registry["claude"] = config.ProviderConfig{Type: "anthropic", Model: "claude-opus-5-5",
			BaseURL: "http://127.0.0.1:1", APIKeyEnv: "SXH_TEST_NO_KEY"}
	})
	l, err := usage.FromServices(e.d.App).ModelList(context.Background(), e.sid)
	if err != nil {
		t.Fatal(err)
	}
	type row struct{ model, resolved, display, desc string }
	var got []row
	for _, m := range l.Models {
		if m.Provider != "claude" {
			continue
		}
		if m.Source != usage.SourceAlias {
			t.Errorf("a row besides the family rows: %+v", m)
			continue
		}
		got = append(got, row{m.Model, m.Resolved, m.Display, m.Description})
	}
	want := []row{
		{"opus", "claude-opus-5-5", "Opus", "Opus 5.5 · For complex work and everyday tasks"},
		{"fable", "claude-fable-5-2", "Fable", "Fable 5.2 · For your toughest challenges"},
		{"sonnet", "claude-sonnet-4-6", "Sonnet 4.6", "Custom Sonnet model (claude-sonnet-4-6)"},
		{"haiku", "x-haiku", "Tiny", "Custom Haiku model"},
	}
	if len(got) != len(want) {
		t.Fatalf("rows %+v", got)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("row %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}
