package term

import (
	"encoding/base64"
	"fmt"
	"strconv"
	"strings"
)

// ITermImage writes a PNG over cols by rows cells at the cell (x, y),
// from 0, and leaves the cursor where it was: iTerm2's inline image
// sequence with the arguments Claude Code gives it (bundle 2.1.337).
func ITermImage(png []byte, x, y, cols, rows int) string {
	return fmt.Sprintf("\x1b7\x1b[%d;%dH\x1b]1337;File=inline=1;size=%d;width=%d;height=%d;preserveAspectRatio=1;doNotMoveCursor=1:%s\a\x1b8",
		y+1, x+1, len(png), cols, rows, base64.StdEncoding.EncodeToString(png))
}

// ITermShowsImages reports whether a terminal of this XTVERSION name is
// an iTerm2 that draws images as Claude Code 2.1.354 uses them (3.7.9 and
// later, its changelog).
func ITermShowsImages(xtversion string) bool {
	v, ok := strings.CutPrefix(xtversion, "iTerm2 ")
	if !ok {
		return false
	}
	least := [3]int{3, 7, 9}
	parts := strings.SplitN(v, ".", 3)
	for i, want := range least {
		n := 0
		if i < len(parts) {
			digits := parts[i][:len(parts[i])-len(strings.TrimLeft(parts[i], "0123456789"))]
			n, _ = strconv.Atoi(digits)
		}
		if n != want {
			return n > want
		}
	}
	return true
}
