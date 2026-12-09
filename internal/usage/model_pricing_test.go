package usage

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/settings"
)

// CFG-01 (stored keys): modelPricing of the managed settings prices a
// model at the organization's rates (overrides) or scales the list
// price (multiplier); the same key in the user settings is ignored.
func TestManagedModelPricing(t *testing.T) {
	dir := t.TempDir()
	user, managed := filepath.Join(dir, "cfg", "settings.json"), filepath.Join(dir, "etc", "managed-settings.json")
	write := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	list := &providers.Pricing{InputPerMTok: 10, OutputPerMTok: 20, CacheReadPerMTok: 1, CacheWritePerMTok: 12}
	write(user, `{"modelPricing": {"multiplier": 0.5}}`)
	store := settings.NewStore(settings.Paths{User: user, Managed: managed}, nil, dir)
	if p := applyModelPricing(list, store.Snapshot("", false), "m1"); p.Factor() != 1 {
		t.Fatalf("the user's modelPricing was applied: %+v", p)
	}
	write(managed, `{"modelPricing": {"multiplier": 0.5, "overrides": {"m2": {"input": 3, "output": 6, "cacheRead": 0.3, "cacheWrite5m": 4, "cacheWrite1h": 7,
		"longPrompt": {"abovePromptTokens": 1000, "input": 30, "output": 60, "cacheRead": 3, "cacheWrite5m": 40, "cacheWrite1h": 70}}}}}`)
	store = settings.NewStore(settings.Paths{User: user, Managed: managed}, nil, dir)
	snap := store.Snapshot("", false)
	if p := applyModelPricing(list, snap, "m1"); p.Factor() != 0.5 || p.CostMicroUSD(1000, 1000, 0, 0) != 15000 {
		t.Fatalf("multiplier: %+v", p)
	}
	p := applyModelPricing(nil, snap, "m2")
	if p == nil || p.InputPerMTok != 3 || p.OutputPerMTok != 6 || p.CacheReadPerMTok != 0.3 || p.CacheWritePerMTok != 4 || p.CacheWrite1hPerMTok != 7 || p.Factor() != 1 {
		t.Fatalf("override: %+v", p)
	}
	if got, long := p.CostMicroUSD(1000, 10, 0, 0), p.CostMicroUSD(1001, 10, 0, 0); got != 3060 || long != 30630 {
		t.Fatalf("longPrompt: %d %d", got, long)
	}
	if applyModelPricing(nil, snap, "m3") != nil {
		t.Fatal("a model without a price got one")
	}
}
