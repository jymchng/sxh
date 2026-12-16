//go:build !unix

package transcript

import "time"

// cpuNow is not measured here: cpu-ns/op reads 0.
func cpuNow() time.Duration { return 0 }

func cpuStart() time.Duration { return 0 }
