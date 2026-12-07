package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A binary built from source never moves the files of earlier versions
// on its own, whatever HOME it is started with.
//
// Regression test for 2026-12-07: a test ran the built `sxh -h` with the
// environment of `go test`, and the developer's real ~/.config/sxh and
// ~/.local/state/sxh moved into ~/.sxh. The binaries here are built the
// way every test and every developer builds them (plain `go build`), and
// run in a home that has the three directories of an earlier version.
func TestSourceBuildNeverMovesTheFilesOfEarlierVersions(t *testing.T) {
	if testing.Short() {
		t.Skip("builds sxh and sxh-daemon")
	}
	bin := t.TempDir()
	build := exec.Command("go", "build", "-buildvcs=false", "-o", bin+string(filepath.Separator), "./cmd/sxh", "./cmd/sxh-daemon")
	build.Dir = filepath.Join("..", "..")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	dir, err := os.MkdirTemp("", "sxhsrc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	home := filepath.Join(dir, "home")
	legacy := map[string]string{
		filepath.Join(home, ".config", "sxh", "tui.json"):              `{"theme":"dark"}`,
		filepath.Join(home, ".local", "state", "sxh", "history.jsonl"): "",
		filepath.Join(home, ".local", "share", "sxh", "sxh.db"):        "not a database: nothing may open it",
	}
	for p, body := range legacy {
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
	run := func(extra []string, name string, args ...string) (string, int) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		c := exec.CommandContext(ctx, filepath.Join(bin, name), args...)
		c.Env = append(append([]string{}, env...), extra...)
		c.Dir = dir
		var out bytes.Buffer
		c.Stdout, c.Stderr = &out, &out
		err := c.Run()
		if ctx.Err() != nil {
			t.Fatalf("%s %v did not exit:\n%s", name, args, out.String())
		}
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatalf("%s %v: %v", name, args, err)
		}
		return out.String(), code
	}
	untouched := func(after string) {
		t.Helper()
		for p, body := range legacy {
			fi, err := os.Lstat(filepath.Dir(p))
			if err != nil || !fi.IsDir() {
				t.Fatalf("after %s: %s is no longer a directory (%v)", after, filepath.Dir(p), err)
			}
			if b, err := os.ReadFile(p); err != nil || string(b) != body {
				t.Fatalf("after %s: %s changed (%v)", after, p, err)
			}
		}
		if _, err := os.Lstat(filepath.Join(home, ".sxh")); err == nil {
			t.Fatalf("after %s: ~/.sxh was created", after)
		}
		if _, err := os.Lstat(filepath.Join(home, ".sxh.json")); err == nil {
			t.Fatalf("after %s: ~/.sxh.json was created", after)
		}
	}

	// What only says what the binary is reads and moves nothing.
	for _, args := range [][]string{{"-h"}, {"--help"}, {"--version"}, {"version"}, {"session", "-h"}, {"profile", "help"}} {
		out, _ := run(nil, "sxh", args...)
		if strings.Contains(out, "source build") {
			t.Fatalf("sxh %v: %s", args, out)
		}
		untouched("sxh " + strings.Join(args, " "))
	}
	if out, code := run(nil, "sxh-daemon", "-version"); code != 0 {
		t.Fatalf("sxh-daemon -version: %d %s", code, out)
	}
	untouched("sxh-daemon -version")

	// What would use the files stops, says why, and moves nothing.
	for _, args := range [][]string{{"config", "validate"}, {"session", "list"}, {"-p", "hello"}} {
		out, code := run(nil, "sxh", args...)
		if code == 0 || !strings.Contains(out, "source build") || !strings.Contains(out, "SXH_MIGRATE=1") {
			t.Fatalf("sxh %v: exit %d\n%s", args, code, out)
		}
		untouched("sxh " + strings.Join(args, " "))
	}
	out, code := run(nil, "sxh-daemon", "-log-level", "error")
	if code == 0 || !strings.Contains(out, "source build") {
		t.Fatalf("sxh-daemon: exit %d\n%s", code, out)
	}
	untouched("sxh-daemon")
	// A daemon with its own data directory still does not take the
	// user's configuration.
	out, code = run([]string{"SXH_DATA_DIR=" + filepath.Join(dir, "data")}, "sxh-daemon", "-log-level", "error")
	if code == 0 || !strings.Contains(out, "source build") {
		t.Fatalf("sxh-daemon with a data directory: exit %d\n%s", code, out)
	}
	untouched("sxh-daemon with a data directory")

	// Turned off: the binary works beside the files and leaves them.
	if out, code := run([]string{"SXH_NO_MIGRATE=1", "SXH_CONFIG_DIR=" + filepath.Join(dir, "own")}, "sxh", "config", "validate"); strings.Contains(out, "source build") {
		t.Fatalf("sxh config validate in its own directory: exit %d\n%s", code, out)
	}
	untouched("sxh config validate with SXH_CONFIG_DIR")

	// Asked for: the files move, as in a release build.
	out, _ = run([]string{"SXH_MIGRATE=1"}, "sxh", "config", "validate")
	if !strings.Contains(out, "moved the files of earlier versions") {
		t.Fatalf("sxh config validate with SXH_MIGRATE=1:\n%s", out)
	}
	if b, err := os.ReadFile(filepath.Join(home, ".sxh", "tui.json")); err != nil || string(b) != `{"theme":"dark"}` {
		t.Fatalf("tui.json did not move: %v", err)
	}
	if fi, err := os.Lstat(filepath.Join(home, ".config", "sxh")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("the old configuration directory is not a link: %v", err)
	}
	// The data directory is the daemon's to move: the client left it.
	if fi, err := os.Lstat(filepath.Join(home, ".local", "share", "sxh")); err != nil || !fi.IsDir() {
		t.Fatalf("the client moved the data directory: %v", err)
	}
}
