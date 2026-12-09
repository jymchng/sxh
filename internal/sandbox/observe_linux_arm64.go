//go:build linux && arm64

package sandbox

import "golang.org/x/sys/unix"

// observedCalls are the system calls that create, change or remove a
// file by path on arm64 (it has only the *at forms).
var observedCalls = []observedCall{
	{nr: unix.SYS_OPENAT, name: "openat", path: 1, dirfd: 0, flags: 2},
	{nr: unix.SYS_OPENAT2, name: "openat2", path: 1, dirfd: 0, flags: -1},
	{nr: unix.SYS_TRUNCATE, name: "truncate", path: 0, dirfd: -1, flags: -1},
	{nr: unix.SYS_MKDIRAT, name: "mkdirat", path: 1, dirfd: 0, flags: -1, entry: true},
	{nr: unix.SYS_UNLINKAT, name: "unlinkat", path: 1, dirfd: 0, flags: -1, entry: true},
	{nr: unix.SYS_RENAMEAT, name: "renameat", path: 3, dirfd: 2, flags: -1, entry: true},
	{nr: unix.SYS_RENAMEAT2, name: "renameat2", path: 3, dirfd: 2, flags: -1, entry: true},
	{nr: unix.SYS_LINKAT, name: "linkat", path: 3, dirfd: 2, flags: -1, entry: true},
	{nr: unix.SYS_SYMLINKAT, name: "symlinkat", path: 2, dirfd: 1, flags: -1, entry: true},
	{nr: unix.SYS_MKNODAT, name: "mknodat", path: 1, dirfd: 0, flags: -1, entry: true},
	{nr: unix.SYS_FCHMODAT, name: "fchmodat", path: 1, dirfd: 0, flags: -1},
	{nr: unix.SYS_FCHOWNAT, name: "fchownat", path: 1, dirfd: 0, flags: -1},
}
