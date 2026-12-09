package daemonlink_test

import (
	"bytes"
	"context"
	"image"
	"image/color"
	"image/png"
	"math/rand"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// COMP-10: Submit with images sends each one with input.image.upload in
// chunks (an image larger than one message) and the prompt as a text
// block followed by the image blocks; the model's request carries them.
func TestIntegrationSubmitImages(t *testing.T) {
	d := startDaemon(t)
	ctx := context.Background()
	d.fake.SetSteps(fake.TextStep{Chunks: []string{"noise"}})
	link := dialLink(t, d, "tui-img")
	caps, err := link.Capabilities(ctx)
	if err != nil || !caps.Gate(daemonlink.GateImageInput) {
		t.Fatalf("image_input gate closed: %v", err)
	}
	info, err := link.CreateSession(ctx, "", filepath.Join(d.dir, "ws"), "k1")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := link.Attach(ctx, info.ID, daemonlink.RoleController); err != nil {
		t.Fatal(err)
	}
	// Noise does not compress: about 1.4 MiB of PNG, four chunks.
	img := image.NewRGBA(image.Rect(0, 0, 700, 500))
	rnd := rand.New(rand.NewSource(1))
	for i := range img.Pix {
		img.Pix[i] = uint8(rnd.Intn(256))
	}
	for i := 3; i < len(img.Pix); i += 4 {
		img.Pix[i] = 255
	}
	_ = color.RGBA{}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if buf.Len() < 1<<20 {
		t.Fatalf("the test image is only %d bytes", buf.Len())
	}
	turn, err := link.Submit(ctx, info.ID, "[Image #1] what is this?", daemonlink.SubmitOptions{
		IdempotencyKey: "i1", Images: []daemonlink.SubmitImage{{MediaType: "image/png", Data: buf.Bytes()}},
	})
	if err != nil || turn.Input != "[Image #1] what is this?" {
		t.Fatalf("submit: %q %v", turn.Input, err)
	}
	waitFor(t, "the model request", func() bool { return len(d.fake.Requests()) > 0 })
	req := d.fake.Requests()[0]
	n, text := 0, false
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			switch v := b.(type) {
			case providers.ImageBlock:
				if v.MediaType == "image/png" && len(v.Data) > 1<<20 && text {
					n++
				}
			case providers.TextBlock:
				text = text || v.Text == "[Image #1] what is this?"
			}
		}
	}
	if n != 1 {
		t.Fatalf("request: %d images after the prompt's text (text found: %v)", n, text)
	}
}
