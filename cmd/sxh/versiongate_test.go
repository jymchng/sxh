package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// settingsValues is the preferences a daemon's settings.get gives, with
// the two policy keys set in the given scopes (nil: the daemon does not
// know them).
func settingsValues(t *testing.T, byScope map[string]map[string]string) *prefs.Values {
	t.Helper()
	f := daemonlink.NewFake()
	f.CallFn = func(method string, _, result any) error {
		var entries []map[string]any
		for key, scopes := range byScope {
			bs := map[string]any{}
			for sc, v := range scopes {
				bs[sc] = v
			}
			entries = append(entries, map[string]any{"key": key, "set": len(scopes) > 0, "by_scope": bs})
		}
		b, _ := json.Marshal(map[string]any{"settings": entries})
		return json.Unmarshal(b, result)
	}
	pv, err := (&prefs.Store{Link: f}).Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	return pv
}

// PERF-BOOT-02: a running daemon answers the version policy from its
// settings: the managed scope only, as `sxh-daemon updater-settings`.
func TestVersionPolicyFromDaemonSettings(t *testing.T) {
	for _, c := range []struct {
		name    string
		scopes  map[string]map[string]string
		ok      bool
		refused string
	}{
		{"unset", map[string]map[string]string{"requiredMinimumVersion": {}, "requiredMaximumVersion": {}}, true, ""},
		{"min managed", map[string]map[string]string{"requiredMinimumVersion": {"managed": "2.0.0"}, "requiredMaximumVersion": {}}, true, "older than the minimum version required by your organization (2.0.0)"},
		{"max managed", map[string]map[string]string{"requiredMinimumVersion": {}, "requiredMaximumVersion": {"managed": "0.9.0"}}, true, "newer than the maximum version allowed by your organization (0.9.0)"},
		{"user scope ignored", map[string]map[string]string{"requiredMinimumVersion": {"user": "2.0.0"}, "requiredMaximumVersion": {}}, true, ""},
		{"old daemon", map[string]map[string]string{"model": {}}, false, ""},
	} {
		msg, ok := versionPolicyOf(settingsValues(t, c.scopes), "1.0.0")
		if ok != c.ok || (c.refused == "") != (msg == "") || !strings.Contains(msg, c.refused) {
			t.Errorf("%s: %q %v", c.name, msg, ok)
		}
	}
	if _, ok := versionPolicyOf(nil, "1.0.0"); ok {
		t.Error("no settings answered")
	}
}

// PERF-BOOT-02: the gate runs the child only when no daemon answered,
// prints the refusal once, before anything written through it, and
// swallows what comes after.
func TestVersionGate(t *testing.T) {
	var runs atomic.Int32
	refuse := func() string {
		runs.Add(1)
		return "sxh 1.0.0 is older than the minimum version required by your organization (2.0.0)."
	}
	var errw bytes.Buffer
	g := newVersionGate(refuse, &errw)
	w := gatedWriter{g: g, w: &errw}
	fmt.Fprintln(w, "Starting sxh-daemon…")
	if !g.refused() || !g.refusedEarly() {
		t.Fatal("not refused")
	}
	if runs.Load() != 1 || strings.Count(errw.String(), "older than") != 1 || strings.Contains(errw.String(), "Starting") {
		t.Fatalf("runs %d stderr %q", runs.Load(), errw.String())
	}

	// The daemon answered: no child, no refusal.
	runs.Store(0)
	errw.Reset()
	g = newVersionGate(refuse, &errw)
	if g.refusedEarly() {
		t.Fatal("refused before any answer")
	}
	if !g.fromDaemon(settingsValues(t, map[string]map[string]string{"requiredMinimumVersion": {}, "requiredMaximumVersion": {}})) {
		// Under go test policyFromSettings is off; answer as it would.
		g.mu.Lock()
		g.decided = true
		g.mu.Unlock()
	}
	fmt.Fprintln(gatedWriter{g: g, w: &errw}, "hello")
	if g.refused() || runs.Load() != 0 || errw.String() != "hello\n" {
		t.Fatalf("runs %d stderr %q", runs.Load(), errw.String())
	}

	// A nil gate (commands that checked before they ran) refuses nothing.
	var none *versionGate
	if none.refused() || none.refusedEarly() || none.fromDaemon(nil) {
		t.Fatal("nil gate")
	}
}

// PERF-BOOT-02: under go test the daemon's answer is off, as the child
// is (they would read the machine's policy).
func TestPolicyFromSettingsOffUnderTest(t *testing.T) {
	if _, ok := policyFromSettings(settingsValues(t, map[string]map[string]string{"requiredMinimumVersion": {"managed": "99.0.0"}, "requiredMaximumVersion": {}})); ok {
		t.Fatal("answered under go test")
	}
}
