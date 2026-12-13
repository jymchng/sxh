//go:build unix

package main

import (
	"os"
	"sync"
	"syscall"
	"time"

	"github.com/mattn/go-isatty"
)

func isTerminalFile(f *os.File) bool { return isatty.IsTerminal(f.Fd()) }

// newPausableInput reads the terminal f through a non-blocking copy of
// its descriptor (nil when that fails: linear mode then reads f and
// cannot pause).
func newPausableInput(f *os.File) *pausableInput {
	fd := int(f.Fd())
	dup, err := syscall.Dup(fd)
	if err != nil {
		return nil
	}
	set := func(blocking bool) { _ = syscall.SetNonblock(dup, !blocking) }
	set(false)
	pf := os.NewFile(uintptr(dup), f.Name())
	if pf == nil || pf.SetReadDeadline(time.Time{}) != nil {
		set(true)
		if pf != nil {
			_ = pf.Close()
		}
		return nil
	}
	r := &pausableInput{term: f, f: pf, setBlocking: set}
	r.cond = sync.NewCond(&r.mu)
	return r
}
