//go:build unix

package transcript

import (
	"syscall"
	"time"
)

// cpuNow is the process's user+system CPU time. Benchmarks report it per
// op ("cpu-ns/op") next to wall time, which a loaded machine inflates.
func cpuNow() time.Duration {
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) != nil {
		return 0
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}
