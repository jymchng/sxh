package application_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/observability"
)

// tools.list describes web_fetch and web_search; web.fetch.disabled and
// web.search.backend "off" remove them.
func TestWebToolsListed(t *testing.T) {
	names := func(mut func(*config.Config)) map[string]bool {
		dir := t.TempDir()
		cfg := config.Default()
		cfg.DataDir = dir
		cfg.Database.Path = filepath.Join(dir, "app.db")
		cfg.Socket.Path = filepath.Join(dir, "app.sock")
		cfg.HTTP.Enabled = false
		cfg.Artifacts.Dir = filepath.Join(dir, "art")
		cfg.Log.Level = "error"
		cfg.Workers.Embedded = 1
		mut(&cfg)
		app, err := application.New(context.Background(), &cfg, observability.NewNopLogger())
		if err != nil {
			t.Fatal(err)
		}
		defer app.Close(context.Background())
		out := map[string]bool{}
		for _, d := range app.ToolsDefinitions() {
			out[d.Name] = true
		}
		return out
	}
	if got := names(func(*config.Config) {}); !got["web_fetch"] || !got["web_search"] {
		t.Fatalf("default: %v", got)
	}
	got := names(func(c *config.Config) { c.Web.Fetch.Disabled = true; c.Web.Search.Backend = "off" })
	if got["web_fetch"] || got["web_search"] {
		t.Fatalf("disabled: %v", got)
	}
}
