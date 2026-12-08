//go:build linux

package codereview

import (
	"time"

	"golang.org/x/sys/unix"
)

// birthTime is when a directory was created (jgt over a bigint stat):
// ok is false when it cannot be read, the time zero when the file
// system does not record it (or records the change time).
func birthTime(p string) (time.Time, bool) {
	var st unix.Statx_t
	if err := unix.Statx(unix.AT_FDCWD, p, 0, unix.STATX_BTIME|unix.STATX_CTIME, &st); err != nil {
		return time.Time{}, false
	}
	if st.Mask&unix.STATX_BTIME == 0 {
		return time.Time{}, true
	}
	b := time.Unix(st.Btime.Sec, int64(st.Btime.Nsec))
	c := time.Unix(st.Ctime.Sec, int64(st.Ctime.Nsec))
	if b.UnixNano() <= 0 || b.Equal(c) {
		return time.Time{}, true
	}
	return b, true
}
