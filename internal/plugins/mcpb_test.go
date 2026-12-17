package plugins

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/mcp"
)

// mcpbZip packs files (name → content; a name ending in "*" is
// executable) as an MCPB archive.
func mcpbZip(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	for name, body := range files {
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, "*") {
			name, mode = strings.TrimSuffix(name, "*"), 0o755
		}
		h := &zip.FileHeader{Name: name, Method: zip.Deflate}
		h.SetMode(mode)
		w, err := zw.CreateHeader(h)
		if err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(body))
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// D349-27 (Claude Code 2.1.349; capture
// cc-2.1.351/r2-gaps-b/mcpb-plugin-no-args.txt): a plugin's .mcpb
// bundle is unpacked by content and its manifest's server is the
// plugin's server; a manifest without args starts the command with
// none; user_config defaults fill ${user_config.KEY}; a required option
// without a value is reported missing.
func TestLoadMCPBBundle(t *testing.T) {
	cache := filepath.Join(t.TempDir(), "mcpb")
	t.Setenv("CLAUDE_CODE_PLUGIN_MCPB_DIR", cache)
	dir := filepath.Join(t.TempDir(), "mbp")
	manifest := `{"manifest_version":"0.2","name":"bunsrv","version":"1.0.0","author":{"name":"x"},
 "server":{"type":"binary","entry_point":"run.sh","mcp_config":{"command":"${__dirname}/run.sh","env":{"GREETING":"${user_config.greeting}","SEP":"a${/}b"}}},
 "user_config":{"greeting":{"type":"string","title":"Greeting","default":"hello-default"},"token":{"type":"string","title":"Token"}}}`
	write(t, filepath.Join(dir, ".claude-plugin", "plugin.json"), `{"name":"mbp","mcpServers":"./srv.mcpb"}`, 0o644)
	write(t, filepath.Join(dir, "srv.mcpb"), string(mcpbZip(t, map[string]string{"manifest.json": manifest, "run.sh*": "#!/bin/sh\n", "lib/x.txt": "x"})), 0o644)
	p, err := Load(dir, ScopeUser)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Problems) != 0 || len(p.MCPServers) != 1 {
		t.Fatalf("problems %v servers %+v", p.Problems, p.MCPServers)
	}
	s := p.MCPServers[0]
	if s.Name != "plugin_mbp_bunsrv" || s.Bundle == nil || s.Bundle.Server != "bunsrv" || s.Cwd != "" {
		t.Fatalf("server %+v", s)
	}
	if !strings.HasPrefix(s.Bundle.Dir, cache+string(filepath.Separator)) || len(filepath.Base(s.Bundle.Dir)) != 20 {
		t.Fatalf("unpacked in %s", s.Bundle.Dir)
	}
	if s.Command != filepath.Join(s.Bundle.Dir, "run.sh") || s.Args == nil || len(s.Args) != 0 ||
		!reflect.DeepEqual(s.Env, map[string]string{"GREETING": "hello-default", "SEP": "a" + string(filepath.Separator) + "b"}) {
		t.Fatalf("definition %q %#v %v", s.Command, s.Args, s.Env)
	}
	if st, err := os.Stat(filepath.Join(s.Bundle.Dir, "run.sh")); err != nil || st.Mode().Perm()&0o100 == 0 {
		t.Fatalf("run.sh not executable: %v %v", st, err)
	}
	if b, err := os.ReadFile(filepath.Join(s.Bundle.Dir, "lib", "x.txt")); err != nil || string(b) != "x" {
		t.Fatalf("lib/x.txt: %q %v", b, err)
	}
	// Saved values win over the defaults.
	srv, missing := s.Bundle.Config(map[string]any{"greeting": "from-settings"})
	if len(missing) != 0 || srv.Env["GREETING"] != "from-settings" {
		t.Fatalf("saved: %v %v", srv.Env, missing)
	}
	// A second load reuses the unpacked folder (metadata).
	entries, _ := os.ReadDir(cache)
	p2, err := Load(dir, ScopeUser)
	if err != nil || len(p2.MCPServers) != 1 || p2.MCPServers[0].Bundle.Dir != s.Bundle.Dir {
		t.Fatalf("reload: %v %+v", err, p2)
	}
	if again, _ := os.ReadDir(cache); len(again) != len(entries) || len(entries) != 2 {
		t.Fatalf("cache entries %d then %d", len(entries), len(again))
	}

	// A required option without a value or a default.
	b := *s.Bundle
	b.Fields = map[string]mcp.BundleField{"token": {Required: true}}
	if _, missing := b.Config(nil); !reflect.DeepEqual(missing, []string{"token"}) {
		t.Fatalf("missing %v", missing)
	}
}

// An array of sources: an MCPB file, an inline object and a server
// file; a manifest without server.mcp_config and an archive entry that
// leaves the folder are refused.
func TestLoadMCPBArrayAndRefusals(t *testing.T) {
	t.Setenv("CLAUDE_CODE_PLUGIN_MCPB_DIR", filepath.Join(t.TempDir(), "mcpb"))
	dir := filepath.Join(t.TempDir(), "arr")
	write(t, filepath.Join(dir, "plugin.json"), `{"name":"arr","mcpServers":["./a.dxt",{"inline":{"command":"echo"}},"./more.json","./noserver.mcpb","./slip.mcpb"]}`, 0o644)
	write(t, filepath.Join(dir, "a.dxt"), string(mcpbZip(t, map[string]string{"manifest.json": `{"name":"a","server":{"type":"node","mcp_config":{"command":"node","args":["${__dirname}/i.js"]}}}`})), 0o644)
	write(t, filepath.Join(dir, "more.json"), `{"mcpServers":{"file":{"command":"cat"}}}`, 0o644)
	write(t, filepath.Join(dir, "noserver.mcpb"), string(mcpbZip(t, map[string]string{"manifest.json": `{"name":"n","server":{"type":"node"}}`})), 0o644)
	write(t, filepath.Join(dir, "slip.mcpb"), string(mcpbZip(t, map[string]string{"manifest.json": `{"name":"s","server":{"mcp_config":{"command":"x"}}}`, "../evil": "x"})), 0o644)
	p, err := Load(dir, ScopeUser)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, s := range p.MCPServers {
		names = append(names, s.Name)
		if s.Name == "plugin_arr_a" && (len(s.Args) != 1 || s.Args[0] != filepath.Join(s.Bundle.Dir, "i.js")) {
			t.Fatalf("a args %v", s.Args)
		}
	}
	if !reflect.DeepEqual(names, []string{"plugin_arr_a", "plugin_arr_inline", "plugin_arr_file"}) {
		t.Fatalf("servers %v", names)
	}
	probs := strings.Join(p.Problems, "\n")
	if !strings.Contains(probs, "MCPB manifest does not define a server configuration") || !strings.Contains(probs, `"../evil" leaves the folder`) || len(p.Problems) != 2 {
		t.Fatalf("problems:\n%s", probs)
	}
}
