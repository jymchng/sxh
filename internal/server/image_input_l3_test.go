package server_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

func testPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for x := 0; x < w; x++ {
		for y := 0; y < h; y++ {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 200, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// requestImages returns the image blocks of the last user message of a
// provider request, and that message's text.
func requestImages(req providers.Request) (images []providers.ImageBlock, text string) {
	for i := len(req.Messages) - 1; i >= 0; i-- {
		m := req.Messages[i]
		if m.Role != providers.RoleUser {
			continue
		}
		for _, b := range m.Blocks {
			if im, ok := b.(providers.ImageBlock); ok {
				images = append(images, im)
			}
		}
		return images, m.Text()
	}
	return nil, ""
}

// COMP-10: turn.submit takes image blocks (feature image_input): inline
// base64 or an image sent in chunks with input.image.upload. The model
// gets them as image blocks after the prompt's text; the user_message
// item keeps them; the public Turn does not carry them.
func TestTurnSubmitImages(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	caps, err := e.c.Capabilities(ctx)
	if err != nil || !slices.Contains(caps.Features, "image_input") || !slices.Contains(caps.Features, "image_files") {
		t.Fatalf("image_input is not advertised: %v", err)
	}
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
		Name: "see", Match: "what is",
		Steps: []fake.ScriptStep{{Text: []string{"a gradient"}}},
	}}})
	small := testPNG(t, 8, 8)
	big := testPNG(t, 2600, 40) // wider than 2000 pixels: scaled down

	// The big one goes up in two chunks.
	half := len(big) / 2
	var up struct {
		ImageID   string `json:"image_id"`
		Complete  bool   `json:"complete"`
		MediaType string `json:"media_type"`
	}
	if err := e.c.Do(ctx, "input.image.upload", map[string]any{"session_id": e.sid, "data": base64.StdEncoding.EncodeToString(big[:half])}, &up); err != nil || up.ImageID == "" || up.Complete {
		t.Fatalf("first chunk: %+v %v", up, err)
	}
	id := up.ImageID
	if err := e.c.Do(ctx, "input.image.upload", map[string]any{"session_id": e.sid, "image_id": id, "data": base64.StdEncoding.EncodeToString(big[half:]), "last": true}, &up); err != nil || !up.Complete || up.MediaType != "image/jpeg" {
		t.Fatalf("last chunk: %+v %v", up, err)
	}
	// Not an image, and an unknown id, are refused.
	if err := e.c.Do(ctx, "input.image.upload", map[string]any{"session_id": e.sid, "data": base64.StdEncoding.EncodeToString([]byte("hello")), "last": true}, nil); err == nil {
		t.Fatal("text was accepted as an image")
	}
	if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": e.sid, "input": []any{"x", map[string]any{"type": "image", "image_id": "img_nope"}}}, nil); err == nil {
		t.Fatal("an unknown image_id was accepted")
	}

	var tr struct {
		ID       string            `json:"id"`
		Input    string            `json:"input"`
		Metadata map[string]string `json:"metadata"`
	}
	input := []any{
		map[string]any{"type": "text", "text": "[Image #1] [Image #2] what is this?"},
		map[string]any{"type": "image", "media_type": "image/png", "data": base64.StdEncoding.EncodeToString(small)},
		map[string]any{"type": "image", "image_id": id},
	}
	if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": e.sid, "input": input}, &tr); err != nil {
		t.Fatal(err)
	}
	if tr.Input != "[Image #1] [Image #2] what is this?" {
		t.Fatalf("input %q", tr.Input)
	}
	for k, v := range tr.Metadata {
		if strings.Contains(k, "image") || len(v) > 1000 {
			t.Fatalf("the public turn carries the images: %s", k)
		}
	}
	e.waitTurn(tr.ID, "COMPLETED")
	reqs := e.d.Fake().Requests()
	images, text := requestImages(reqs[len(reqs)-1])
	if len(images) != 2 || !strings.Contains(text, "what is this?") {
		t.Fatalf("request: %d images, text %q", len(images), text)
	}
	if images[0].MediaType != "image/png" || images[0].Data != base64.StdEncoding.EncodeToString(small) {
		t.Fatalf("first image: %s, %d bytes", images[0].MediaType, len(images[0].Data))
	}
	if images[1].MediaType != "image/jpeg" {
		t.Fatalf("second image was not fitted: %s", images[1].MediaType)
	}
	raw, _ := base64.StdEncoding.DecodeString(images[1].Data)
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil || cfg.Width > 2000 {
		t.Fatalf("second image: %v, width %d", err, cfg.Width)
	}
	// The upload was taken: it cannot be sent twice.
	if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": e.sid, "input": []any{"again", map[string]any{"type": "image", "image_id": id}}}, nil); err == nil {
		t.Fatal("an image_id was accepted twice")
	}

	// The next request still carries the images (the item keeps them).
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "more", Match: "and now", Steps: []fake.ScriptStep{{Text: []string{"ok"}}}}}})
	if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": e.sid, "input": "and now?"}, &tr); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(tr.ID, "COMPLETED")
	reqs = e.d.Fake().Requests()
	n := 0
	for _, m := range reqs[len(reqs)-1].Messages {
		for _, b := range m.Blocks {
			if _, ok := b.(providers.ImageBlock); ok {
				n++
			}
		}
	}
	if n != 2 {
		t.Fatalf("the history lost the images: %d", n)
	}

	// Images alone are a prompt.
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{Name: "img", Match: `\[Image #1\]`, Steps: []fake.ScriptStep{{Text: []string{"seen"}}}}}})
	if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": e.sid, "input": []any{
		map[string]any{"type": "image", "media_type": "image/png", "data": base64.StdEncoding.EncodeToString(small)},
	}}, &tr); err != nil || tr.Input != "[Image #1]" {
		t.Fatalf("images alone: %q %v", tr.Input, err)
	}
	e.waitTurn(tr.ID, "COMPLETED")
}

// D347-24 (Claude Code 2.1.347; live 2.1.351): every image sent with a
// prompt is saved to a file the model is told about, so tools and
// subagents can open it. A prompt that starts a turn ends with one
// "[Image: source: <path>]" block per image (the file
// <temp dir>/sxh-<uid>/<project>/<session>/images/<N>.<ext>); one taken
// while the model works is followed by a system message naming the
// files (tool-results/image-<sha256>.<ext>).
func TestTurnImagesSavedToFiles(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	e := startE1(t, nil)
	ctx := context.Background()
	small := testPNG(t, 8, 8)
	b64 := base64.StdEncoding.EncodeToString(small)
	f := e.d.Fake()
	f.SetSteps(fake.TextStep{Chunks: []string{"seen"}})
	var tr struct {
		ID string `json:"id"`
	}
	if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": e.sid, "input": []any{
		map[string]any{"type": "text", "text": "[Image #3] [Image #4] two"},
		map[string]any{"type": "image", "media_type": "image/png", "data": b64},
		map[string]any{"type": "image", "media_type": "image/png", "data": b64},
	}}, &tr); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(tr.ID, "COMPLETED")
	reqs := f.Requests()
	last := reqs[len(reqs)-1]
	var user providers.Message
	for _, m := range last.Messages {
		if m.Role == providers.RoleUser {
			user = m
		}
	}
	var srcs []string
	for _, b := range user.Blocks {
		if tb, ok := b.(providers.TextBlock); ok && strings.HasPrefix(tb.Text, "[Image: source: ") {
			srcs = append(srcs, strings.TrimSuffix(strings.TrimPrefix(tb.Text, "[Image: source: "), "]"))
		}
	}
	if len(srcs) != 2 || !strings.HasSuffix(srcs[0], "/images/3.png") || !strings.HasSuffix(srcs[1], "/images/4.png") ||
		!strings.HasPrefix(srcs[0], tmp) || !strings.Contains(srcs[0], e.sid) {
		t.Fatalf("source blocks %q", srcs)
	}
	if _, ok := user.Blocks[len(user.Blocks)-1].(providers.TextBlock); !ok {
		t.Fatal("the source blocks do not end the message")
	}
	for _, p := range srcs {
		if b, err := os.ReadFile(p); err != nil || !bytes.Equal(b, small) {
			t.Fatalf("image file %s: %v", p, err)
		}
	}

	// Mid-turn: a prompt with an image queued while a tool runs.
	f.SetSteps(
		fake.ScriptStep{Hold: "g1", ToolCalls: []fake.ToolCall{{ID: "c1", Name: "Bash", Args: json.RawMessage(`{"command":"true"}`)}}},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": e.sid, "input": "work"}, &tr); err != nil {
		t.Fatal(err)
	}
	if err := f.WaitHeld(ctx, "g1"); err != nil {
		t.Fatal(err)
	}
	if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": e.sid, "queue": true, "input": []any{
		map[string]any{"type": "text", "text": "[Image #5] look"},
		map[string]any{"type": "image", "media_type": "image/png", "data": b64},
	}}, nil); err != nil {
		t.Fatal(err)
	}
	f.Release("g1")
	e.waitTurn(tr.ID, "COMPLETED")
	check := func(req providers.Request, what string) {
		t.Helper()
		for i, m := range req.Messages {
			if m.Role != providers.RoleSystem || !strings.HasPrefix(m.Text(), `The attached image is also saved at "`) {
				continue
			}
			if i == 0 || req.Messages[i-1].Role != providers.RoleUser || !strings.Contains(req.Messages[i-1].Text(), "[Image #5] look") {
				t.Fatalf("%s: the note does not follow the prompt", what)
			}
			p := strings.SplitN(strings.TrimPrefix(m.Text(), `The attached image is also saved at "`), `"`, 2)[0]
			if !strings.Contains(p, "/tool-results/image-") || !strings.HasSuffix(p, ".png") {
				t.Fatalf("%s: path %q", what, p)
			}
			if b, err := os.ReadFile(p); err != nil || !bytes.Equal(b, small) {
				t.Fatalf("%s: image file %s: %v", what, p, err)
			}
			return
		}
		t.Fatalf("%s: no saved-image note", what)
	}
	reqs = f.Requests()
	check(reqs[len(reqs)-1], "running turn")
	// Rebuilt from the stored items, the next request says the same.
	f.SetSteps(fake.TextStep{Chunks: []string{"ok"}})
	if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": e.sid, "input": "next"}, &tr); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(tr.ID, "COMPLETED")
	reqs = f.Requests()
	check(reqs[len(reqs)-1], "history")
}

// D354-64 (Claude Code 2.1.354, captures cc-2.1.354/damaged-images): a
// damaged picture does not go to the API, which would refuse this
// request and every later one. The prompt is sent, the good picture
// beside it too, and a text says what is wrong with the other.
func TestTurnDamagedImage(t *testing.T) {
	t.Setenv("TMPDIR", t.TempDir())
	e := startE1(t, nil)
	ctx := context.Background()
	good := testPNG(t, 8, 8)
	bad := good[:len(good)-12]
	const problem = "Unable to resize image — the file is incomplete, damaged or 0 pixels wide or high. If it is still being written, read it again later. If not, get a new copy."
	var up struct {
		ImageID, Error string
		Complete       bool
	}
	var raw map[string]any
	if err := e.c.Do(ctx, "input.image.upload", map[string]any{"session_id": e.sid, "data": base64.StdEncoding.EncodeToString(bad), "last": true}, &raw); err != nil {
		t.Fatal(err)
	}
	up.ImageID, _ = raw["image_id"].(string)
	if up.Error, _ = raw["error"].(string); up.Error != problem || up.ImageID == "" {
		t.Fatalf("upload: %v", raw)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"seen"}})
	var tr struct {
		ID string `json:"id"`
	}
	if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": e.sid, "input": []any{
		map[string]any{"type": "text", "text": "[Image #1] [Image #2] compare"},
		map[string]any{"type": "image", "image_id": up.ImageID},
		map[string]any{"type": "image", "media_type": "image/png", "data": base64.StdEncoding.EncodeToString(good)},
	}}, &tr); err != nil {
		t.Fatal(err)
	}
	e.waitTurn(tr.ID, "COMPLETED")
	reqs := e.d.Fake().Requests()
	images, text := requestImages(reqs[len(reqs)-1])
	if len(images) != 1 || images[0].Data != base64.StdEncoding.EncodeToString(good) {
		t.Fatalf("%d images sent, want the good one", len(images))
	}
	if !strings.Contains(text, "[Image could not be processed: "+problem+"]") || !strings.Contains(text, "[Image source: ") || !strings.Contains(text, "[Image: source: ") {
		t.Fatalf("text %q", text)
	}
}
