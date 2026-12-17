//go:build !unix

package server

import (
	"net"
	"os"
)

// dupListener duplicates a listening socket's descriptor
// (listenerfile_unix.go).
func dupListener(ul *net.UnixListener, _ string) (*os.File, error) { return ul.File() }
