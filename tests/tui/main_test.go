// Package tui holds the terminal-driven end-to-end scenarios for
// sxh: the real sxh binary in a real terminal (pty+vt by
// default, tmux with SXH_E2E_TMUX=1) against a real sxh-daemon subprocess with
// the scripted fake provider. See docs/testing-tui.md.
//
// Scenarios match on stable semantic text (design §2), never on exact
// layout. Everything this package assumes about the TUI's command line,
// environment and wording is collected in contract_test.go.
package tui

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
	"github.com/sxh-io/sxh/tests/tui/harness"
)

func TestMain(m *testing.M) {
	os.Exit(harness.Main(m, harness.PkgTUI, harness.PkgDaemon))
}

// scenarioScript is the fake-provider script every scenario runs on:
// rules keyed on prompts that start with "e2e ".
const scenarioScript = "testdata/scripts/scenarios.json"

// size is a terminal size a scenario runs at.
type size struct{ cols, rows int }

func (s size) String() string { return fmt.Sprintf("%dx%d", s.cols, s.rows) }

var (
	normal  = size{120, 40}
	classic = size{80, 24}
	small   = size{60, 20}
	tiny    = size{40, 12} // the minimum supported size (design §6.6)

	allSizes = []size{normal, classic, small, tiny}
)

// atSizes runs fn as one parallel subtest per size.
func atSizes(t *testing.T, sizes []size, fn func(t *testing.T, sz size)) {
	t.Helper()
	for _, sz := range sizes {
		t.Run(sz.String(), func(t *testing.T) {
			t.Parallel()
			fn(t, sz)
		})
	}
}

// fixture is one scenario's world: a private sxh-daemon, a workspace directory
// and a home directory for the TUI.
type fixture struct {
	t         *testing.T
	d         *harness.Daemon
	workspace string
	home      string
	// readyN numbers the readiness probes (see connected).
	readyN int
	// env is added to the environment of every TUI opened ("K=V").
	env []string
}

// newFixture checks the preconditions in order of cost (backend usable,
// sxh binary present) and then starts a daemon on the scenario
// script. Without options Bash asks for approval, as in the
// daemon's default configuration.
func newFixture(t *testing.T, o ...harness.DaemonOptions) *fixture {
	t.Helper()
	harness.Require(t)
	harness.TUIBinary(t)
	opts := harness.DaemonOptions{Rules: []harness.Rule{harness.Ask("Bash")}}
	if len(o) > 0 {
		opts = o[0]
	}
	if opts.Provider.IsZero() {
		if !harness.FakeScriptsSupported() {
			t.Skip("this checkout's fake provider has no JSON scripts yet (Phase 0 not merged)")
		}
		opts.Provider = harness.FakeScript(scenarioScript)
	}
	f := &fixture{t: t, workspace: t.TempDir(), home: t.TempDir()}
	f.d = harness.StartDaemon(t, opts)
	return f
}

// open starts sxh in a terminal of the given size.
func (f *fixture) open(sz size, args ...string) *harness.Term {
	f.t.Helper()
	return f.openLabelled("", sz, args...)
}

// openLabelled is open for scenarios with several TUIs.
func (f *fixture) openLabelled(label string, sz size, args ...string) *harness.Term {
	f.t.Helper()
	home := f.home
	if label != "" {
		home = filepath.Join(f.home, label)
		if err := os.MkdirAll(home, 0o700); err != nil {
			f.t.Fatal(err)
		}
	}
	writeTUIConfig(f.t, home)
	term := harness.Open(f.t, harness.Options{
		Command: harness.Command{
			Path: harness.TUIBinary(f.t),
			Args: tuiArgs(f.d, args...),
			Env:  append(tuiEnv(f.d, home), f.env...),
			Dir:  f.workspace,
		},
		Cols: sz.cols, Rows: sz.rows, Label: label,
	})
	return term
}

// start opens the TUI and waits until it is idle and ready for input.
func (f *fixture) start(sz size, args ...string) *harness.Term {
	f.t.Helper()
	term := f.open(sz, args...)
	f.ready(term)
	return term
}

// ready waits until a TUI just opened is ready for input: its first full
// frame (keys sent earlier would reach the terminal before raw mode is
// set, and Ctrl+C would be a SIGINT) and its event subscription.
func (f *fixture) ready(term *harness.Term) {
	f.t.Helper()
	waitReady(term)
	f.connected(term)
}

// waitReady waits for the first full frame in raw mode on the alternate
// screen. A session that starts in a permission mode other than the
// manual one shows the mode where the shortcuts hint would be (a bare
// install starts in the auto mode, PERM-23).
func waitReady(term *harness.Term) {
	term.WaitFor(harness.All(promptGlyph, harness.Any(hintShortcuts, anyModeOn)))
	term.WaitModes("raw mode on the alternate screen", func(m harness.Modes) bool { return m.AltScreen && !m.Cooked })
}

// connected waits until the TUI's event stream is live. The screen does
// not show the connection state, and a prompt sent before the TUI has
// seen its subscription succeed is parked in its local queue and never
// sent (docs/testing-tui.md, "Known defects avoided by the harness").
// So the harness changes something the TUI can only learn from a live
// event and waits for the screen to follow: it sets the session's
// permission_mode to "acceptEdits" (the footer shows "accept edits on")
// and back to "" (the segment goes away), both through
// session.configure. The default mode shows no segment (Claude Code
// parity), so it cannot serve as the probe. No turn runs meanwhile, and
// the TUI ends up as it started.
func (f *fixture) connected(term *harness.Term) {
	f.t.Helper()
	id := f.sessionID()
	c := f.d.Dial("e2e-readiness")
	ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
	defer cancel()
	if _, err := c.SessionAttach(ctx, id, "controller"); err != nil {
		f.d.DumpGoroutines("session.attach (readiness probe): " + err.Error())
		f.t.Fatalf("session.attach (readiness probe): %v", err)
	}
	set := func(mode string) {
		if err := c.Do(ctx, "session.configure", map[string]any{"session_id": id, "permission_mode": mode}, nil); err != nil {
			f.d.DumpGoroutines("session.configure (readiness probe): " + err.Error())
			f.t.Fatalf("session.configure permission_mode=%q (readiness probe): %v", mode, err)
		}
	}
	set("acceptEdits")
	term.WaitFor(modeAcceptEdits)
	set("")
	term.WaitGone(modeAcceptEdits)
	// The probe leaves before the scenario goes on: the daemon learns of
	// a closed connection a little later, and until then the session
	// had a second client (an agents view opened at once drew `● 1` on
	// its row and offered no `and end it`: TestHubCurrentSessionAndGeneratedTitle
	// failed so on a busy machine).
	if err := c.Detach(ctx, id); err != nil {
		f.t.Fatalf("session.detach (readiness probe): %v", err)
	}
	_ = c.Close()
}

// exit quits a TUI with Ctrl+C twice and returns its exit code.
func (f *fixture) exit(term *harness.Term) int {
	f.t.Helper()
	return exitTwice(term)
}

// submit types a prompt, waits until the composer shows it, and sends
// it.
func submit(term *harness.Term, prompt string) {
	term.Type(prompt)
	term.WaitFlat(prompt)
	term.Send(harness.KeyEnter)
}

// waitIdle waits until no turn is running. On a narrow screen a
// permission mode indicator takes the place of "? for shortcuts", and
// with background tasks running "↓ to manage" does.
func waitIdle(term *harness.Term) harness.Screen {
	return term.WaitFor(harness.All(harness.Any(hintShortcuts, hintTasks, anyModeOn), harness.Not(hintInterrupt)))
}

// ---- daemon-side assertions through the SDK ----

func (f *fixture) do(method string, params any) map[string]any {
	f.t.Helper()
	out, err := f.d.Do(method, params)
	if err != nil {
		f.t.Fatalf("%s: %v", method, err)
	}
	return out
}

func list(v any) []map[string]any {
	arr, _ := v.([]any)
	out := make([]map[string]any, 0, len(arr))
	for _, e := range arr {
		if m, ok := e.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// eventually polls fn until it returns true.
func eventually(t *testing.T, what string, fn func() bool) {
	t.Helper()
	deadline := time.Now().Add(harness.DefaultTimeout())
	for !fn() {
		if time.Now().After(deadline) {
			t.Fatalf("timeout waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// sessions returns the daemon's sessions.
func (f *fixture) sessions() []map[string]any {
	f.t.Helper()
	return list(f.do("session.list", map[string]any{})["sessions"])
}

// sessionID waits for the single session the TUI created and returns
// its id.
func (f *fixture) sessionID() string {
	f.t.Helper()
	var id string
	eventually(f.t, "the TUI's session to exist in the daemon", func() bool {
		ss := f.sessions()
		if len(ss) == 0 {
			return false
		}
		if len(ss) > 1 {
			f.t.Fatalf("expected one session, the daemon has %d", len(ss))
		}
		id, _ = ss[0]["id"].(string)
		return id != ""
	})
	return id
}

// approvals returns the session's approvals in the given state ("" for
// all).
func (f *fixture) approvals(sessionID, state string) []map[string]any {
	f.t.Helper()
	return list(f.do("permission.list", map[string]any{"session_id": sessionID, "state": state})["approvals"])
}

// pendingApproval waits for one pending approval and returns its id.
func (f *fixture) pendingApproval(sessionID string) string {
	f.t.Helper()
	var id string
	eventually(f.t, "a pending approval", func() bool {
		if as := f.approvals(sessionID, "PENDING"); len(as) > 0 {
			id, _ = as[0]["id"].(string)
		}
		return id != ""
	})
	return id
}

// waitApprovalState waits until the session has an approval in state.
func (f *fixture) waitApprovalState(sessionID, state string) {
	f.t.Helper()
	eventually(f.t, "an approval in state "+state, func() bool {
		return len(f.approvals(sessionID, state)) > 0
	})
}

// turnStatuses returns the statuses of the session's turns, oldest
// first as the daemon lists them.
func (f *fixture) turnStatuses(sessionID string) []string {
	f.t.Helper()
	var out []string
	for _, tr := range list(f.do("turn.list", map[string]any{"session_id": sessionID})["turns"]) {
		s, _ := tr["status"].(string)
		out = append(out, strings.ToUpper(s))
	}
	return out
}

// turnActive reports that a turn of the session has not ended.
func (f *fixture) turnActive(sessionID string) bool {
	for _, st := range f.turnStatuses(sessionID) {
		switch st {
		case "COMPLETED", "FAILED", "CANCELLED", "INTERRUPTED":
		default:
			return true
		}
	}
	return false
}

// waitTurnsSettled waits until the daemon reports no active turn for the
// session. Use it where the footer cannot show the idle hint (at narrow
// widths a permission mode indicator takes the hint's place).
func (f *fixture) waitTurnsSettled(sessionID string) {
	f.t.Helper()
	deadline := time.Now().Add(harness.DefaultTimeout())
	for {
		active := false
		for _, st := range f.turnStatuses(sessionID) {
			switch st {
			case "COMPLETED", "FAILED", "CANCELLED", "INTERRUPTED":
			default:
				active = true
			}
		}
		if !active {
			return
		}
		if time.Now().After(deadline) {
			f.t.Fatalf("turns still active: %v", f.turnStatuses(sessionID))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// history returns the session's conversation as raw JSON text.
func history(t *testing.T, c *client.Client, sessionID string) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), harness.DefaultTimeout())
	defer cancel()
	var out json.RawMessage
	if err := c.Do(ctx, "conversation.history", map[string]any{"session_id": sessionID}, &out); err != nil {
		t.Fatalf("conversation.history: %v", err)
	}
	return string(out)
}
