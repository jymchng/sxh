package usage

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/config"
)

// The catalog looks a bare model name up in the settings file's
// provider order (config.Providers.Order), as the daemon does for the
// top-level "model" at start.
func TestBuildCatalogKeepsProviderFileOrder(t *testing.T) {
	pc := func(ids ...string) config.ProviderConfig {
		p := config.ProviderConfig{Type: "openai", Model: ids[0]}
		for _, id := range ids {
			p.Models = append(p.Models, config.ModelConfig{ID: id})
		}
		return p
	}
	cfg := &config.Config{}
	cfg.Providers.Default = "main"
	cfg.Providers.Order = []string{"main", "zeta", "alpha"}
	cfg.Providers.Registry = map[string]config.ProviderConfig{
		"main": pc("m"), "zeta": pc("z", "shared"), "alpha": pc("a", "shared"),
	}
	if p, _ := BuildCatalog(cfg, nil).ResolveRef(context.Background(), "", "shared"); p != "zeta" {
		t.Fatalf("shared resolves to %s, want zeta (first in the file)", p)
	}
}
