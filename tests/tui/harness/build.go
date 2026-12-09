package harness

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

// Environment variables for the binaries under test.
const (
	// EnvTUIBin and EnvDaemonBin point at prebuilt binaries; unset, the
	// harness builds them once per test run.
	EnvTUIBin    = "SXH_TUI_BIN"
	EnvDaemonBin = "SXHD_BIN"
	// EnvCover=1 builds the binaries with -cover; they write coverage
	// data to EnvCoverDir (default tests/tui/artifacts/coverage/data).
	EnvCover    = "SXH_E2E_COVER"
	EnvCoverDir = "SXH_E2E_COVERDIR"
	// EnvRace=1 builds the binaries with -race.
	EnvRace = "SXH_E2E_RACE"
)

// Main packages the harness knows how to build.
const (
	PkgTUI    = "./cmd/sxh"
	PkgDaemon = "./cmd/sxh-daemon"
	PkgDemo   = "./tests/tui/harness/demotui"
)

type built struct {
	path string
	skip string // why the binary is unavailable (not an error)
	err  error
}

var builds = struct {
	mu   sync.Mutex
	dir  string
	done map[string]built
}{done: map[string]built{}}

// Main is the TestMain body for packages of terminal-driven tests: it
// builds the named main packages once (unless the run is going to skip
// anyway), runs the tests and removes the build directory.
//
//	func TestMain(m *testing.M) { os.Exit(harness.Main(m, harness.PkgTUI, harness.PkgDaemon)) }
func Main(m *testing.M, pkgs ...string) int {
	if !flag.Parsed() {
		flag.Parse()
	}
	defer cleanupBuilds()
	if SystemProbe().Select().OK() {
		for _, pkg := range pkgs {
			if b := build(pkg); b.err != nil {
				fmt.Fprintf(os.Stderr, "harness: %v\n", b.err)
				return 1
			}
		}
	}
	return m.Run()
}

func cleanupBuilds() {
	builds.mu.Lock()
	defer builds.mu.Unlock()
	if builds.dir != "" {
		_ = os.RemoveAll(builds.dir)
		builds.dir = ""
	}
}

func binEnv(pkg string) string {
	switch pkg {
	case PkgTUI:
		return EnvTUIBin
	case PkgDaemon:
		return EnvDaemonBin
	}
	return ""
}

// build returns the binary for a main package: the one named by its
// environment variable, or one built now (once per process).
func build(pkg string) built {
	builds.mu.Lock()
	defer builds.mu.Unlock()
	if b, ok := builds.done[pkg]; ok {
		return b
	}
	b := buildLocked(pkg)
	builds.done[pkg] = b
	return b
}

func buildLocked(pkg string) built {
	if env := binEnv(pkg); env != "" {
		if p := os.Getenv(env); p != "" {
			abs, err := filepath.Abs(p)
			if err != nil {
				return built{err: fmt.Errorf("%s=%s: %w", env, p, err)}
			}
			if st, err := os.Stat(abs); err != nil || st.IsDir() {
				return built{err: fmt.Errorf("%s=%s: not an executable file", env, p)}
			}
			return built{path: abs}
		}
	}
	root, err := RepoRoot()
	if err != nil {
		return built{err: err}
	}
	if _, err := os.Stat(filepath.Join(root, filepath.FromSlash(pkg))); err != nil {
		msg := fmt.Sprintf("%s does not exist in this checkout", strings.TrimPrefix(pkg, "./"))
		if env := binEnv(pkg); env != "" {
			msg += fmt.Sprintf("; set %s to a prebuilt binary to run these tests", env)
		}
		return built{skip: msg}
	}
	if builds.dir == "" {
		if builds.dir, err = os.MkdirTemp("", "sxh-e2e-bin-"); err != nil {
			return built{err: err}
		}
	}
	out := filepath.Join(builds.dir, filepath.Base(pkg))
	args := []string{"build"}
	if truthy(os.Getenv(EnvRace)) {
		args = append(args, "-race")
	}
	if truthy(os.Getenv(EnvCover)) {
		args = append(args, "-cover", "-coverpkg=./internal/...,./pkg/...,./cmd/...")
	}
	args = append(args, "-o", out, pkg)
	cmd := exec.Command("go", args...)
	cmd.Dir = root
	if msg, err := cmd.CombinedOutput(); err != nil {
		return built{err: fmt.Errorf("go %s: %w\n%s", strings.Join(args, " "), err, msg)}
	}
	return built{path: out}
}

// Binary returns the path of the binary for a main package, building it
// on first use. The test is skipped when the package does not exist in
// this checkout (and no prebuilt binary is named), and fails when the
// build fails.
func Binary(tb testing.TB, pkg string) string {
	tb.Helper()
	b := build(pkg)
	switch {
	case b.err != nil:
		tb.Fatalf("harness: %v", b.err)
	case b.skip != "":
		tb.Skip(b.skip)
	}
	return b.path
}

// TUIBinary returns the sxh binary ($SXH_TUI_BIN or built once).
func TUIBinary(tb testing.TB) string { tb.Helper(); return Binary(tb, PkgTUI) }

// DaemonBinary returns the sxh-daemon binary ($SXHD_BIN or built once).
func DaemonBinary(tb testing.TB) string { tb.Helper(); return Binary(tb, PkgDaemon) }

// CoverDir returns the directory instrumented binaries write coverage
// data to, or "" when coverage is off. SXH_E2E_COVERDIR names it;
// SXH_E2E_COVER=1 alone uses tests/tui/artifacts/coverage/data.
func CoverDir() string {
	dir := os.Getenv(EnvCoverDir)
	if dir == "" && truthy(os.Getenv(EnvCover)) {
		if root, err := RepoRoot(); err == nil {
			dir = filepath.Join(root, "tests", "tui", "artifacts", "coverage", "data")
		}
	}
	if dir == "" {
		return ""
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs
	}
	_ = os.MkdirAll(dir, 0o755)
	return dir
}

// MergeEnv overlays "K=V" entries: later values replace earlier ones,
// and "K=" with an empty value removes K. The result is sorted.
func MergeEnv(layers ...[]string) []string {
	m := map[string]string{}
	for _, layer := range layers {
		for _, kv := range layer {
			k, v, ok := strings.Cut(kv, "=")
			if !ok {
				continue
			}
			if v == "" {
				delete(m, k)
				continue
			}
			m[k] = v
		}
	}
	out := make([]string, 0, len(m))
	for k, v := range m {
		out = append(out, k+"="+v)
	}
	sort.Strings(out)
	return out
}

// baseEnv is what every child process gets: a search path, a UTF-8
// locale and a private home. Nothing else leaks from the developer's
// environment (no SXH_*, CLAUDE*, ANTHROPIC*, OPENAI* variables, no
// TMUX, no user configuration).
func baseEnv(home string) []string {
	path := os.Getenv("PATH")
	if path == "" {
		path = "/usr/local/bin:/usr/bin:/bin"
	}
	env := []string{
		"PATH=" + path,
		"LANG=C.UTF-8",
		"LC_ALL=C.UTF-8",
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"TMPDIR=" + os.TempDir(),
		// The daemon's socket goes under the private home, not in the
		// shared per-user directory of the temp dir.
		"XDG_RUNTIME_DIR=" + filepath.Join(home, ".run"),
	}
	if dir := CoverDir(); dir != "" {
		env = append(env, "GOCOVERDIR="+dir)
	}
	return env
}

// HermeticEnv returns the complete environment for a program run in a
// Terminal: baseEnv plus a pinned terminal type, overlaid with extra
// ("K=V"; "K=" removes K). home is the private home directory (use
// t.TempDir()). Program settings such as sxh's animation switch go
// into files under home (the scenarios write ~/.sxh/settings.json).
//
// COLORTERM and NO_COLOR are unset, so the colour profile follows TERM.
func HermeticEnv(home string, extra ...string) []string {
	markOnboarded(home)
	return MergeEnv(baseEnv(home), []string{"TERM=xterm-256color"}, extra)
}

// markOnboarded writes <home>/.sxh.json saying the first-run steps are
// done, unless the file exists: a scenario starts at the prompt, not at
// the first-run theme chooser (LAUNCH-16). A scenario of the first run
// writes its own file before it builds the environment.
func markOnboarded(home string) {
	if home == "" {
		return
	}
	p := filepath.Join(home, ".sxh.json")
	if _, err := os.Stat(p); err == nil {
		return
	}
	if os.MkdirAll(home, 0o700) == nil {
		_ = os.WriteFile(p, []byte(`{"hasCompletedOnboarding":true}`+"\n"), 0o600)
	}
}
