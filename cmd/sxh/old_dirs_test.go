package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// sxh reads and writes only ~/.sxh, ~/.sxh.json and <project>/.sxh. The
// directories of versions up to 0.1.27 (~/.config/sxh,
// ~/.local/state/sxh, ~/.local/share/sxh) are the user's to move by
// hand: no command reads them, moves them or links them.
//
// Regression test for 2026-12-07, when sxh still moved those directories
// on its own: a test ran the built `sxh -h` with the environment of `go
// test`, and the developer's real directories moved. The binaries here
// are built the way every test builds them and run in a home that has
// the three directories.
func TestOldDirectoriesAreLeftAlone(t *testing.T) {
	if testing.Short() {
		t.Skip("builds sxh and sxh-daemon")
	}
	bin := t.TempDir()
	build := exec.Command("go", "build", "-buildvcs=false", "-o", bin+string(filepath.Separator), "./cmd/sxh", "./cmd/sxh-daemon")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	dir, err := os.MkdirTemp("", "sxhold")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	home := filepath.Join(dir, "home")
	old := map[string]string{
		// Not valid JSON: reading any of them would be reported.
		filepath.Join(home, ".config", "sxh", "tui.json"):              "{old tui",
		filepath.Join(home, ".config", "sxh", "config.json"):           "{old config",
		filepath.Join(home, ".config", "sxh", "settings.json"):         "{old settings",
		filepath.Join(home, ".local", "state", "sxh", "history.jsonl"): "{old history",
		filepath.Join(home, ".local", "share", "sxh", "sxh.db"):        "not a database",
	}
	for p, body := range old {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	// Nothing of the developer's environment reaches the binaries.
	env := []string{"HOME=" + home, "PATH=" + os.Getenv("PATH"), "XDG_RUNTIME_DIR=" + filepath.Join(dir, "run"),
		"SXH_HTTP_ENABLED=false"}
	run := func(name string, args ...string) string {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, filepath.Join(bin, name), args...)
		c.Env = env
		c.Dir = dir
		var out bytes.Buffer
		c.Stdout, c.Stderr = &out, &out
		_ = c.Run()
		if ctx.Err() != nil {
			t.Fatalf("%s %v did not exit:\n%s", name, args, out.String())
		}
		return out.String()
	}
	for _, c := range [][]string{
		{"sxh", "-h"}, {"sxh", "--version"}, {"sxh", "version"},
		{"sxh", "config", "validate"}, {"sxh", "daemon", "status"}, {"sxh", "session", "list"},
		{"sxh-daemon", "-version"},
	} {
		out := run(c[0], c[1:]...)
		for p, body := range old {
			fi, err := os.Lstat(filepath.Dir(p))
			if err != nil || !fi.IsDir() {
				t.Fatalf("after %v: %s is no longer a directory (%v)\n%s", c, filepath.Dir(p), err, out)
			}
			if b, err := os.ReadFile(p); err != nil || string(b) != body {
				t.Fatalf("after %v: %s changed (%v)\n%s", c, p, err, out)
			}
		}
		if bytes.Contains([]byte(out), []byte("old ")) || bytes.Contains([]byte(out), []byte(filepath.Join(".config", "sxh"))) {
			t.Fatalf("%v read a file of the old directories:\n%s", c, out)
		}
		// Nothing of them appears in the new directory.
		for _, name := range []string{"tui.json", "config.json", "settings.json", "history.jsonl", "sxh.db"} {
			if _, err := os.Lstat(filepath.Join(home, ".sxh", name)); err == nil {
				t.Fatalf("after %v: ~/.sxh/%s exists", c, name)
			}
		}
	}
}
