package server

import (
	"net"
	"os"
)

// Who may carry keys into the daemon (runtime.restart env, security
// review 2026-12-11). A session's commands run as the daemon's user and
// inherit the session's environment, which a project's settings env may
// fill with its own key: a restart they ask for must not spread that key
// to every session. So env is refused from a peer that is a descendant
// of this daemon (the processes its sessions start), or whose process or
// ancestors carry the markers sxh sets in a session's processes
// (SXH_SESSION_ID, SXHCODE: an adopted background shell outlives the
// daemon that started it). Over HTTP and WebSocket, which have no TLS
// and may listen beyond loopback, env is refused unless the peer is on
// loopback.

// maxAncestors bounds the walk up a process's parents.
const maxAncestors = 64

// sessionChild reports whether pid is a process an sxh session started
// (best effort: false when the platform says nothing about pid).
func sessionChild(pid int) bool {
	if pid <= 0 {
		return false
	}
	self := os.Getpid()
	for i, p := 0, pid; i < maxAncestors && p > 1; i++ {
		if p == self {
			// The daemon itself (an embedded client) is not its own
			// child; a process below it is.
			return i > 0
		}
		if procHasSessionEnv(p) {
			return true
		}
		parent, ok := procParent(p)
		if !ok || parent == p {
			return false
		}
		p = parent
	}
	return false
}

// loopbackAddr reports whether a remote address ("host:port") is on
// loopback.
func loopbackAddr(addr string) bool {
	host, _, err := net.SplitHostPort(addr)
	if err != nil {
		host = addr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
