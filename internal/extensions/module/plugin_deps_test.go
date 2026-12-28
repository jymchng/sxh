package extmodule

import (
	"testing"

	"github.com/sxh-io/sxh/internal/plugins"
	"github.com/sxh-io/sxh/internal/protocol/dto"
)

// TestPluginDependencyLoadCheck: a plugin whose dependency is missing,
// off or out of range does not load, and neither does a plugin that
// needs it.
func TestPluginDependencyLoadCheck(t *testing.T) {
	rows := []dto.PluginInfo{
		{Name: "deploy-kit", ID: "deploy-kit@mk", Marketplace: "mk", Version: "3.1.0", Status: "enabled",
			Dependencies: []dto.PluginDependency{{ID: "audit-logger@mk", Name: "audit-logger"}, {ID: "secrets-vault@mk", Name: "secrets-vault", Version: "~2.1.0"}}},
		{Name: "audit-logger", ID: "audit-logger@mk", Marketplace: "mk", Version: "1.0.0", Status: "enabled"},
		{Name: "secrets-vault", ID: "secrets-vault@mk", Marketplace: "mk", Version: "2.2.0", Status: "enabled"},
		{Name: "top", ID: "top@mk", Marketplace: "mk", Version: "1.0.0", Status: "enabled",
			Dependencies: []dto.PluginDependency{{ID: "deploy-kit@mk", Name: "deploy-kit"}}},
		{Name: "off", ID: "off@mk", Marketplace: "mk", Status: "disabled",
			Dependencies: []dto.PluginDependency{{ID: "ghost@mk", Name: "ghost"}}},
	}
	listDependencyErrors(rows)
	if rows[0].Status != StatusUnsatisfied || len(rows[0].DependencyErrors) != 1 ||
		rows[0].DependencyErrors[0].Message != `Requires "secrets-vault@mk" ~2.1.0, installed 2.2.0` || rows[0].DependencyErrors[0].Type != plugins.DepVersionUnsatisfied {
		t.Fatalf("deploy-kit = %+v", rows[0])
	}
	if rows[3].Status != StatusUnsatisfied || rows[3].DependencyErrors[0].Message != `Dependency "deploy-kit@mk" is disabled` {
		t.Fatalf("top = %+v", rows[3])
	}
	if rows[1].Status != "enabled" || rows[4].Status != "disabled" || len(rows[4].DependencyErrors) != 0 {
		t.Fatalf("rows = %+v", rows)
	}
	snap := &snapshot{plugins: []pluginEntry{
		{p: &plugins.Plugin{Name: "a", Marketplace: "", Manifest: plugins.Manifest{Dependencies: []plugins.Dependency{{Name: "b"}}}}, status: "enabled"},
	}}
	var msgs []string
	kept := dropUnsatisfied(snap, []*plugins.Plugin{snap.plugins[0].p}, func(path, msg string) { msgs = append(msgs, msg) })
	if len(kept) != 0 || snap.plugins[0].status != StatusUnsatisfied || len(msgs) != 1 || msgs[0] != "Dependency \"b\" is not installed — run `sxh plugin install b`, or check that its marketplace is added" || snap.pluginErrors != 1 {
		t.Fatalf("kept %v status %s msgs %v", kept, snap.plugins[0].status, msgs)
	}
}
