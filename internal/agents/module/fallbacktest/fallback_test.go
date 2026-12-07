// Package fallbacktest runs the agents module in a daemon that links no
// trust module (only the agents module is registered in this test
// binary), to cover the agents.trust_project_definitions fallback.
package fallbacktest

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/observability"

	_ "github.com/sxh-io/sxh/internal/agents/module"
)

func newServices(t *testing.T, trustProject bool) *application.Services {
	t.Helper()
	if slices.Contains(application.RegisteredModules(), "trust") {
		t.Fatal("this binary must not link a trust module")
	}
	dir := t.TempDir()
	cfg := config.Default()
	cfg.Workspace.RequireTrust = false // sessions in temporary folders nobody trusted
	cfg.DataDir = dir
	cfg.Database.Path = filepath.Join(dir, "app.db")
	cfg.Socket.Path = filepath.Join(dir, "app.sock")
	cfg.HTTP.Enabled = false
	cfg.Artifacts.Dir = filepath.Join(dir, "art")
	cfg.Log.Level = "error"
	cfg.Agents.UserDir = filepath.Join(dir, "user-agents")
	cfg.Agents.TrustProjectDefinitions = trustProject
	app, err := application.New(context.Background(), &cfg, observability.NewNopLogger())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close(context.Background()) })
	return app
}

// Without a trust module, agents.trust_project_definitions decides
// whether project agent definitions are read.
func TestConfigFallbackDecidesProjectDefinitions(t *testing.T) {
	for _, trust := range []bool{false, true} {
		app := newServices(t, trust)
		ctx := context.Background()
		ws := filepath.Join(t.TempDir(), "ws")
		dir := filepath.Join(ws, ".claude", "agents")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		def := "---\nname: proj\ndescription: Project agent.\n---\nbody\n"
		if err := os.WriteFile(filepath.Join(dir, "proj.md"), []byte(def), 0o644); err != nil {
			t.Fatal(err)
		}
		s, err := app.SessionCreate(ctx, "s", ws, "")
		if err != nil {
			t.Fatal(err)
		}
		list, err := app.Agents().ListDefinitions(ctx, s.ID)
		if err != nil {
			t.Fatal(err)
		}
		has := slices.ContainsFunc(list.Definitions, func(d application.DefinitionView) bool { return d.Name == "proj" })
		if has != trust || list.WorkspaceTrusted != trust || list.ProjectSkipped == trust {
			t.Fatalf("trust=%v: has=%v trusted=%v skipped=%v", trust, has, list.WorkspaceTrusted, list.ProjectSkipped)
		}
	}
}
