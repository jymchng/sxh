package host

// The memory guard: mods run in the daemon's process (owner decision,
// 2026-12-10), so a mod whose job makes the heap run away is unloaded
// before it takes the daemon down. Claude Code's worker dies of it and
// the row reads "<name> was unloaded: it crashed the hooks worker"; the
// guard interrupts the job and unloads the mod the same way.

import (
	"errors"
	"runtime/metrics"
	"sync/atomic"
	"time"
)

// DefaultMemoryLimit is the heap a single job of a mod may grow by.
const DefaultMemoryLimit = 1 << 30

// memGuardTick is how often a running job's heap growth is read.
var memGuardTick = 50 * time.Millisecond

var errOutOfMemory = errors.New("the mod ran past its memory limit")

// heapBytes reads the heap's object bytes (cheap: no stop of the world).
func heapBytes() int64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	if s[0].Value.Kind() != metrics.KindUint64 {
		return 0
	}
	return int64(s[0].Value.Uint64())
}

// memLimit is the host's per-job heap growth limit (<0: none).
func (h *Host) memLimit() int64 {
	switch {
	case h.cfg.MemoryLimit < 0:
		return -1
	case h.cfg.MemoryLimit == 0:
		return DefaultMemoryLimit
	}
	return h.cfg.MemoryLimit
}

// guardJob runs one job of m on its loop, watching the heap it grows.
func (m *Mod) guardJob(f func()) func() {
	limit := m.host.memLimit()
	if limit < 0 {
		return f
	}
	return func() {
		base := heapBytes()
		var stop atomic.Bool
		var t atomic.Pointer[time.Timer]
		var check func()
		check = func() {
			if stop.Load() {
				return
			}
			if heapBytes()-base > limit {
				m.outOfMemory.Store(true)
				m.loop.VM.Interrupt(errOutOfMemory)
				return
			}
			t.Load().Reset(memGuardTick)
		}
		t.Store(time.AfterFunc(time.Hour, check))
		t.Load().Reset(memGuardTick)
		defer func() {
			stop.Store(true)
			t.Load().Stop()
		}()
		f()
	}
}

// memoryRanAway reads (once) whether the guard interrupted m.
func (m *Mod) memoryRanAway() bool { return m.outOfMemory.Load() }
