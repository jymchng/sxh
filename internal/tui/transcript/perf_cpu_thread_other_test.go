//go:build !linux

package transcript

import "time"

// threadCPU is not measured here: thread metrics read 0.
func threadCPU() time.Duration { return 0 }
