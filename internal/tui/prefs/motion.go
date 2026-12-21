package prefs

import (
	"context"
	"os/exec"
	"runtime"
	"strings"
	"sync"
	"time"
)

// The operating system's Reduce Motion setting (Claude Code 2.1.353,
// D353-104: "Most animations hold still when the Mac's Reduce Motion
// setting is on; 'Reduce motion' in /config brings them back").
//
// Claude Code reads it on macOS with /usr/bin/defaults (bundle 2.1.353:
// the strings `com.apple.Accessibility`, `ReduceMotionEnabled` and
// `/usr/bin/defaults`, new in that version, side by side in one string
// table): `defaults read com.apple.Accessibility ReduceMotionEnabled`
// prints 1 when System Settings > Accessibility > Display > Reduce
// motion is on. No other system has such a setting read.

// systemMotion is the seam of the tests: the system's name and the
// command that reads the setting.
var systemMotion = struct {
	goos string
	read func(ctx context.Context) (string, error)
}{
	goos: runtime.GOOS,
	read: func(ctx context.Context) (string, error) {
		out, err := exec.CommandContext(ctx, "/usr/bin/defaults", "read", "com.apple.Accessibility", "ReduceMotionEnabled").Output()
		return string(out), err
	},
}

var (
	systemMotionOnce sync.Once
	systemMotionOn   bool
)

// readSystemReducedMotion asks the system (macOS only; false elsewhere,
// when the key is unset, and when the command fails or takes more than
// two seconds).
func readSystemReducedMotion() bool {
	if systemMotion.goos != "darwin" {
		return false
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := systemMotion.read(ctx)
	if err != nil {
		return false
	}
	switch strings.ToLower(strings.TrimSpace(out)) {
	case "1", "true", "yes":
		return true
	}
	return false
}

// SystemReducedMotion reports the system's Reduce Motion setting, read
// once per process.
func SystemReducedMotion() bool {
	systemMotionOnce.Do(func() { systemMotionOn = readSystemReducedMotion() })
	return systemMotionOn
}

// PinSystemReducedMotion fixes what SystemReducedMotion reports, without
// asking the system: tests whose screens must not depend on the
// machine's Reduce Motion setting (a macOS ci runner has it on) call it
// before they run.
func PinSystemReducedMotion(on bool) {
	systemMotionOnce.Do(func() {})
	systemMotionOn = on
}

// ReducedMotionOn is the "Reduce motion" setting in force: the value of
// prefersReducedMotion when it is set (false brings the animations back
// on a Mac whose Reduce Motion is on), else the system's setting.
func (v *Values) ReducedMotionOn() bool {
	if v != nil && v.IsSet(ReducedMotion) {
		return v.Bool(ReducedMotion, false)
	}
	return SystemReducedMotion()
}
