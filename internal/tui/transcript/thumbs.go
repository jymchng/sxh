package transcript

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // the formats a thumbnail can be made of
	_ "image/jpeg"
	"image/png"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"

	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Image thumbnails (D354-23). A picture stands in a rounded box under its
// `[Image #N]` row, or under the row of the Read that loaded it. The
// frame holds blank cells for it; the picture itself is written over them
// after the frame (Placements, term.ITermImage), as Claude Code does.
//
// The blank cells are U+2800, a character the transcript uses for nothing
// else, in a foreground colour that says which picture and which row of
// it the cell is. A cell renderer therefore rewrites the cells when the
// picture moves or changes, which wipes the terminal's old picture, and
// the frame alone tells where pictures are.
//
// The sizes are Claude Code 2.1.354's, measured in its kitty form (the
// iTerm2 one could not be made to run; captures cc-2.1.354/image-thumbnails).

const (
	thumbCell     = '\u2800'
	thumbRows     = 8        // a thumbnail's most rows
	thumbCellW    = 8        // the cell size when the terminal does not say
	thumbCellH    = 17       //
	thumbMaxBytes = 32 << 20 // larger files get no thumbnail
	thumbMaxPix   = 50_000_000
	thumbKeepSide = 1600 // the longest side kept in memory, in pixels
)

// Thumbs loads the pictures of the transcript and says where they stand
// on a frame. The UI goroutine calls everything but the loading.
type Thumbs struct {
	mu           sync.Mutex
	gen          int
	rows         int // the screen's
	cellW, cellH int
	pics         map[string]*thumbPic
	byID         []*thumbPic
	notify       func()
	encoded      map[Placement][]byte
}

type thumbPic struct {
	id       int
	w, h     int // the picture's pixels
	png      []byte
	big      bool // clicked: shown large
	ok, busy bool
}

// NewThumbs returns an empty set. notify is called from another goroutine
// when a picture is loaded; nil loads on the spot.
func NewThumbs(notify func()) *Thumbs {
	return &Thumbs{cellW: thumbCellW, cellH: thumbCellH, pics: map[string]*thumbPic{}, notify: notify, encoded: map[Placement][]byte{}}
}

// Gen changes when a rendered thumbnail may have.
func (t *Thumbs) Gen() int {
	if t == nil {
		return 0
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.gen
}

// SetScreen sets the screen's rows and, when known, a cell's pixels.
func (t *Thumbs) SetScreen(rows, cellW, cellH int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if cellW <= 0 || cellH <= 0 {
		cellW, cellH = thumbCellW, thumbCellH
	}
	if t.rows != rows || t.cellW != cellW || t.cellH != cellH {
		t.rows, t.cellW, t.cellH = rows, cellW, cellH
		t.gen++
	}
}

// Toggle shows the picture large, or small again.
func (t *Thumbs) Toggle(id int) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if id >= 0 && id < len(t.byID) {
		t.byID[id].big = !t.byID[id].big
		t.gen++
	}
}

// size is the cells picture path takes in a transcript of w columns
// (false: not loaded yet, or no picture).
func (t *Thumbs) size(path string, w int) (id, cols, rows int, ok bool) {
	t.mu.Lock()
	p := t.pics[path]
	if p == nil {
		p = &thumbPic{id: len(t.byID), busy: true}
		t.pics[path] = p
		t.byID = append(t.byID, p)
		if t.notify != nil {
			notify := t.notify
			go func() {
				t.load(p, path)
				notify()
			}()
		} else {
			t.mu.Unlock()
			t.load(p, path)
			t.mu.Lock()
		}
	}
	defer t.mu.Unlock()
	if p.busy || !p.ok {
		return 0, 0, 0, false
	}
	maxCols, maxRows := (w-8)/3, thumbRows
	if p.big {
		maxCols, maxRows = w-4, max(t.rows-12, thumbRows)
	}
	maxRows = min(maxRows, 1<<thumbRowBits-1)
	if maxCols < 1 {
		return 0, 0, 0, false
	}
	pw, ph := float64(p.w)/float64(t.cellW), float64(p.h)/float64(t.cellH)
	scale := min(1, float64(maxRows)/ph, float64(maxCols)/pw)
	cols = min(max(int(pw*scale+0.5), 1), maxCols)
	rows = min(max(int(ph*scale+0.5), 1), maxRows)
	return p.id, cols, rows, true
}

func (t *Thumbs) load(p *thumbPic, path string) {
	data, w, h, err := thumbnail(path)
	t.mu.Lock()
	defer t.mu.Unlock()
	p.png, p.w, p.h, p.ok, p.busy = data, w, h, err == nil, false
	t.gen++
}

var errNoThumb = errors.New("no preview")

// thumbnail reads the picture and returns it as PNG, at most thumbKeepSide
// pixels a side, with the size it had.
func thumbnail(path string) (data []byte, w, h int, err error) {
	defer func() {
		if recover() != nil { // a decoder tripped over a damaged file
			err = errNoThumb
		}
	}()
	fi, err := os.Stat(path)
	if err != nil {
		return nil, 0, 0, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > thumbMaxBytes {
		return nil, 0, 0, errNoThumb
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, 0, 0, err
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, 0, 0, err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > thumbMaxPix/cfg.Height {
		return nil, 0, 0, errNoThumb
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, 0, 0, err
	}
	kw, kh := cfg.Width, cfg.Height
	if side := max(kw, kh); side > thumbKeepSide {
		kw, kh = max(kw*thumbKeepSide/side, 1), max(kh*thumbKeepSide/side, 1)
	}
	var b bytes.Buffer
	if err := png.Encode(&b, scaled(img, img.Bounds(), kw, kh)); err != nil {
		return nil, 0, 0, err
	}
	return b.Bytes(), cfg.Width, cfg.Height, nil
}

// scaled is the part r of img at w by h pixels, each the mean of the
// pixels it stands for.
func scaled(img image.Image, r image.Rectangle, w, h int) image.Image {
	out := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		y0 := r.Min.Y + y*r.Dy()/h
		y1 := max(r.Min.Y+(y+1)*r.Dy()/h, y0+1)
		for x := range w {
			x0 := r.Min.X + x*r.Dx()/w
			x1 := max(r.Min.X+(x+1)*r.Dx()/w, x0+1)
			var sr, sg, sb, sa, n uint64
			for sy := y0; sy < y1; sy++ {
				for sx := x0; sx < x1; sx++ {
					cr, cg, cb, ca := img.At(sx, sy).RGBA()
					sr, sg, sb, sa, n = sr+uint64(cr), sg+uint64(cg), sb+uint64(cb), sa+uint64(ca), n+1
				}
			}
			out.Set(x, y, color.RGBA64{R: uint16(sr / n), G: uint16(sg / n), B: uint16(sb / n), A: uint16(sa / n)})
		}
	}
	return out
}

// thumbRowBits: the low bits of a blank cell's colour are its row in the
// picture, the others the picture.
const thumbRowBits = 7

// thumbBox is the box of the picture at path, or nothing.
func thumbBox(path string, c RenderCtx) []string {
	if c.O.Thumbs == nil || path == "" {
		return nil
	}
	id, cols, rows, ok := c.O.Thumbs.size(path, c.W)
	if !ok || id >= 1<<(24-thumbRowBits) {
		return nil
	}
	o := c.O.withDefaults()
	g := o.Glyphs
	edge := func(s string) string { return o.Theme.Render(theme.Subtle, s) }
	out := []string{"  " + edge(g.RoundTL+strings.Repeat(g.BoxH, cols)+g.RoundTR)}
	blank := strings.Repeat(string(thumbCell), cols)
	for y := range rows {
		v := id<<thumbRowBits | y
		out = append(out, fmt.Sprintf("  %s\x1b[38;2;%d;%d;%dm%s\x1b[m%s", edge(g.BoxV), v>>16, v>>8&0xff, v&0xff, blank, edge(g.BoxV)))
	}
	return append(out, "  "+edge(g.RoundBL+strings.Repeat(g.BoxH, cols)+g.RoundBR))
}

// Placement is a picture, or the part of it in view, on a frame. X and Y
// are its first cell; Cols and Rows the cells in view, of which Top rows
// of the picture's All are above.
type Placement struct {
	ID, X, Y, Cols, Rows int
	Top                  int
	size                 [2]int // the whole picture's cells
}

// Contains reports whether the cell is on the picture.
func (p Placement) Contains(x, y int) bool {
	return x >= p.X && x < p.X+p.Cols && y >= p.Y && y < p.Y+p.Rows
}

var thumbColor = regexp.MustCompile(`38;2;(\d+);(\d+);(\d+)`)

// Placements finds the pictures on a frame.
func (t *Thumbs) Placements(frame []string, w int) []Placement {
	if t == nil {
		return nil
	}
	var out []Placement
	for y, l := range frame {
		i := strings.IndexRune(l, thumbCell)
		if i < 0 {
			continue
		}
		at := thumbColor.FindAllStringSubmatch(l[:i], -1)
		if at == nil {
			continue
		}
		v := 0
		for _, s := range at[len(at)-1][1:] {
			n, _ := strconv.Atoi(s)
			v = v<<8 | n&0xff
		}
		id, row := v>>thumbRowBits, v&(1<<thumbRowBits-1)
		x, cols := term.Width(l[:i]), strings.Count(ansi.Strip(l), string(thumbCell))
		if n := len(out) - 1; n >= 0 && out[n].ID == id && out[n].X == x && out[n].Cols == cols &&
			out[n].Y+out[n].Rows == y && out[n].Top+out[n].Rows == row {
			out[n].Rows++
			continue
		}
		out = append(out, Placement{ID: id, X: x, Y: y, Cols: cols, Rows: 1, Top: row})
	}
	for i := range out {
		out[i].size = t.cells(out[i].ID, w)
	}
	return out
}

// cells is the whole size of a loaded picture.
func (t *Thumbs) cells(id, w int) [2]int {
	t.mu.Lock()
	path := ""
	for p, pic := range t.pics {
		if pic.id == id {
			path = p
		}
	}
	t.mu.Unlock()
	if path == "" {
		return [2]int{}
	}
	_, cols, rows, _ := t.size(path, w)
	return [2]int{cols, rows}
}

// PNG is the part of the picture a placement shows, at the pixels of its
// cells (nil: none).
func (t *Thumbs) PNG(p Placement) []byte {
	t.mu.Lock()
	defer t.mu.Unlock()
	key := p
	key.X, key.Y = 0, 0
	if b, ok := t.encoded[key]; ok {
		return b
	}
	if p.ID < 0 || p.ID >= len(t.byID) || p.size[0] < 1 || p.size[1] < 1 {
		return nil
	}
	img, err := png.Decode(bytes.NewReader(t.byID[p.ID].png))
	if err != nil {
		return nil
	}
	b := img.Bounds()
	r := image.Rect(0, b.Dy()*p.Top/p.size[1], b.Dx()*min(p.Cols, p.size[0])/p.size[0], b.Dy()*min(p.Top+p.Rows, p.size[1])/p.size[1]).Intersect(b)
	if r.Empty() {
		return nil
	}
	var out bytes.Buffer
	if png.Encode(&out, scaled(img, r, min(p.Cols*t.cellW, r.Dx()), min(p.Rows*t.cellH, r.Dy()))) != nil {
		return nil
	}
	if len(t.encoded) >= 64 {
		clear(t.encoded)
	}
	t.encoded[key] = out.Bytes()
	return out.Bytes()
}

// dropThumbCell takes a picture's blank cells out of copied text.
func dropThumbCell(r rune) rune {
	if r == thumbCell {
		return -1
	}
	return r
}
