package history_test

import (
	"encoding/json"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
)

// imagesOf counts the pictures of a request and the texts in their place.
func imagesOf(req providers.Request) (pictures, refused int) {
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			r, ok := b.(providers.ToolResultBlock)
			if !ok {
				continue
			}
			for _, p := range r.Parts {
				switch {
				case p.Type == "image":
					pictures++
				case p.Text == providers.ImageRefusedText:
					refused++
				}
			}
		}
	}
	return pictures, refused
}

// D354-63 (Claude Code 2.1.354, captures cc-2.1.354/image-refusing-model):
// a model that takes no images answers without them, in that turn, in
// later ones that read another image, and in /compact.
func TestL3ModelWithoutImageInput(t *testing.T) {
	e := setup(t, daemontest.Options{Configure: allowAll})
	pic := func(name string, size int) json.RawMessage {
		f, err := os.Create(filepath.Join(e.ws, name))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := png.Encode(f, image.NewRGBA(image.Rect(0, 0, size, size))); err != nil {
			t.Fatal(err)
		}
		args, _ := json.Marshal(map[string]string{"file_path": f.Name()})
		return args
	}
	refusal := &providers.Error{Provider: "fake", Kind: providers.ErrBadRequest, StatusCode: 400, Msg: "claude-x does not support image input."}
	f := e.d.Fake()
	f.SetSteps(
		fake.ToolCallStep{CallID: "r1", Tool: "Read", Args: pic("a.png", 2)},
		fake.ErrorStep{Err: refusal},
		fake.TextStep{Chunks: []string{"no picture"}},
	)
	e.run(t, "look at a.png")
	reqs := f.Requests()
	if len(reqs) != 3 {
		t.Fatalf("%d requests, want the call, the refused one and one without the picture", len(reqs))
	}
	if p, r := imagesOf(reqs[2]); p != 0 || r != 1 {
		t.Fatalf("the request made again holds %d pictures and %d notes", p, r)
	}
	notices, marked := 0, 0
	for _, it := range e.items(t, false) {
		if strings.Contains(string(it.Content), `"text":"API Error: This model can’t read images. Switch models to use them."`) {
			notices++
			if !strings.Contains(string(it.Content), `"media_reason":"unsupported_by_model"`) {
				t.Errorf("notice %s", it.Content)
			}
		}
		if strings.Contains(string(it.Content), `"images_left_out_for"`) {
			marked++
		}
	}
	if notices != 1 || marked != 1 {
		t.Fatalf("%d notices, %d replies marked; want one each", notices, marked)
	}

	f.SetSteps(
		fake.ToolCallStep{CallID: "r2", Tool: "Read", Args: pic("b.png", 3)},
		fake.TextStep{Chunks: []string{"none"}},
		fake.TextStep{Chunks: []string{"<summary>all of it</summary>"}},
	)
	e.run(t, "look at b.png")
	if p, r := imagesOf(lastRequest(t, f)); p != 0 || r != 2 {
		t.Fatalf("the next turn sent %d pictures and %d notes", p, r)
	}
	e.compact(t)
	if p, r := imagesOf(lastRequest(t, f)); p != 0 || r != 2 {
		t.Fatalf("/compact sent %d pictures and %d notes", p, r)
	}

	// The refusal comes from /compact itself.
	f.SetSteps(
		fake.ToolCallStep{CallID: "r3", Tool: "Read", Args: pic("c.png", 4)},
		fake.TextStep{Chunks: []string{"a square"}},
		fake.ErrorStep{Err: refusal},
		fake.TextStep{Chunks: []string{"<summary>all of it</summary>"}},
	)
	e.run(t, "look at c.png")
	if p, _ := imagesOf(lastRequest(t, f)); p != 1 {
		t.Fatalf("after a compaction the picture goes to the model again, got %d", p)
	}
	e.compact(t)
	if p, r := imagesOf(lastRequest(t, f)); p != 0 || r != 1 {
		t.Fatalf("/compact made again sent %d pictures and %d notes", p, r)
	}
}
