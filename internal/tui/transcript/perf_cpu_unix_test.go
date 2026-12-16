//go:build unix

package transcript

import (
	"runtime"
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

// cpuStart collects the garbage of the set-up first, so its background
// marking is not counted in the measured CPU time, and returns cpuNow.
func cpuStart() time.Duration {
	runtime.GC()
	return cpuNow()
}
