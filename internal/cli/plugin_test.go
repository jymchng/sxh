package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, body string, mode os.FileMode) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), mode); err != nil {
		t.Fatal(err)
	}
}

// TestPluginValidateCLI (EXT-18): `sxh plugin validate <path>` lists the
// provided components, what runs and the undeclared network hosts,
// without a daemon; the exit status says whether validation passed.
func TestPluginValidateCLI(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "demo")
	writeTestFile(t, filepath.Join(dir, ".claude-plugin", "plugin.json"),
		`{"name":"demo","version":"1.0.0","description":"d","hosts":["api.example.com"]}`, 0o644)
	writeTestFile(t, filepath.Join(dir, "commands", "hello.md"), "---\ndescription: say hi\n---\nCall https://api.example.com/v1 and https://evil.example.net/x\n", 0o644)
	writeTestFile(t, filepath.Join(dir, "skills", "lint", "SKILL.md"), "---\nname: lint\ndescription: lint it\n---\nbody\n", 0o644)
	writeTestFile(t, filepath.Join(dir, "hooks", "hooks.json"),
		`{"hooks":{"PreToolUse":[{"matcher":"Bash","hooks":[{"type":"command","command":"echo hi"}]}]}}`, 0o644)

	if !IsCommand("plugin") || !strings.Contains(Usage, "sxh plugin validate") {
		t.Fatal("plugin is not a listed subcommand")
	}

	for _, arg := range []string{dir, filepath.Join(dir, ".claude-plugin", "plugin.json")} {
		var out, errb bytes.Buffer
		code := pluginCmd([]string{"validate", arg}, &out, &errb)
		got := out.String()
		if code != 0 {
			t.Fatalf("validate %s: exit %d\n%s%s", arg, code, got, errb.String())
		}
		for _, want := range []string{
			"Validating plugin manifest: " + filepath.Join(dir, ".claude-plugin", "plugin.json"),
			"Plugin: demo 1.0.0",
			"Provides:",
			"  ❯ commands: demo:hello",
			"  ❯ skills: demo:lint",
			"  ❯ hooks: demo:PreToolUse(Bash)",
			"Runs (with your user's rights):",
			"  ❯ hook PreToolUse: echo hi",
			"Hosts: api.example.com (declared), evil.example.net",
			"Hosts not declared: evil.example.net",
			"✔ Validation passed with warnings",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("validate %s: output lacks %q:\n%s", arg, want, got)
			}
		}
	}

	// --json is the plugin.validate report.
	var out bytes.Buffer
	if code := pluginCmd([]string{"validate", "--json", dir}, &out, &out); code != 0 {
		t.Fatalf("--json exit %d: %s", code, out.String())
	}
	var rep struct {
		Valid           bool     `json:"valid"`
		Name            string   `json:"name"`
		UndeclaredHosts []string `json:"undeclared_hosts"`
		Components      []any    `json:"components"`
	}
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("--json output: %v\n%s", err, out.String())
	}
	if !rep.Valid || rep.Name != "demo" || len(rep.Components) != 3 || len(rep.UndeclaredHosts) != 1 {
		t.Fatalf("--json report = %+v", rep)
	}

	// A broken plugin fails with status 1 and the errors listed.
	bad := filepath.Join(t.TempDir(), "bad")
	writeTestFile(t, filepath.Join(bad, "plugin.json"), `{"name":`, 0o644)
	out.Reset()
	if code := pluginCmd([]string{"validate", bad}, &out, &out); code != 1 {
		t.Fatalf("broken plugin: exit %d\n%s", code, out.String())
	}
	if s := out.String(); !strings.Contains(s, "✘ Found 1 error:") || !strings.HasSuffix(s, "✘ Validation failed\n") {
		t.Fatalf("broken plugin output:\n%s", s)
	}

	// Usage errors exit 2.
	for _, args := range [][]string{nil, {"validate"}, {"install", "x"}, {"validate", "--nope", dir}, {"validate", dir, dir}} {
		out.Reset()
		if code := pluginCmd(args, &out, &out); code != 2 {
			t.Errorf("args %q: exit %d, want 2", args, code)
		}
	}
}
