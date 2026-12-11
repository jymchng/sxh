//go:build !linux && !darwin

package server

import "net"

func peerPID(net.Conn) int           { return 0 }
func procParent(int) (int, bool)     { return 0, false }
func procHasSessionEnv(pid int) bool { return false }
