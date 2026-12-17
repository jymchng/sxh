package tui

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/tests/tui/harness"
)

// tinyPNG is a 1x1 PNG.
const tinyPNG = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mP8z8BQDwAEhQGAhKmMIQAAAABJRU5ErkJggg=="

// COMP-10: a prompt sent with an image shows `⎿ [Image #1]` under it, as
// Claude Code 2.1.351 (captures cc-2.1.351/r3-tui 03/04). The image is
// pasted as the path of an image file, which the composer turns into the
// `[Image #1]` chip.
func TestPromptImageRow(t *testing.T) {
	f := newFixture(t)
	term := f.start(normal)
	img := filepath.Join(f.workspace, "shot.png")
	b, err := base64.StdEncoding.DecodeString(tinyPNG)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(img, b, 0o644); err != nil {
		t.Fatal(err)
	}
	term.Type("e2e hello ")
	term.Paste(img)
	term.WaitFor("[Image #1]")
	term.Send(harness.KeyEnter)
	term.WaitFlat("scripted fake provider.")
	s := waitIdle(term)
	term.Checkpoint("image-row")
	prompt, row := s.Row("e2e hello"), s.Row("⎿  [Image #1]")
	if prompt < 0 || row != prompt+1 {
		t.Fatalf("no `⎿  [Image #1]` row right under the prompt (prompt row %d, image row %d):\n%s", prompt, row, s.Framed())
	}
}
