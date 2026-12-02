package execution

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// SignalGroup sends sig to every process of the process group pgid. A
// group that no longer exists is not an error.
func SignalGroup(pgid int, sig syscall.Signal) error {
	if pgid <= 1 {
		return fmt.Errorf("execution: refusing to signal process group %d", pgid)
	}
	err := syscall.Kill(-pgid, sig)
	if errors.Is(err, syscall.ESRCH) {
		return nil
	}
	return err
}

// GroupAlive reports whether at least one process of the group exists.
func GroupAlive(pgid int) bool {
	if pgid <= 1 {
		return false
	}
	err := syscall.Kill(-pgid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}

// TerminateGroup sends SIGTERM to the group, waits up to grace for it to
// disappear and then sends SIGKILL. It returns true when the group is
// gone on return.
func TerminateGroup(pgid int, grace time.Duration) bool {
	if !GroupAlive(pgid) {
		return true
	}
	_ = SignalGroup(pgid, syscall.SIGTERM)
	deadline := time.Now().Add(grace)
	for time.Now().Before(deadline) {
		if !GroupAlive(pgid) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	_ = SignalGroup(pgid, syscall.SIGKILL)
	for i := 0; i < 50; i++ {
		if !GroupAlive(pgid) {
			return true
		}
		time.Sleep(20 * time.Millisecond)
	}
	return !GroupAlive(pgid)
}

// ProcessStartTicks returns the kernel start time of pid (clock ticks
// since boot, field 22 of /proc/<pid>/stat). Together with the pid it
// identifies one process instance, so a recorded (pid, start) pair can be
// checked after a daemon restart without being fooled by pid reuse.
// ok=false when the platform has no /proc or the process is gone.
func ProcessStartTicks(pid int) (ticks int64, ok bool) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, false
	}
	// The command name (field 2) is parenthesised and may contain spaces
	// or parentheses: parse after the last ')'.
	s := string(raw)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return 0, false
	}
	fields := strings.Fields(s[i+1:])
	// fields[0] is field 3 (state); field 22 is fields[19].
	if len(fields) < 20 {
		return 0, false
	}
	v, err := strconv.ParseInt(fields[19], 10, 64)
	if err != nil {
		return 0, false
	}
	return v, true
}

// ParseSignal maps a signal name ("TERM", "SIGTERM", "term", "15") to a
// signal from the set a process manager may send.
func ParseSignal(name string) (syscall.Signal, error) {
	n := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(name)), "SIG")
	switch n {
	case "", "TERM", "15":
		return syscall.SIGTERM, nil
	case "INT", "2":
		return syscall.SIGINT, nil
	case "KILL", "9":
		return syscall.SIGKILL, nil
	case "HUP", "1":
		return syscall.SIGHUP, nil
	case "QUIT", "3":
		return syscall.SIGQUIT, nil
	case "USR1":
		return syscall.SIGUSR1, nil
	case "USR2":
		return syscall.SIGUSR2, nil
	}
	return 0, fmt.Errorf("execution: unsupported signal %q (use TERM, INT, KILL, HUP, QUIT, USR1 or USR2)", name)
}

// SignalName returns the conventional short name of sig ("TERM").
func SignalName(sig syscall.Signal) string {
	switch sig {
	case syscall.SIGTERM:
		return "TERM"
	case syscall.SIGINT:
		return "INT"
	case syscall.SIGKILL:
		return "KILL"
	case syscall.SIGHUP:
		return "HUP"
	case syscall.SIGQUIT:
		return "QUIT"
	case syscall.SIGUSR1:
		return "USR1"
	case syscall.SIGUSR2:
		return "USR2"
	case syscall.SIGPIPE:
		return "PIPE"
	case syscall.SIGSEGV:
		return "SEGV"
	case syscall.SIGABRT:
		return "ABRT"
	}
	return strconv.Itoa(int(sig))
}
