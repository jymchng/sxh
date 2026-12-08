//go:build darwin

package codereview

import (
	"syscall"
	"time"
)

// birthTime is when a directory was created (jgt over a bigint stat):
// ok is false when it cannot be read, the time zero when the file
// system does not record it (or records the change time).
func birthTime(p string) (time.Time, bool) {
	var st syscall.Stat_t
	if err := syscall.Stat(p, &st); err != nil {
		return time.Time{}, false
	}
	b := time.Unix(st.Birthtimespec.Sec, st.Birthtimespec.Nsec)
	c := time.Unix(st.Ctimespec.Sec, st.Ctimespec.Nsec)
	if b.UnixNano() <= 0 || b.Equal(c) {
		return time.Time{}, true
	}
	return b, true
}
