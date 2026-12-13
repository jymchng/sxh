package main

import (
	"errors"
	"io"
	"os"
	"sync"
	"time"
)

// Linear mode hands the terminal to an editor (OWN-053: /keybindings,
// a file opened from /memory), as Claude Code's screen-reader mode does.
// Its input reader is paused meanwhile, so the editor gets every key,
// and reads again once the editor exits.

// inputPauser is an input reader that can stop reading the terminal.
type inputPauser interface {
	io.Reader
	// Pause stops reading: an unfinished read is woken and the next one
	// waits; Pause returns once nothing reads.
	Pause()
	// Resume reads again.
	Resume()
	// Terminal is the terminal the editor runs on.
	Terminal() *os.File
	// Close ends the reader and gives the terminal back as it was.
	Close()
}

// pausableInput reads a terminal through the runtime poller, so that a
// read deadline wakes a blocked read when the editor needs the terminal.
type pausableInput struct {
	term *os.File // the terminal itself (the editor's stdin)
	f    *os.File // a pollable copy of its descriptor
	mu   sync.Mutex
	cond *sync.Cond
	// paused: reads wait; reading: a read is in progress.
	paused, reading bool
	// setBlocking switches the terminal between blocking (for the editor
	// and on exit) and non-blocking (for the poller).
	setBlocking func(bool)
}

func (r *pausableInput) Read(p []byte) (int, error) {
	for {
		r.mu.Lock()
		for r.paused {
			r.cond.Wait()
		}
		r.reading = true
		r.mu.Unlock()
		n, err := r.f.Read(p)
		r.mu.Lock()
		r.reading = false
		r.cond.Broadcast()
		r.mu.Unlock()
		if errors.Is(err, os.ErrDeadlineExceeded) {
			if n > 0 {
				return n, nil
			}
			continue // woken by Pause: wait for Resume
		}
		return n, err
	}
}

func (r *pausableInput) Pause() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.paused = true
	_ = r.f.SetReadDeadline(time.Now())
	for r.reading {
		r.cond.Wait()
	}
	r.setBlocking(true)
}

func (r *pausableInput) Resume() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.setBlocking(false)
	_ = r.f.SetReadDeadline(time.Time{})
	r.paused = false
	r.cond.Broadcast()
}

func (r *pausableInput) Terminal() *os.File { return r.term }

func (r *pausableInput) Close() { r.setBlocking(true) }

// linearInput is the reader linear mode reads its lines from: a
// pausable reader on a terminal, else in itself.
func linearInput(in io.Reader) io.Reader {
	f, ok := in.(*os.File)
	if !ok || !isTerminalFile(f) {
		return in
	}
	if p := newPausableInput(f); p != nil {
		return p
	}
	return in
}
