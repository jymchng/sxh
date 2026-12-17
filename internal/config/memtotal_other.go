//go:build !linux && !darwin

package config

// systemMemory is the machine's total memory in bytes (0 = unknown).
func systemMemory() uint64 { return 0 }
