package usage

import (
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// CONF-134: model.list carries each model's default effort.
func TestNativeDefaultEffort(t *testing.T) {
	levels := []string{"low", "medium", "high", "xhigh", "max"}
	for _, c := range []struct {
		mi   providers.ModelInfo
		want string
	}{
		{providers.ModelInfo{SupportsEffort: true, ThinkingMode: providers.ThinkingAdaptive}, "high"},
		{providers.ModelInfo{SupportsEffort: true, ThinkingMode: providers.ThinkingNone}, "medium"},
		{providers.ModelInfo{SupportsEffort: true, ThinkingMode: providers.ThinkingBudget}, ""},
	} {
		if got := nativeDefaultEffort(c.mi, levels); got != c.want {
			t.Errorf("%+v: %q, want %q", c.mi, got, c.want)
		}
	}
	if d := modelDTO(providers.ModelInfo{ID: "m", SupportsEffort: true, ThinkingMode: providers.ThinkingAdaptive}, false, levels); d.DefaultEffort != "high" {
		t.Fatalf("modelDTO: %+v", d)
	}
	if got := nativeDefaultEffort(providers.ModelInfo{SupportsEffort: true, ThinkingMode: providers.ThinkingAdaptive}, []string{"low", "max"}); got != "" {
		t.Fatalf("a default outside the levels: %q", got)
	}
}
