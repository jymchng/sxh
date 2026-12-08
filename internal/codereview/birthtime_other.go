//go:build !linux && !darwin

package codereview

import (
	"os"
	"time"
)

// birthTime: this system records no creation time.
func birthTime(p string) (time.Time, bool) {
	if _, err := os.Stat(p); err != nil {
		return time.Time{}, false
	}
	return time.Time{}, true
}
