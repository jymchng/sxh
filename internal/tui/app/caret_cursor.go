package app

// The prompt's caret, as Claude Code 2.1.341 draws it (plan A3, owner
// decision 2026-12-10): the composer draws a reverse-video cell in the
// style of the run under it, and the terminal's own cursor is hidden but
// parked on that cell, for IMEs and screen readers (captures 69, 76, 79,
// 81). Linear mode keeps the terminal's cursor.

import (
	"bytes"
	"io"
	"os"
	"slices"
	"sync"
	"sync/atomic"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// drawsPromptCaret reports whether the prompt draws its caret: not in
// linear mode, nor while the focus is on the footer or a mod's band or
// pane holds the keys (as the terminal cursor left the prompt before).
func (m *Model) drawsPromptCaret() bool {
	return !m.o.Term.Linear && m.dlg.Get(footerFocusID) == nil && m.modsFocusedDrawing() == nil
}

var (
	showCursorSeq = []byte("\x1b[?25h")
	hideCursorSeq = []byte("\x1b[?25l")
)

// hiddenCursorOutput is the program's terminal with the text cursor kept
// hidden: bubbletea moves the cursor onto the caret it is given (View
// Cursor) and would show it; the show is written as a hide instead.
type hiddenCursorOutput struct {
	*os.File
	on atomic.Bool

	// The pictures of the last frame (setPictures), written over its
	// blank cells.
	mu     sync.Mutex
	thumbs *transcript.Thumbs
	pics   []transcript.Placement
	moved  bool
}

// setPictures says where the pictures of the frame about to be written
// stand.
func (o *hiddenCursorOutput) setPictures(t *transcript.Thumbs, pics []transcript.Placement) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.moved = o.moved || !slices.Equal(o.pics, pics)
	o.thumbs, o.pics = t, pics
}

// thumbCell is the blank cell of a picture in the output.
var thumbCell = []byte("\u2800")

// pictures is what to write after p: the pictures, when p wrote their
// blank cells (which wipes them) or they moved.
func (o *hiddenCursorOutput) pictures(p []byte) []byte {
	o.mu.Lock()
	defer o.mu.Unlock()
	if len(o.pics) == 0 || !o.moved && !bytes.Contains(p, thumbCell) {
		return nil
	}
	o.moved = false
	var b []byte
	for _, pic := range o.pics {
		if data := o.thumbs.PNG(pic); data != nil {
			b = append(b, term.ITermImage(data, pic.X, pic.Y, pic.Cols, pic.Rows)...)
		}
	}
	return b
}

func (o *hiddenCursorOutput) Write(p []byte) (int, error) {
	if !o.on.Load() {
		return o.File.Write(p)
	}
	q := p
	if bytes.Contains(q, showCursorSeq) {
		q = bytes.ReplaceAll(q, showCursorSeq, hideCursorSeq)
	}
	if pics := o.pictures(q); len(pics) > 0 {
		q = append(slices.Clip(slices.Clone(q)), pics...)
	}
	if _, err := o.File.Write(q); err != nil {
		return 0, err
	}
	return len(p), nil
}

// hiddenCursor returns the output to give the program, or nil where the
// terminal's cursor is kept (linear mode, no terminal).
func hiddenCursor(o Options) *hiddenCursorOutput {
	if o.Term.Linear {
		return nil
	}
	if fi, err := os.Stdout.Stat(); err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return nil
	}
	h := &hiddenCursorOutput{File: os.Stdout}
	h.on.Store(true)
	return h
}

// restore shows the terminal's cursor again once the program is done.
func (o *hiddenCursorOutput) restore(w io.Writer) {
	if o == nil {
		return
	}
	o.on.Store(false)
	_, _ = w.Write(showCursorSeq)
}
