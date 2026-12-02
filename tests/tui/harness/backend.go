package harness

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/creack/pty"
)

// Backend names.
const (
	BackendPTY  = "pty"
	BackendTmux = "tmux"
)

// Environment variables that steer the harness.
const (
	// EnvTmux=1 selects the tmux backend. Without tmux >= 3.0 the tests
	// skip (they never fail or hang).
	EnvTmux = "SXH_E2E_TMUX"
	// EnvRequireTmux=1 selects the tmux backend and makes a missing or
	// too old tmux a hard failure (for CI jobs where tmux is installed).
	EnvRequireTmux = "SXH_E2E_REQUIRE_TMUX"
	// EnvE2E=0 skips every terminal-driven test.
	EnvE2E = "SXH_TUI_E2E"
	// EnvTimeoutScale multiplies every wait (loaded CI machines use 3).
	EnvTimeoutScale = "SXH_TEST_TIMEOUT_SCALE"
	// EnvArtifacts overrides the artifact directory
	// (default tests/tui/artifacts).
	EnvArtifacts = "SXH_E2E_ARTIFACTS"
)

// MinTmuxMajor is the oldest supported tmux major version.
const MinTmuxMajor = 3

const (
	tmuxMissingMsg = "tmux not found in PATH; run `make tui-e2e` (pty backend) or install tmux >= 3.0"
	ptyMissingMsg  = "no pseudo terminal available (/dev/ptmx); terminal-driven tests need a PTY"
)

// Probe holds the environment lookups backend selection depends on, so
// tests can simulate machines without tmux or without PTYs.
type Probe struct {
	Getenv func(string) string
	// LookPath finds an executable (exec.LookPath).
	LookPath func(string) (string, error)
	// TmuxVersion returns the output of `<path> -V`.
	TmuxVersion func(path string) (string, error)
	// OpenPTY reports whether a pseudo terminal can be opened.
	OpenPTY func() error
	GOOS    string
	Short   bool
}

// SystemProbe probes the real machine.
func SystemProbe() Probe {
	return Probe{
		Getenv:   os.Getenv,
		LookPath: exec.LookPath,
		TmuxVersion: func(path string) (string, error) {
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			out, err := exec.CommandContext(ctx, path, "-V").Output()
			return string(out), err
		},
		OpenPTY: func() error {
			p, t, err := pty.Open()
			if err != nil {
				return err
			}
			_ = p.Close()
			_ = t.Close()
			return nil
		},
		GOOS:  runtime.GOOS,
		Short: testing.Short(),
	}
}

// Selection is the outcome of backend selection: a usable backend, a
// reason to skip, or a reason to fail.
type Selection struct {
	Backend  string // BackendPTY or BackendTmux (what was asked for)
	TmuxPath string // set when Backend is tmux and it is usable
	Skip     string // non-empty: skip the test with this message
	Fail     string // non-empty: fail the test with this message
}

// OK reports whether the backend can be used.
func (s Selection) OK() bool { return s.Skip == "" && s.Fail == "" }

func truthy(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "1", "true", "yes", "on":
		return true
	}
	return false
}

// WantTmux reports whether the environment asks for the tmux backend.
func (p Probe) WantTmux() bool {
	return truthy(p.Getenv(EnvTmux)) || truthy(p.Getenv(EnvRequireTmux))
}

// Select picks the backend the environment asks for (see SelectBackend).
func (p Probe) Select() Selection {
	if p.WantTmux() {
		return p.SelectBackend(BackendTmux)
	}
	return p.SelectBackend(BackendPTY)
}

// SelectBackend decides whether the named backend can run here.
//
//   - -short, SXH_TUI_E2E=0 and unsupported platforms skip.
//   - No PTY: skip (both backends need one).
//   - pty: usable whenever a PTY can be opened; tmux is never needed.
//   - tmux: needs tmux >= 3.0 in PATH. Missing or too old skips with an
//     actionable message, or fails when SXH_E2E_REQUIRE_TMUX=1.
func (p Probe) SelectBackend(backend string) Selection {
	sel := Selection{Backend: backend}
	switch {
	case p.Short:
		sel.Skip = "terminal-driven test skipped in -short mode"
		return sel
	case p.Getenv(EnvE2E) == "0":
		sel.Skip = "terminal-driven tests disabled (" + EnvE2E + "=0)"
		return sel
	case p.GOOS != "linux" && p.GOOS != "darwin":
		sel.Skip = "terminal-driven tests run on linux and darwin only (GOOS=" + p.GOOS + ")"
		return sel
	}
	if backend == BackendTmux {
		// Checked before the PTY so the message names the real problem.
		path, problem := p.findTmux()
		if problem != "" {
			if truthy(p.Getenv(EnvRequireTmux)) {
				sel.Fail = problem + " (" + EnvRequireTmux + "=1 makes this an error)"
			} else {
				sel.Skip = problem
			}
			return sel
		}
		sel.TmuxPath = path
	}
	if err := p.OpenPTY(); err != nil {
		sel.Skip = fmt.Sprintf("%s: %v", ptyMissingMsg, err)
		return sel
	}
	return sel
}

// findTmux returns the tmux path, or a description of why tmux cannot
// be used.
func (p Probe) findTmux() (path, problem string) {
	path, err := p.LookPath("tmux")
	if err != nil || path == "" {
		return "", tmuxMissingMsg
	}
	out, err := p.TmuxVersion(path)
	if err != nil {
		return "", fmt.Sprintf("tmux at %s does not run (`tmux -V`: %v); run `make tui-e2e` (pty backend) or install tmux >= 3.0", path, err)
	}
	major, minor, ok := ParseTmuxVersion(out)
	if !ok {
		return "", fmt.Sprintf("cannot parse tmux version %q; run `make tui-e2e` (pty backend) or install tmux >= 3.0", strings.TrimSpace(out))
	}
	if major < MinTmuxMajor {
		return "", fmt.Sprintf("tmux %d.%d at %s is too old; run `make tui-e2e` (pty backend) or install tmux >= 3.0", major, minor, path)
	}
	return path, ""
}

var tmuxVersionRe = regexp.MustCompile(`(\d+)\.(\d+)`)

// ParseTmuxVersion parses `tmux -V` output: "tmux 3.6", "tmux 3.3a",
// "tmux next-3.4", "tmux openbsd-7.4". Development builds without a
// number ("tmux master") count as new enough.
func ParseTmuxVersion(out string) (major, minor int, ok bool) {
	s := strings.TrimSpace(out)
	if !strings.HasPrefix(s, "tmux") {
		return 0, 0, false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(s, "tmux"))
	if rest == "master" {
		return 99, 0, true
	}
	if strings.HasPrefix(rest, "openbsd-") { // OpenBSD base tmux tracks upstream
		return 99, 0, true
	}
	m := tmuxVersionRe.FindStringSubmatch(rest)
	if m == nil {
		return 0, 0, false
	}
	major, _ = strconv.Atoi(m[1])
	minor, _ = strconv.Atoi(m[2])
	return major, minor, true
}

// Apply skips or fails t according to the selection and reports whether
// the backend is usable.
func (s Selection) Apply(t testing.TB) bool {
	t.Helper()
	switch {
	case s.Fail != "":
		t.Fatalf("%s backend unavailable: %s", s.Backend, s.Fail)
	case s.Skip != "":
		t.Skip(s.Skip)
	}
	return true
}

// New returns an unstarted terminal for a usable selection.
func (s Selection) New() Terminal {
	if s.Backend == BackendTmux {
		return NewTmux(s.TmuxPath)
	}
	return NewPTY()
}

// Scale multiplies a duration by SXH_TEST_TIMEOUT_SCALE (default 1).
func Scale(d time.Duration) time.Duration {
	if v := os.Getenv(EnvTimeoutScale); v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
			return time.Duration(float64(d) * f)
		}
	}
	return d
}

// DefaultTimeout is the default wait for one condition.
func DefaultTimeout() time.Duration { return Scale(10 * time.Second) }

// shortTempDir creates a private directory with a short path. Unix
// socket paths are limited to about 104-108 bytes, and t.TempDir()
// embeds the (long) test name.
func shortTempDir(prefix string) (string, error) {
	base := os.TempDir()
	if len(base) > 40 {
		base = "/tmp"
	}
	dir, err := os.MkdirTemp(base, prefix)
	if err != nil {
		return "", fmt.Errorf("harness: temp dir: %w", err)
	}
	return dir, nil
}

// ShortTempDir creates a private directory with a short path (for Unix
// sockets) that is removed when the test ends.
func ShortTempDir(t testing.TB, prefix string) string {
	t.Helper()
	dir, err := shortTempDir(prefix)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	return dir
}

// Require skips the test unless the backend the environment selects is
// usable here (and fails it when SXH_E2E_REQUIRE_TMUX=1 demands a tmux
// that is missing). Call it first in a scenario, before anything
// expensive is started.
func Require(tb testing.TB) {
	tb.Helper()
	SystemProbe().Select().Apply(tb)
}

// SelectedBackend returns the backend the environment selects.
func SelectedBackend() string { return SystemProbe().Select().Backend }
