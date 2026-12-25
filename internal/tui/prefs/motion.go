package prefs

import (
	"context"
	"os"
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
// macOS: `defaults read com.apple.Accessibility ReduceMotionEnabled`
// prints 1 when System Settings > Accessibility > Display > Reduce
// motion is on (bundle 2.1.353: those strings beside
// `/usr/bin/defaults`).
//
// Linux: GNOME's settings through /usr/bin/gsettings (Claude Code
// 2.1.354, D354-137, measured with a fake gsettings). The newer key
// `org.gnome.desktop.a11y.interface reduced-motion` decides alone when it
// can be read ('reduce' holds the animations still); where GNOME has no
// such key, `org.gnome.desktop.interface enable-animations` false does.
// The desktop in use is not looked at.

// systemMotion is the seam of the tests: the system's name and the
// command that reads a setting.
var systemMotion = struct {
	goos string
	read func(ctx context.Context, argv ...string) (string, error)
}{
	goos: runtime.GOOS,
	read: func(ctx context.Context, argv ...string) (string, error) {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		if argv[0] == gsettings {
			// As Claude Code: only the home folder, and no session bus,
			// which reading does not need and could wait for.
			cmd.Env = []string{"HOME=" + os.Getenv("HOME"), "DBUS_SESSION_BUS_ADDRESS=unix:path=/dev/null"}
			cmd.Dir = "/"
		}
		cmd.WaitDelay = time.Second
		out, err := cmd.Output()
		return string(out), err
	},
}

const gsettings = "/usr/bin/gsettings"

var (
	systemMotionOnce sync.Once
	systemMotionOn   bool
)

// readSystemReducedMotion asks the system. It is false on a system with
// no such setting, when the key is unset, and when the commands fail or
// take more than two seconds.
func readSystemReducedMotion() bool {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	read := func(argv ...string) (string, bool) {
		out, err := systemMotion.read(ctx, argv...)
		return strings.ToLower(strings.Trim(strings.TrimSpace(out), "'")), err == nil
	}
	switch systemMotion.goos {
	case "darwin":
		out, ok := read("/usr/bin/defaults", "read", "com.apple.Accessibility", "ReduceMotionEnabled")
		return ok && (out == "1" || out == "true" || out == "yes")
	case "linux":
		if out, ok := read(gsettings, "get", "org.gnome.desktop.a11y.interface", "reduced-motion"); ok {
			return out == "reduce"
		}
		out, ok := read(gsettings, "get", "org.gnome.desktop.interface", "enable-animations")
		return ok && out == "false"
	}
	return false
}

// SystemReducedMotion reports the system's Reduce Motion setting, read
// once per process.
func SystemReducedMotion() bool {
	systemMotionOnce.Do(func() { systemMotionOn = readSystemReducedMotion() })
	return systemMotionOn
}

// WarmSystemReducedMotion starts the read in the background, so that a
// launch does not wait for the two commands before its first frame
// (OWN-121: /usr/bin/gsettings took 100 ms of every start on Linux).
// The first SystemReducedMotion call joins it.
func WarmSystemReducedMotion() { go SystemReducedMotion() }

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
// on a system that asks for less motion), else the system's setting.
func (v *Values) ReducedMotionOn() bool {
	if v != nil && v.IsSet(ReducedMotion) {
		return v.Bool(ReducedMotion, false)
	}
	return SystemReducedMotion()
}
