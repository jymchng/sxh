package composer

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
)

// Pasted images (COMP-10), as Claude Code shows them: an image joins the
// draft as an `[Image #N]` chip (bundle ube), one unit for the caret and
// for Backspace like a collapsed paste. The chips still in the draft at
// submit time are the prompt's images; the text keeps the chips. N
// counts through the session, so a later prompt's images never reuse a
// number that the transcript shows.

// imageRE matches an image chip.
var imageRE = regexp.MustCompile(`\[Image #(\d+)\]`)

// Image is one pasted image: its bytes as read from the clipboard.
type Image struct {
	// N is the chip's number.
	N         int
	MediaType string
	Data      []byte
}

// ImageChip is the text of image n's chip.
func ImageChip(n int) string { return fmt.Sprintf("[Image #%d]", n) }

// AddImage puts an image in the draft as a chip at the caret, followed
// by a space, and returns its number.
func (m *Model) AddImage(mediaType string, data []byte) int {
	if m.images == nil {
		m.images = map[int]Image{}
	}
	m.imageN++
	n := m.imageN
	m.images[n] = Image{N: n, MediaType: mediaType, Data: data}
	m.pushUndo(false)
	m.insertRunes([]rune(ImageChip(n) + " "))
	return n
}

// dropChipSpace removes the space an image chip ends with when a new
// line goes in at i right after it, so the line does not keep a stray
// space (Claude Code 2.1.348, #91929).
func (m *Model) dropChipSpace(i int) {
	if i < 2 || i > len(m.buf) || m.buf[i-1] != ' ' || m.buf[i-2] != ']' {
		return
	}
	j := i - 2
	for j > 0 && m.buf[j] != '[' {
		j--
	}
	var n int
	if _, err := fmt.Sscanf(string(m.buf[j:i-1]), "[Image #%d]", &n); err != nil || string(m.buf[j:i-1]) != ImageChip(n) {
		return
	}
	m.buf = append(m.buf[:i-1], m.buf[i:]...)
	if m.cur >= i {
		m.cur--
	}
}

// NextImageNumber takes the next image number for an image kept outside
// the draft (the question dialog's field).
func (m *Model) NextImageNumber() int {
	m.imageN++
	return m.imageN
}

// EnsureImageBase makes the next image number greater than n (the
// highest number the session's transcript already shows).
func (m *Model) EnsureImageBase(n int) {
	if n > m.imageN {
		m.imageN = n
	}
}

// DraftImages returns the images whose chips are in the draft, in the
// order of their chips (each once).
func (m *Model) DraftImages() []Image { return m.imagesIn(m.buf) }

func (m *Model) imagesIn(rs []rune) []Image {
	var out []Image
	seen := map[int]bool{}
	for _, sp := range m.imageSpans(rs) {
		if !seen[sp.n] {
			seen[sp.n] = true
			out = append(out, m.images[sp.n])
		}
	}
	return out
}

// ImageAtCaret is the image whose chip ends at the caret, or a space
// before it, with nothing typed since.
func (m *Model) ImageAtCaret() (Image, bool) {
	for _, sp := range m.imageSpans(m.buf) {
		if m.cur == sp.end || m.cur == sp.end+1 && m.buf[sp.end] == ' ' {
			return m.images[sp.n], true
		}
	}
	return Image{}, false
}

// imageSpans finds the chips of known images in rs.
func (m *Model) imageSpans(rs []rune) []span {
	if len(m.images) == 0 {
		return nil
	}
	return spansOf(imageRE, rs, func(n int) bool { _, ok := m.images[n]; return ok })
}

// chipSpans are the units of the draft that the caret treats as one:
// collapsed pastes and image chips, in order.
func (m *Model) chipSpans() []span {
	out := placeholderSpans(m.buf, m.pastes)
	img := m.imageSpans(m.buf)
	if len(img) == 0 {
		return out
	}
	out = append(out, img...)
	sort.Slice(out, func(i, j int) bool { return out[i].start < out[j].start })
	return out
}

// spansOf finds the matches of re in rs whose number is known.
func spansOf(re *regexp.Regexp, rs []rune, known func(int) bool) []span {
	s := string(rs)
	locs := re.FindAllStringSubmatchIndex(s, -1)
	if len(locs) == 0 {
		return nil
	}
	// Byte offset → rune index.
	byteToRune := make(map[int]int, len(rs)+1)
	b := 0
	for i, r := range rs {
		byteToRune[b] = i
		b += len(string(r))
	}
	byteToRune[b] = len(rs)
	var out []span
	for _, l := range locs {
		n, err := strconv.Atoi(s[l[2]:l[3]])
		if err != nil || !known(n) {
			continue
		}
		out = append(out, span{start: byteToRune[l[0]], end: byteToRune[l[1]], n: n})
	}
	return out
}
