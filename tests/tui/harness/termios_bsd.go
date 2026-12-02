//go:build darwin || freebsd || netbsd || openbsd || dragonfly

package harness

import "golang.org/x/sys/unix"

const ioctlGetTermios = unix.TIOCGETA
