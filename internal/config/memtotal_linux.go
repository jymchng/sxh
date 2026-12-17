package config

import "golang.org/x/sys/unix"

// systemMemory is the machine's total memory in bytes (0 = unknown).
func systemMemory() uint64 {
	var si unix.Sysinfo_t
	if unix.Sysinfo(&si) != nil {
		return 0
	}
	return uint64(si.Totalram) * uint64(si.Unit)
}
