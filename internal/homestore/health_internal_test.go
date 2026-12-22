package homestore

import (
	"errors"
	"io/fs"
	"syscall"
	"testing"
)

// D354-32: which failures are something in the way and which are named.
func TestTranscriptHealthOf(t *testing.T) {
	for _, tc := range []struct {
		err                 error
		state, reason, code string
	}{
		{nil, transcriptOK, "", ""},
		{&fs.PathError{Op: "mkdir", Path: "/x", Err: syscall.ENOTDIR}, transcriptBlocked, "", ""},
		{&fs.PathError{Op: "mkdir", Path: "/x", Err: syscall.EEXIST}, transcriptBlocked, "", ""},
		{&fs.PathError{Op: "open", Path: "/x", Err: syscall.EACCES}, transcriptFailing, "permission denied", "EACCES"},
		{&fs.PathError{Op: "write", Path: "/x", Err: syscall.ENOSPC}, transcriptFailing, "no space left on device", "ENOSPC"},
		{errors.New("database is locked"), transcriptFailing, "database is locked", ""},
	} {
		if h := transcriptHealthOf(tc.err, "/h/projects/-w", "/h"); h.State != tc.state || h.Reason != tc.reason || h.Code != tc.code {
			t.Errorf("%v: %+v", tc.err, h)
		}
	}
}
