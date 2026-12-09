package parity

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
)

// TestRequestShapes replays the CI scenarios (scenarios/*.json with
// "ci": true) with sxh alone, against the recording stub, and compares
// sxh's requests and print-mode output with Claude Code's, recorded by
// scripts/parity/run.sh into testdata/golden. Every difference must be
// classified in known.json: a new one (a beta header added, a body
// field dropped, a tool schema changed) fails the test.
//
// The binaries are built once (or taken from SXH_TUI_BIN and SXHD_BIN,
// as in tests/tui). Nothing leaves the machine: the stub listens on
// 127.0.0.1 and every other connection goes to a dead local proxy.
func TestRequestShapes(t *testing.T) {
	if testing.Short() {
		t.Skip("builds sxh and runs it: not in -short mode")
	}
	known, err := LoadKnown("known.json")
	if err != nil {
		t.Fatal(err)
	}
	scs, err := LoadScenarios("scenarios")
	if err != nil {
		t.Fatal(err)
	}
	var runs []Run
	for _, s := range scs {
		for _, r := range s.Runs() {
			if r.CI && r.Mode != ModeTUI {
				runs = append(runs, r)
			}
		}
	}
	if len(runs) == 0 {
		t.Fatal("no CI scenario")
	}
	sxh := sxhBinary(t)
	used := map[string]bool{}
	var mu sync.Mutex
	// At most four runs at a time: each starts its own sxh-daemon.
	sem := make(chan struct{}, 4)
	t.Run("runs", func(t *testing.T) {
		for _, r := range runs {
			t.Run(r.ID(), func(t *testing.T) {
				t.Parallel()
				sem <- struct{}{}
				defer func() { <-sem }()
				if r.Network == NetProxy && runtime.GOOS != "linux" {
					t.Skip("the proxy runs trust the stub's authority with SSL_CERT_FILE, which Go reads on Linux only")
				}
				golden := filepath.Join("testdata", "golden", r.FileID()+".json")
				b, err := os.ReadFile(golden)
				if err != nil {
					t.Fatalf("no Claude Code capture for %s (%v): record it with scripts/parity/run.sh --golden", r.ID(), err)
				}
				var cc Shape
				if err := json.Unmarshal(b, &cc); err != nil {
					t.Fatal(err)
				}
				res, err := Exec(context.Background(), Program{Name: Sxh, Bin: sxh}, r, filepath.Join(t.TempDir(), "run"))
				if err != nil {
					t.Fatal(err)
				}
				if res.Error != "" {
					t.Fatalf("sxh run: %s\nstderr:\n%s", res.Error, res.Stderr)
				}
				ds := Classify(Compare(&cc, ShapeOf(res, r.Mode)), known)
				var bad []string
				for _, d := range ds {
					mu.Lock()
					used[d.Known] = true
					mu.Unlock()
					if d.Class == "" {
						bad = append(bad, describe(d))
					}
				}
				if len(bad) > 0 {
					t.Errorf("%d difference(s) from Claude Code's requests that tests/parity/known.json does not classify "+
						"(fix sxh, or classify them: docs/cc-parity/harness-report.md):\n%s", len(bad), strings.Join(bad, "\n"))
				}
			})
		}
	})
	if t.Failed() {
		return
	}
	for _, k := range known {
		if !used[k.ID] && !strings.HasPrefix(k.ID, "tui-") && !strings.HasPrefix(k.ID, "cc-only-") {
			t.Logf("known difference %s matched nothing in the CI runs (fixed, or only seen outside CI)", k.ID)
		}
	}
}

func describe(d Diff) string {
	clip := func(s string) string {
		if len(s) > 400 {
			return s[:400] + "…"
		}
		return s
	}
	s := fmt.Sprintf("  %s | %s | %s\n    Claude Code: %s\n    sxh:         %s", d.Run, d.Where, d.Field, clip(d.CC), clip(d.Sxh))
	if d.Detail != "" {
		s += "\n    " + strings.ReplaceAll(clip(d.Detail), "\n", "\n    ")
	}
	return s
}

var (
	buildOnce sync.Once
	buildDir  string
	buildErr  error
)

// sxhBinary returns an sxh binary with sxh-daemon in the same
// directory: $SXH_TUI_BIN and $SXHD_BIN when both are set (they are
// linked into one directory), else both built once.
func sxhBinary(t *testing.T) string {
	t.Helper()
	buildOnce.Do(func() {
		buildDir, buildErr = os.MkdirTemp("", "sxh-parity-bin-")
		if buildErr != nil {
			return
		}
		if tui, d := os.Getenv("SXH_TUI_BIN"), os.Getenv("SXHD_BIN"); tui != "" && d != "" {
			for name, src := range map[string]string{"sxh": tui, "sxh-daemon": d} {
				abs, err := filepath.Abs(src)
				if err != nil {
					buildErr = err
					return
				}
				if buildErr = os.Symlink(abs, filepath.Join(buildDir, name)); buildErr != nil {
					return
				}
			}
			return
		}
		cmd := exec.Command("go", "build", "-o", buildDir+string(os.PathSeparator), "./cmd/sxh", "./cmd/sxh-daemon")
		cmd.Dir = filepath.Join("..", "..")
		out, err := cmd.CombinedOutput()
		if err != nil {
			buildErr = fmt.Errorf("go build: %v\n%s", err, out)
		}
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return filepath.Join(buildDir, "sxh")
}

func TestMain(m *testing.M) {
	code := m.Run()
	if buildDir != "" {
		_ = os.RemoveAll(buildDir)
	}
	os.Exit(code)
}
