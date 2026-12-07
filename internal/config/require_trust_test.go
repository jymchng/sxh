package config

import (
	"os"
	"path/filepath"
	"testing"
)

// TOOL-82: workspace.require_trust is on unless the configuration says
// false: a file that does not mention it keeps the default, and
// SXH_REQUIRE_TRUST overrides the file.
func TestRequireTrustDefaultsToTrue(t *testing.T) {
	if !Default().Workspace.RequireTrust {
		t.Fatal("Default(): workspace.require_trust is off")
	}
	dir := t.TempDir()
	load := func(body string) bool {
		t.Helper()
		path := filepath.Join(dir, "config.json")
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := Load(path, func(c *Config) { c.DataDir = dir })
		if err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		return cfg.Workspace.RequireTrust
	}
	if cfg, err := Load("", func(c *Config) { c.DataDir = dir }); err != nil || !cfg.Workspace.RequireTrust {
		t.Fatalf("no file: %v %+v", err, cfg)
	}
	for body, want := range map[string]bool{
		`{}`:               true,
		`{"workspace":{}}`: true,
		`{"permissions":{"default_effect":"ask"}}`: true,
		`{"workspace":{"require_trust":true}}`:     true,
		`{"workspace":{"require_trust":false}}`:    false,
	} {
		if got := load(body); got != want {
			t.Errorf("%s: require_trust = %v, want %v", body, got, want)
		}
	}
	t.Setenv("SXH_REQUIRE_TRUST", "false")
	if load(`{}`) || load(`{"workspace":{"require_trust":true}}`) {
		t.Error("SXH_REQUIRE_TRUST=false did not switch the gate off")
	}
	t.Setenv("SXH_REQUIRE_TRUST", "1")
	if !load(`{"workspace":{"require_trust":false}}`) {
		t.Error("SXH_REQUIRE_TRUST=1 did not switch the gate on")
	}
}
