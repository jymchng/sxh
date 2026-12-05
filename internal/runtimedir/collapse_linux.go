//go:build linux

package runtimedir

import (
	"os"
	"strconv"
	"strings"
)

// uidCollapsed reports whether this process runs in a user namespace
// without a uid mapping: its own uid then reads as the kernel overflow
// uid and file ownership cannot be verified (Claude Code's uid_collapse:
// /proc/self/uid_map and /proc/sys/kernel/overflowuid).
func uidCollapsed() bool {
	overflow := 65534
	if raw, err := os.ReadFile("/proc/sys/kernel/overflowuid"); err == nil {
		if n, err := strconv.Atoi(strings.TrimSpace(string(raw))); err == nil {
			overflow = n
		}
	}
	uid := os.Geteuid()
	raw, err := os.ReadFile("/proc/self/uid_map")
	if err != nil {
		return uid == overflow
	}
	if strings.TrimSpace(string(raw)) == "" {
		return true // a namespace with no mapping at all
	}
	return uid == overflow
}
