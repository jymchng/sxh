package procs

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
)

// ringLog is the size-capped on-disk log of one process. Offsets are
// logical: byte N of the process's combined output keeps offset N for the
// life of the log even after older bytes were dropped. When the file
// grows beyond the cap its older half is dropped (cut at a line boundary
// when one is near) and the logical offset of the file's first byte is
// recorded in the sidecar "<path>.base", so the log stays readable with
// the same offsets after a daemon restart.
type ringLog struct {
	mu   sync.Mutex
	path string
	f    *os.File
	base int64 // logical offset of the first byte in the file
	size int64 // bytes currently in the file
	cap  int64
	// view is set for a log another process (the shim) writes: reads go
	// to the file with its current base, end is the offset delivered so
	// far (advance).
	view    bool
	viewEnd int64
	// hard: the cap is Claude Code's output limit (5 GB) instead of a
	// ring: output past it is dropped, the log ends with Claude Code's
	// truncation line, and the owner kills the command (takeExceeded).
	hard, exceeded, reported bool
}

// DefaultOutputCapBytes is Claude Code 2.1.337's limit of a command's
// output file (5 GB, "Command killed: output file exceeded 5GB").
const DefaultOutputCapBytes int64 = 5 << 30

// outputCapLine ends a log cut at the hard cap (Claude Code's text).
const outputCapLine = "\n[output truncated: exceeded 5GB disk cap]\n"

// OutputCapKilled is the line a command killed at the hard cap reports
// (Claude Code's text).
const OutputCapKilled = "Command killed: output file exceeded 5GB"

// takeExceeded reports, once, that the hard cap was just reached.
func (l *ringLog) takeExceeded() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.exceeded && !l.reported {
		l.reported = true
		return true
	}
	return false
}

// viewRingLog opens the log of a process whose shim writes it; end
// starts at end.
func viewRingLog(path string, end int64) *ringLog {
	return &ringLog{path: path, view: true, viewEnd: end}
}

// advance moves the end of a view to end (output delivered up to it).
func (l *ringLog) advance(end int64) {
	l.mu.Lock()
	if end > l.viewEnd {
		l.viewEnd = end
	}
	l.mu.Unlock()
}

func openRingLog(path string, capBytes int64) (*ringLog, error) {
	hard := capBytes < 0 // a negative cap is a hard cap (see ringLog.hard)
	if hard {
		capBytes = -capBytes
	}
	if capBytes < 4096 {
		capBytes = 4096
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("procs: open log: %w", err)
	}
	_ = os.Remove(path + ".base")
	return &ringLog{path: path, f: f, cap: capBytes, hard: hard}, nil
}

// write appends p and returns the logical offset of its first byte.
func (l *ringLog) write(p []byte) (int64, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	off := l.base + l.size
	if l.f == nil {
		return off, errors.New("procs: log closed")
	}
	if l.hard {
		if l.exceeded {
			return off, nil
		}
		if l.size+int64(len(p)) > l.cap {
			l.exceeded = true
			p = append(p[:l.cap-l.size:l.cap-l.size], outputCapLine...)
		}
		n, err := l.f.Write(p)
		l.size += int64(n)
		return off, err
	}
	// A single write larger than the cap keeps only its tail.
	if int64(len(p)) > l.cap {
		drop := int64(len(p)) - l.cap/2
		// Prefer starting the kept part on a line boundary.
		if i := bytes.IndexByte(p[drop:], '\n'); i >= 0 && i < 4096 && drop+int64(i)+1 < int64(len(p)) {
			drop += int64(i) + 1
		}
		if err := l.resetLocked(off + drop); err != nil {
			return off, err
		}
		p = p[drop:]
	}
	n, err := l.f.Write(p)
	l.size += int64(n)
	if err != nil {
		return off, err
	}
	if l.size > l.cap {
		if err := l.compactLocked(); err != nil {
			return off, err
		}
	}
	return off, nil
}

// end returns the next logical offset (total bytes ever written).
func (l *ringLog) end() int64 {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.view {
		return l.viewEnd
	}
	return l.base + l.size
}

// dropped reports whether older output was dropped (the cap was hit).
func (l *ringLog) dropped() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.view {
		return readBase(l.path) > 0
	}
	return l.base > 0
}

// resetLocked empties the file and moves the base to newBase.
func (l *ringLog) resetLocked(newBase int64) error {
	if err := l.f.Truncate(0); err != nil {
		return err
	}
	if _, err := l.f.Seek(0, io.SeekStart); err != nil {
		return err
	}
	l.base, l.size = newBase, 0
	return writeBase(l.path, l.base)
}

// compactLocked drops the older half of the file.
func (l *ringLog) compactLocked() error {
	keep := l.cap / 2
	if keep > l.size {
		return nil
	}
	buf := make([]byte, keep)
	if _, err := l.f.ReadAt(buf, l.size-keep); err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	// Prefer starting the kept part on a line boundary.
	if i := bytes.IndexByte(buf, '\n'); i >= 0 && i < 4096 && i+1 < len(buf) {
		buf = buf[i+1:]
	}
	newBase := l.base + l.size - int64(len(buf))
	// The sidecar is written first: a crash between the two steps leaves
	// a file whose offsets read too high, never content attributed to the
	// wrong (lower) offsets being silently trusted as complete.
	if err := writeBase(l.path, newBase); err != nil {
		return err
	}
	if err := l.f.Truncate(0); err != nil {
		return err
	}
	if _, err := l.f.WriteAt(buf, 0); err != nil {
		return err
	}
	if _, err := l.f.Seek(int64(len(buf)), io.SeekStart); err != nil {
		return err
	}
	l.base, l.size = newBase, int64(len(buf))
	return nil
}

// read returns up to max bytes starting at logical offset.
func (l *ringLog) read(offset int64, max int64) (LogChunk, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.view {
		return readSharedLog(l.path, func(base int64) (LogChunk, error) { return readLogFile(l.path, base, offset, max) })
	}
	return readLogFile(l.path, l.base, offset, max)
}

// tail returns the last n lines within the last max bytes.
func (l *ringLog) tail(n int, max int64) (LogChunk, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.view {
		return readSharedLog(l.path, func(base int64) (LogChunk, error) { return tailLogFile(l.path, base, n, max) })
	}
	return tailLogFile(l.path, l.base, n, max)
}

// readSharedLog reads a log another process writes: the read is done
// again when the writer moved the base (compacted the file) meanwhile,
// so bytes are never attributed to the wrong offsets.
func readSharedLog(path string, read func(base int64) (LogChunk, error)) (LogChunk, error) {
	for i := 0; ; i++ {
		base := readBase(path)
		c, err := read(base)
		if err != nil || readBase(path) == base || i == 4 {
			return c, err
		}
	}
}

func (l *ringLog) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.f != nil {
		_ = l.f.Close()
		l.f = nil
	}
}

// remove closes and deletes the log (foreground runs that completed).
func (l *ringLog) remove() {
	l.close()
	_ = os.Remove(l.path)
	_ = os.Remove(l.path + ".base")
}

func writeBase(path string, base int64) error {
	tmp := path + ".base.tmp"
	if err := os.WriteFile(tmp, []byte(strconv.FormatInt(base, 10)), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path+".base")
}

func readBase(path string) int64 {
	raw, err := os.ReadFile(path + ".base")
	if err != nil {
		return 0
	}
	v, err := strconv.ParseInt(strings.TrimSpace(string(raw)), 10, 64)
	if err != nil || v < 0 {
		return 0
	}
	return v
}

// LogChunk is one read of a process log.
type LogChunk struct {
	// Chunk is the output text (combined stdout and stderr in arrival
	// order).
	Chunk []byte
	// Offset is the logical offset of Chunk's first byte. It is greater
	// than the requested offset when older output was dropped by the ring.
	Offset int64
	// NextOffset is the offset to pass to continue reading.
	NextOffset int64
	// End is the total number of bytes written so far.
	End int64
	// Truncated is true when bytes between the requested offset and
	// Offset are no longer available.
	Truncated bool
}

func readLogFile(path string, base, offset, max int64) (LogChunk, error) {
	f, err := os.Open(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return LogChunk{Offset: offset, NextOffset: offset}, nil
		}
		return LogChunk{}, err
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil {
		return LogChunk{}, err
	}
	end := base + st.Size()
	out := LogChunk{End: end}
	if offset < 0 {
		offset = 0
	}
	if offset < base {
		out.Truncated = true
		offset = base
	}
	if offset > end {
		offset = end
	}
	n := end - offset
	if n > max {
		n = max
	}
	buf := make([]byte, n)
	if n > 0 {
		if _, err := f.ReadAt(buf, offset-base); err != nil && !errors.Is(err, io.EOF) {
			return LogChunk{}, err
		}
	}
	out.Chunk, out.Offset, out.NextOffset = buf, offset, offset+n
	return out, nil
}

func tailLogFile(path string, base int64, lines int, max int64) (LogChunk, error) {
	st, err := os.Stat(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return LogChunk{}, nil
		}
		return LogChunk{}, err
	}
	end := base + st.Size()
	start := end - max
	if start < base {
		start = base
	}
	c, err := readLogFile(path, base, start, max)
	if err != nil {
		return LogChunk{}, err
	}
	b := c.Chunk
	cut, found := 0, false
	if lines > 0 {
		// Walk newlines from the end, ignoring one trailing newline.
		i := len(b)
		if i > 0 && b[i-1] == '\n' {
			i--
		}
		for n := 0; i > 0; {
			j := bytes.LastIndexByte(b[:i], '\n')
			if j < 0 {
				break
			}
			n++
			if n == lines {
				cut, found = j+1, true
				break
			}
			i = j
		}
	}
	if !found && start > base {
		// The byte window started mid-line: drop the partial first line.
		if j := bytes.IndexByte(b, '\n'); j >= 0 && j+1 < len(b) {
			cut = j + 1
		}
	}
	c.Chunk = b[cut:]
	c.Offset += int64(cut)
	c.Truncated = false
	return c, nil
}
