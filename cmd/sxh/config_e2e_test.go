package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// CFG-18..23, end to end: the built sxh runs `sxh config …` through the
// built sxh-daemon, in a home of its own, without a running daemon.
// `config` is a command here and a prompt in Claude Code (a marked
// difference, docs/differences-from-cc.md): no session starts.
func TestConfigCommandEndToEnd(t *testing.T) {
	if testing.Short() {
		t.Skip("builds sxh and sxh-daemon")
	}
	bin := t.TempDir()
	build := exec.Command("go", "build", "-buildvcs=false", "-o", bin+string(filepath.Separator), "./cmd/sxh", "./cmd/sxh-daemon")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	dir, err := os.MkdirTemp("", "sxhcfg")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	home, proj := filepath.Join(dir, "home"), filepath.Join(dir, "proj")
	for _, d := range []string{home, proj} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	editor := filepath.Join(dir, "editor.sh")
	if err := os.WriteFile(editor, []byte("#!/bin/sh\nprintf '%s\\n' '{\"model\": \"from-the-editor\"}' > \"$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Nothing of the developer's environment reaches the binaries.
	env := []string{"HOME=" + home, "SXH_CONFIG_DIR=" + filepath.Join(home, ".sxh"), "PATH=" + os.Getenv("PATH"),
		"XDG_RUNTIME_DIR=" + filepath.Join(dir, "run"), "SXH_HTTP_ENABLED=false", "EDITOR=" + editor,
		"OPENAI_API_KEY=sk-not-a-real-key", "OPENAI_BASE_URL=http://127.0.0.1:9/v1"}
	run := func(args ...string) (string, string, int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, filepath.Join(bin, "sxh"), args...)
		c.Env, c.Dir = env, proj
		var out, errb bytes.Buffer
		c.Stdout, c.Stderr = &out, &errb
		err := c.Run()
		if ctx.Err() != nil {
			t.Fatalf("sxh %v did not exit:\n%s%s", args, out.String(), errb.String())
		}
		code := 0
		if err != nil {
			code = c.ProcessState.ExitCode()
		}
		return out.String(), errb.String(), code
	}
	ok := func(args ...string) string {
		t.Helper()
		out, errb, code := run(args...)
		if code != 0 {
			t.Fatalf("sxh %v: status %d\n%s%s", args, code, out, errb)
		}
		return out
	}
	user := filepath.Join(home, ".sxh", "settings.json")

	out := ok("config", "init")
	for _, want := range []string{"Wrote ~/.sxh/settings.json (user)", `provider "openai"`, "$OPENAI_API_KEY", "~/.sxh/settings.example.jsonc"} {
		if !strings.Contains(out, want) {
			t.Errorf("config init lacks %q:\n%s", want, out)
		}
	}
	text, err := os.ReadFile(user)
	if err != nil || strings.Contains(string(text), "sk-not-a-real-key") || !strings.Contains(string(text), `"apiKeyEnv": "OPENAI_API_KEY"`) {
		t.Fatalf("the starter file (%v):\n%s", err, text)
	}
	if ex, err := os.ReadFile(filepath.Join(home, ".sxh", "settings.example.jsonc")); err != nil || !strings.Contains(string(ex), "sxh never reads this file") {
		t.Fatalf("the example: %v", err)
	}
	ok("config", "set", "model", "openai/gpt-6-luna")
	ok("config", "add", "permissions.allow", "Bash(git status)")
	ok("config", "set", "model", "sonnet", "--local")
	if out := ok("config", "get", "model", "--show-origin"); out != "local\t.sxh/settings.local.json\tsonnet\nuser\t~/.sxh/settings.json\topenai/gpt-6-luna\n" {
		t.Fatalf("get --show-origin: %q", out)
	}
	if out := ok("config", "list", "--user"); !strings.Contains(out, `permissions.allow = ["Bash(git status)"]`) || !strings.Contains(out, `providers.openai.type = "openai"`) {
		t.Fatalf("list --user:\n%s", out)
	}
	var merged map[string]any
	if err := json.Unmarshal([]byte(ok("config", "list", "--json")), &merged); err != nil || merged["model"] != "sonnet" {
		t.Fatalf("list --json: %v %v", merged, err)
	}
	if out := ok("config", "path"); strings.TrimSpace(out) != user {
		t.Fatalf("path: %q", out)
	}
	if out := ok("config", "validate"); !strings.Contains(out, "valid") || strings.Contains(out, "Invalid settings") {
		t.Fatalf("validate:\n%s", out)
	}
	// Options of sxh before the command do not make it a prompt.
	if out := ok("--model", "x", "config", "get", "model"); out != "sonnet\n" {
		t.Fatalf("sxh --model x config get model: %q", out)
	}
	// Exit statuses: an unset key, a refused value, a file with errors.
	if _, errb, code := run("config", "get", "outputStyle"); code != 1 || !strings.Contains(errb, "outputStyle is not set") {
		t.Fatalf("get of an unset key: %d %s", code, errb)
	}
	if _, errb, code := run("config", "set", "cleanupPeriodDays", "soon"); code != 1 || !strings.Contains(errb, "sxh config:") {
		t.Fatalf("a refused value: %d %s", code, errb)
	}
	if err := os.WriteFile(filepath.Join(proj, ".sxh", "settings.json"), []byte(`{"cleanupPeriodDays": "soon"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, _, code := run("config", "validate"); code != 1 || !strings.Contains(out, "- .sxh/settings.json › cleanupPeriodDays: ") {
		t.Fatalf("validate with a broken file: %d\n%s", code, out)
	}
	// The editor ($EDITOR), then the check.
	if out := ok("config", "edit"); !strings.Contains(out, "~/.sxh/settings.json (user) is valid.") {
		t.Fatalf("edit:\n%s", out)
	}
	if out := ok("config", "get", "model", "--user"); out != "from-the-editor\n" {
		t.Fatalf("after edit: %q", out)
	}
	// Help, marked as sxh's own.
	if out := ok("config", "--help"); !strings.Contains(out, "Usage: sxh config") || !strings.Contains(out, "sxh only") {
		t.Fatalf("config --help:\n%s", out)
	}
	if out := ok("--help"); !strings.Contains(strings.Join(strings.Fields(out), " "), "read and change the settings files (sxh only)") {
		t.Fatalf("sxh --help does not list config as sxh only:\n%s", out)
	}
	// No daemon was started for any of it: no socket, no database.
	_ = filepath.WalkDir(filepath.Join(dir, "run"), func(p string, d os.DirEntry, err error) error {
		if err == nil && d.Type()&os.ModeSocket != 0 {
			t.Errorf("a daemon listens at %s", p)
		}
		return nil
	})
	if _, err := os.Stat(filepath.Join(home, ".sxh", "sxh.db")); err == nil {
		t.Fatal("a daemon created its database")
	}
}
