package main

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"sync"
	"testing"

	"github.com/sxh-io/sxh/internal/cli"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/version"
)

// versionGate is the start-up version policy check of a launch
// (PERF-BOOT-02), off the critical path: a running sxh-daemon answers it
// from the settings launch reads anyway (the managed scope of
// requiredMinimumVersion and requiredMaximumVersion, as `sxh-daemon
// updater-settings` reads them), and only without that answer is the
// child process run, started early when no daemon socket exists (the
// daemon is about to be started). Every output of the launch before the
// answer waits for it (refused), so the refusal still comes first,
// before any other message and before any UI, and nothing is started
// after a refusal.
type versionGate struct {
	// check runs the child process (versionPolicy).
	check func() string

	startOnce sync.Once
	done      chan struct{}
	childMsg  string

	mu       sync.Mutex
	decided  bool
	msg      string
	reported bool
	errw     io.Writer
}

// launchGate is the gate of the current launch (nil: no check, as for
// the commands that check before they run).
var launchGate *versionGate

func newVersionGate(check func() string, errw io.Writer) *versionGate {
	return &versionGate{check: check, done: make(chan struct{}), errw: errw}
}

// start runs the child process in the background (once).
func (g *versionGate) start() {
	if g == nil {
		return
	}
	g.startOnce.Do(func() {
		go func() {
			defer close(g.done)
			g.childMsg = g.check()
		}()
	})
}

// fromDaemon takes the answer from the settings a daemon returned, when
// it knows both keys; it reports whether it did.
func (g *versionGate) fromDaemon(pv *prefs.Values) bool {
	if g == nil {
		return false
	}
	msg, ok := policyFromSettings(pv)
	if !ok {
		return false
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	if !g.decided {
		g.decided, g.msg = true, msg
	}
	return true
}

// refused waits for the answer (running the child when no daemon
// answered), prints the refusal once, and reports it.
func (g *versionGate) refused() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	if !g.decided {
		g.mu.Unlock()
		g.start()
		<-g.done
		g.mu.Lock()
		if !g.decided {
			g.decided, g.msg = true, g.childMsg
		}
	}
	defer g.mu.Unlock()
	if g.msg != "" && !g.reported {
		g.reported = true
		fmt.Fprintln(g.errw, g.msg)
	}
	return g.msg != ""
}

// refusedEarly reports a refusal already known (printing it), without
// waiting for an answer.
func (g *versionGate) refusedEarly() bool {
	if g == nil {
		return false
	}
	g.mu.Lock()
	decided := g.decided
	g.mu.Unlock()
	return decided && g.refused()
}

// gatedWriter is stderr behind the gate: the first write waits for the
// answer; after a refusal nothing more is written.
type gatedWriter struct {
	g *versionGate
	w io.Writer
}

func (w gatedWriter) Write(p []byte) (int, error) {
	if w.g.refused() {
		return len(p), nil
	}
	return w.w.Write(p)
}

// launchStderr is stderr for the launch steps before the gate's answer.
func launchStderr() io.Writer {
	if launchGate == nil {
		return os.Stderr
	}
	return gatedWriter{g: launchGate, w: os.Stderr}
}

var (
	requiredMinPref = prefs.U("requiredMinimumVersion")
	requiredMaxPref = prefs.U("requiredMaximumVersion")
)

// policyFromSettings is the refusal the daemon's settings give: ok is
// false when they do not know the keys (a daemon too old, or no settings
// module). Off under go test, as versionPolicy: the daemon would read the
// machine's policy.
var policyFromSettings = func(pv *prefs.Values) (string, bool) {
	if testing.Testing() {
		return "", false
	}
	return versionPolicyOf(pv, version.String())
}

// versionPolicyOf is the refusal for current from the managed scope of
// the settings (cli.VersionPolicy, as `sxh-daemon updater-settings`
// reads the two keys: strings from the managed scope only).
func versionPolicyOf(pv *prefs.Values, current string) (string, bool) {
	if pv == nil || !pv.Loaded || !pv.Known(requiredMinPref) || !pv.Known(requiredMaxPref) {
		return "", false
	}
	managed := func(p prefs.Pref) string {
		raw, ok := pv.In(p, "managed")
		if !ok {
			return ""
		}
		var s string
		if json.Unmarshal(raw, &s) != nil {
			return ""
		}
		return s
	}
	u := &cli.UpdaterSettings{RequiredMinimumVersion: managed(requiredMinPref), RequiredMaximumVersion: managed(requiredMaxPref)}
	return cli.VersionPolicy(current, u), true
}
