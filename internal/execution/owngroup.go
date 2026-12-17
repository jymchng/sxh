package execution

import (
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// Group is a process group sxh started: its id (the leader's pid) and
// the leader's kernel start time. Signals go to the group only while the
// id is still ours: once the leader is gone and every member has left,
// the kernel may give the number to an unrelated process, which may lead
// a group of its own. Claude Code 2.1.348: "Fixed stopping a status
// line, hook or shell command sometimes killing an unrelated process
// that got the same PID".
type Group struct {
	ID    int
	Start int64 // ProcessStartTicks of the leader; 0 = unknown
}

// GroupOf records the group a just-started leader pid leads.
func GroupOf(pid int) Group {
	t, _ := ProcessStartTicks(pid)
	return Group{ID: pid, Start: t}
}

// procStat returns the start ticks and process group of pid from
// /proc/<pid>/stat.
func procStat(pid int) (start int64, pgrp int, ok bool) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, 0, false
	}
	s := string(raw)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, 0, false
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 20 {
		return 0, 0, false
	}
	start, err1 := strconv.ParseInt(f[19], 10, 64)
	pg, err2 := strconv.Atoi(f[2])
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return start, pg, true
}

// Reused reports that the group's id now names a group sxh did not
// start: a process with the leader's pid but another start time leads a
// group with that id. A leader that is gone, or a newcomer with the pid
// that is not a group leader, leaves the id to our group's remaining
// members.
func (g Group) Reused() bool {
	if g.Start == 0 {
		return false
	}
	start, pgrp, ok := procStat(g.ID)
	return ok && start != g.Start && pgrp == g.ID
}

// Signal sends sig to the group unless its id was reused.
func (g Group) Signal(sig syscall.Signal) error {
	if g.Reused() {
		return nil
	}
	return SignalGroup(g.ID, sig)
}

// Alive reports whether a member of our group exists.
func (g Group) Alive() bool { return !g.Reused() && GroupAlive(g.ID) }

// Terminate is TerminateGroup for a group whose id may be reused.
func (g Group) Terminate(grace time.Duration) bool {
	if !g.Alive() {
		return true
	}
	_ = g.Signal(syscall.SIGTERM)
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !g.Alive() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = g.Signal(syscall.SIGKILL)
	for i := 0; i < 50; i++ {
		if !g.Alive() {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return !g.Alive()
}
