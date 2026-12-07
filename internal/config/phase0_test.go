package config

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// B12: setting only data_dir moves socket, database and artifacts.
func TestDataDirDerivesPaths(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("SXH_DATA_DIR", dir)
	cfg, err := Load("", nil)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Socket.Path != filepath.Join(dir, "sxh.sock") ||
		cfg.Database.Path != filepath.Join(dir, "sxh.db") ||
		cfg.Artifacts.Dir != filepath.Join(dir, "artifacts") {
		t.Fatalf("paths not derived from data_dir: %+v %+v %+v", cfg.Socket, cfg.Database, cfg.Artifacts)
	}
}

func TestDataDirKeepsExplicitPaths(t *testing.T) {
	dir := t.TempDir()
	sock := filepath.Join(dir, "custom.sock")
	t.Setenv("SXH_DATA_DIR", dir)
	t.Setenv("SXH_SOCKET_PATH", sock)
	cfg, err := Load("", func(c *Config) { c.Database.Path = filepath.Join(dir, "x.db") })
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Socket.Path != sock || cfg.Database.Path != filepath.Join(dir, "x.db") {
		t.Fatalf("explicit paths overridden: %s %s", cfg.Socket.Path, cfg.Database.Path)
	}
	if cfg.Artifacts.Dir != filepath.Join(dir, "artifacts") {
		t.Fatalf("artifacts not derived: %s", cfg.Artifacts.Dir)
	}
}

func TestDataDirFromFileDerivesPaths(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.json")
	if err := os.WriteFile(path, []byte(`{"daemon":{"dataDir":"`+dir+`"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(cfg.Socket.Path, dir) || !strings.HasPrefix(cfg.Database.Path, dir) {
		t.Fatalf("file data_dir not applied to paths: %s %s", cfg.Socket.Path, cfg.Database.Path)
	}
}

func TestRegisteredValidatorsRun(t *testing.T) {
	sentinel := errors.New("phase0 sentinel")
	fail := false
	RegisterValidator("zz_test_area", func(c *Config) error {
		if fail {
			return sentinel
		}
		return nil
	})
	defer RegisterValidator("zz_test_area", func(*Config) error { return nil })
	cfg := Default()
	if err := cfg.Validate(); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}
	fail = true
	err := cfg.Validate()
	if !errors.Is(err, sentinel) || !strings.Contains(err.Error(), "zz_test_area") {
		t.Fatalf("validator error not surfaced: %v", err)
	}
	RegisterValidator("", nil) // ignored
}

func TestAreaSubStructsAcceptEmptyObjects(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "c.json")
	if err := os.WriteFile(path, []byte(`{"hooks":{},"daemon":{"mcp":{},"agents":{},"workspace":{},"debug":{}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path, nil); err != nil {
		t.Fatalf("empty area objects must load: %v", err)
	}
	if err := os.WriteFile(path, []byte(`{"daemon":{"workspace":{"zz_not_a_field":true}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path, nil); err == nil {
		t.Fatal("fields not yet defined by an area must be rejected")
	}
}

func TestScriptPathOnlyForFake(t *testing.T) {
	cfg := Default()
	p := cfg.Providers.Registry["fake"]
	p.ScriptPath = "/tmp/script.json"
	cfg.Providers.Registry["fake"] = p
	if err := cfg.Validate(); err != nil {
		t.Fatalf("fake script_path rejected: %v", err)
	}
	cfg.Providers.Registry["oa"] = ProviderConfig{Type: "openai", Model: "m", APIKeyEnv: "K", ScriptPath: "/x"}
	if err := cfg.Validate(); err == nil {
		t.Fatal("script_path on a real provider must be rejected")
	}
}
