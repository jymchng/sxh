package server

import (
	"net"
	"os"
	"runtime"

	"github.com/sxh-io/sxh/internal/domain/attachment"
)

// Who may carry keys into the daemon (runtime.restart env, security
// review 2026-12-11 and its re-review). A session's commands run as the
// daemon's user and inherit the session's environment, which a
// project's settings env may fill with its own key: a restart they ask
// for must not spread that key to every session.
//
// This is accident prevention, not a security boundary: code running as
// the same user can always start a process outside the daemon's tree
// (setsid -f, systemd-run --user, tmux new -d, at) and scrub its
// environment. The sandbox is the boundary. The check therefore fails
// closed: when it cannot tell, the restart takes no env.

// maxAncestors bounds the walk up a process's parents.
const maxAncestors = 64

// procInfo is what the platform tells of a process.
type procInfo struct {
	ppid, uid int
	// start identifies this process among those that had its pid.
	start uint64
	comm  string
	// tty: the process has a controlling terminal.
	tty bool
	// envKnown: the environment could be read; sessionEnv: it holds
	// the markers sxh sets in a session's processes.
	envKnown, sessionEnv bool
}

// procStat reads a process (the platform's readProc; tests replace it).
var procStat = readProc

// reapers are the programs orphaned processes are handed to (besides
// pid 1). A process without a terminal whose parent is one was
// detached; with a terminal it is an ordinary one (WSL's /init, a
// container's pid 1, tini or dumb-init, `docker exec`'s ppid 0).
var reapers = map[string]bool{"systemd": true, "init": true, "launchd": true, "tini": true, "dumb-init": true, "s6-svscan": true, "runsvdir": true}

// shells run a command for a caller (sh -c "sxh daemon restart").
var shells = map[string]bool{"sh": true, "bash": true, "dash": true, "zsh": true, "fish": true, "ksh": true}

func isReaper(pid int) bool {
	if pid <= 1 {
		return true
	}
	p, err := procStat(pid)
	return err == nil && reapers[p.comm]
}

// judgePeer is why the Unix socket client pid may not carry env ("" when
// it may), decided when the connection is accepted.
func judgePeer(pid int) string {
	const outside = " Run `sxh daemon restart` in your own terminal, outside sxh."
	if pid <= 0 {
		return "env is refused: the client's process cannot be identified." + outside
	}
	self, uid := os.Getpid(), os.Getuid()
	if pid == self {
		return "" // the daemon's own client
	}
	first, err := procStat(pid)
	if err != nil {
		return "env is refused: the client's process cannot be read." + outside
	}
	p, info := pid, first
	for i := 0; ; i++ {
		if i >= maxAncestors {
			return "env is refused: the client's ancestry is too deep to check." + outside
		}
		if p == self {
			return "env is refused from a process an sxh session started: a session's environment must not reach every session." + outside
		}
		if info.uid != uid {
			break // beyond the user's own processes: no session there
		}
		if !info.envKnown && runtime.GOOS == "linux" {
			return "env is refused: the environment of the client's process cannot be read." + outside
		}
		if info.sessionEnv {
			return "env is refused from a process an sxh session started: a session's environment must not reach every session." + outside
		}
		// A client detached from any terminal (its parent, or the shell
		// that runs it, was handed to a reaper: setsid -f, nohup … &):
		// possibly a session's command that left the daemon's tree.
		if (i == 0 || (i == 1 && shells[info.comm])) && !info.tty && isReaper(info.ppid) {
			return "env is refused from a detached process (its parent is " + parentName(info.ppid) + ")." + outside
		}
		if info.ppid <= 1 {
			break
		}
		p = info.ppid
		if info, err = procStat(p); err != nil {
			return "env is refused: an ancestor of the client's process cannot be read." + outside
		}
	}
	// The client is still the process that connected (not exited, its
	// pid not reused).
	if again, err := procStat(pid); err != nil || again.start != first.start {
		return "env is refused: the client's process exited." + outside
	}
	return ""
}

// peerHasTTY reports that the client process has a controlling
// terminal (false when it cannot be read).
func peerHasTTY(pid int) bool {
	if pid <= 0 {
		return false
	}
	p, err := procStat(pid)
	return err == nil && p.tty
}

// atTerminal reports a connection of a program that a person runs at a
// terminal of this machine (application.Caller.Terminal): an admin on
// the Unix control socket, cleared by judgePeer at accept (not a process
// that a session started, not detached, readable), whose process has a
// controlling terminal. It fails closed like envRefusal: an HTTP or
// WebSocket client, a session's socket, a lesser role and a client the
// platform cannot read are not at a terminal.
func atTerminal(ci *ConnInfo) bool {
	return ci != nil && envRefusal(ci) == "" && ci.peerTTY && transportRole(ci).Level() >= attachment.Admin.Level()
}

func parentName(pid int) string {
	if pid <= 1 {
		return "pid 1"
	}
	if p, err := procStat(pid); err == nil && p.comm != "" {
		return p.comm
	}
	return "a reaper"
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
