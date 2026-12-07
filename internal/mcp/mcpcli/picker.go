package mcpcli

import (
	"context"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

// picker is Claude Code's "Import MCP servers from Claude Desktop"
// dialog: a multi-select list of the Desktop servers (those whose name
// is free start selected) and an "Import selected" row. Keys as Claude
// Code's list: ↑/↓, k/j, Ctrl+P/Ctrl+N, Home/End move; Space toggles;
// Enter toggles a server or, on "Import selected", imports; Esc, or
// Ctrl+D twice, cancels; Ctrl+C twice leaves at once.
type picker struct {
	e         *Env
	names     []string
	taken     map[string]bool
	selected  []string
	cursor    int // len(names) is "Import selected"
	cancelled bool
	importing bool
	hint      string // replaces the key guide for a moment
	drawn     int    // lines of the last frame
	ctrlC     int
	ctrlDAt   time.Time
}

// ctrlDWindow is how long "Press Ctrl-D again to cancel" waits.
const ctrlDWindow = 800 * time.Millisecond

const pickerGuide = "↑/↓ to navigate · Space to toggle · Enter to select · Esc to cancel"

func (p *picker) isSelected(n string) bool { return slices.Contains(p.selected, n) }

func (p *picker) toggle(n string) {
	if i := slices.Index(p.selected, n); i >= 0 {
		p.selected = slices.Delete(p.selected, i, i+1)
		return
	}
	p.selected = append(p.selected, n)
}

func (p *picker) collisions() bool {
	for _, n := range p.names {
		if p.taken[n] {
			return true
		}
	}
	return false
}

// frame renders the dialog.
func (p *picker) frame() []string {
	e := p.e
	cols := e.Term.Columns
	if cols <= 0 {
		cols = 80
	}
	text := func(paint func(string) string, s string) []string {
		var out []string
		for _, row := range strings.Split(wrapText(s, max(cols-2, 1)), "\n") {
			out = append(out, "  "+paint(row))
		}
		return out
	}
	plain := func(s string) string { return s }
	lines := []string{"", strings.Repeat("─", cols)}
	lines = append(lines, text(e.bold, "Import MCP servers from Claude Desktop")...)
	lines = append(lines, text(func(s string) string { return e.paint(colInactive, s) },
		fmt.Sprintf("Found %d MCP %s in Claude Desktop.", len(p.names), plural(len(p.names), "server")))...)
	lines = append(lines, "")
	if p.collisions() {
		warn := wrapText("Some of these names are taken. If selected, those servers get a number added to the name.", max(cols-4, 1))
		for i, row := range strings.Split(warn, "\n") {
			lead := "  " + e.paint(colWarning, symWarning) + " "
			if i > 0 {
				lead = "    "
			}
			lines = append(lines, lead+e.paint(colWarning, row))
		}
		lines = append(lines, "")
	}
	lines = append(lines, text(plain, "Which servers do you want to import?")...)
	lines = append(lines, "")
	for i, n := range p.names {
		pointer := "  "
		label := n
		if i == p.cursor {
			pointer = e.paint(colSuggestion, "❯") + " "
			label = e.paint(colSuggestion, n)
		}
		icon := e.paint(colInactive, symCircle)
		if p.isSelected(n) {
			icon = e.paint(colSuccess, symTick)
		}
		row := "  " + pointer + icon + " " + label
		if p.taken[n] {
			row += "   " + e.paint(colInactive, "already exists")
		}
		lines = append(lines, row)
	}
	if p.cursor == len(p.names) {
		lines = append(lines, "  "+e.paint(colSuggestion, "❯")+"   "+e.paint(colSuggestion, "Import selected"))
	} else {
		lines = append(lines, "      Import selected")
	}
	lines = append(lines, "")
	guide := pickerGuide
	switch {
	case p.importing:
		guide = "Importing…"
	case p.hint != "":
		guide = p.hint
	}
	lines = append(lines, text(func(s string) string { return e.paint(colInactive, s) }, guide)...)
	return lines
}

// draw replaces the last frame.
func (p *picker) draw() {
	var b strings.Builder
	if p.drawn > 0 {
		b.WriteString("\r")
		if p.drawn > 1 {
			fmt.Fprintf(&b, "\x1b[%dA", p.drawn-1)
		}
		b.WriteString("\x1b[J")
	}
	lines := p.frame()
	b.WriteString(strings.Join(lines, "\n"))
	p.drawn = len(lines)
	fmt.Fprint(p.e.Stdout, b.String())
}

// Keys of the dialog.
const (
	keyNone = iota
	keyUp
	keyDown
	keyHome
	keyEnd
	keySpace
	keyEnter
	keyEsc
	keyCtrlC
	keyCtrlD
)

// nextKey decodes one key from the front of buf; n is the bytes used
// (0: an incomplete sequence).
func nextKey(buf []byte, final bool) (key, n int) {
	if len(buf) == 0 {
		return keyNone, 0
	}
	seqs := []struct {
		s string
		k int
	}{
		{"\x1b[A", keyUp}, {"\x1bOA", keyUp}, {"\x1b[B", keyDown}, {"\x1bOB", keyDown},
		{"\x1b[H", keyHome}, {"\x1bOH", keyHome}, {"\x1b[1~", keyHome}, {"\x1b[7~", keyHome},
		{"\x1b[F", keyEnd}, {"\x1bOF", keyEnd}, {"\x1b[4~", keyEnd}, {"\x1b[8~", keyEnd},
	}
	if buf[0] == 0x1b {
		for _, q := range seqs {
			if strings.HasPrefix(string(buf), q.s) {
				return q.k, len(q.s)
			}
		}
		if len(buf) == 1 {
			if final {
				return keyEsc, 1
			}
			return keyNone, 0
		}
		// Another escape sequence: skip it whole.
		if buf[1] == '[' || buf[1] == 'O' {
			for i := 2; i < len(buf); i++ {
				if buf[i] >= 0x40 && buf[i] <= 0x7e {
					return keyNone, i + 1
				}
			}
			if final {
				return keyNone, len(buf)
			}
			return keyNone, 0
		}
		return keyEsc, 1
	}
	switch buf[0] {
	case 'k', 0x10:
		return keyUp, 1
	case 'j', 0x0e:
		return keyDown, 1
	case ' ':
		return keySpace, 1
	case '\r', '\n':
		return keyEnter, 1
	case 0x03:
		return keyCtrlC, 1
	case 0x04:
		return keyCtrlD, 1
	}
	return keyNone, 1
}

// run shows the dialog until a choice; false means Ctrl+C twice (leave
// without importing or printing anything).
func (p *picker) run(ctx context.Context) bool {
	e := p.e
	if e.RawMode != nil {
		if restore, err := e.RawMode(); err == nil {
			defer restore()
		}
	}
	fmt.Fprint(e.Stdout, "\x1b[?25l")
	defer fmt.Fprint(e.Stdout, "\x1b[?25h")
	p.draw()
	input := make(chan []byte)
	done := make(chan struct{})
	defer close(done)
	go func(in io.Reader) {
		b := make([]byte, 256)
		for {
			n, err := in.Read(b)
			if n > 0 {
				select {
				case input <- append([]byte(nil), b[:n]...):
				case <-done:
					return
				}
			}
			if err != nil {
				close(input)
				return
			}
		}
	}(e.Stdin)
	var buf []byte
	var hintTimer <-chan time.Time
	finish := func() bool {
		p.draw()
		fmt.Fprint(e.Stdout, "\n")
		return true
	}
	for {
		final := false
		select {
		case <-ctx.Done():
			p.cancelled = true
			return finish()
		case <-hintTimer:
			p.hint, hintTimer = "", nil
			p.draw()
			continue
		case b, ok := <-input:
			if !ok {
				p.cancelled = true
				return finish()
			}
			buf = append(buf, b...)
		case <-time.After(50 * time.Millisecond):
			if len(buf) == 0 {
				continue
			}
			final = true
		}
		for len(buf) > 0 {
			k, n := nextKey(buf, final)
			if n == 0 {
				break
			}
			buf = buf[n:]
			switch k {
			case keyUp:
				p.cursor = max(p.cursor-1, 0)
			case keyDown:
				p.cursor = min(p.cursor+1, len(p.names))
			case keyHome:
				p.cursor = 0
			case keyEnd:
				p.cursor = len(p.names)
			case keySpace:
				if p.cursor < len(p.names) {
					p.toggle(p.names[p.cursor])
				}
			case keyEnter:
				if p.cursor < len(p.names) {
					p.toggle(p.names[p.cursor])
					break
				}
				p.importing = true
				return finish()
			case keyEsc:
				p.cancelled = true
				return finish()
			case keyCtrlC:
				p.ctrlC++
				if p.ctrlC >= 2 {
					fmt.Fprint(e.Stdout, "\n")
					return false
				}
				continue
			case keyCtrlD:
				if !p.ctrlDAt.IsZero() && time.Since(p.ctrlDAt) < ctrlDWindow {
					p.cancelled = true
					return finish()
				}
				p.ctrlDAt = time.Now()
				p.hint = "Press Ctrl-D again to cancel"
				hintTimer = time.After(ctrlDWindow)
			default:
				continue
			}
			p.draw()
		}
	}
}
