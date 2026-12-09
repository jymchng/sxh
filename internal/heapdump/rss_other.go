//go:build !linux

package heapdump

import (
	"os"
	"runtime"
	"syscall"
)

// rssBytes reports the peak resident size from getrusage (bytes on
// macOS, kilobytes elsewhere); the current size is not known here.
func rssBytes() (rss, peak uint64) {
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) != nil {
		return 0, 0
	}
	peak = uint64(ru.Maxrss)
	if runtime.GOOS != "darwin" {
		peak <<= 10
	}
	return 0, peak
}

func openFDs() int {
	es, err := os.ReadDir("/dev/fd")
	if err != nil {
		return 0
	}
	return len(es)
}
