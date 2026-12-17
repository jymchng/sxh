package extmodule_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// D348-01 (live 2.1.351): UserPromptSubmit input carries the prompt's
// images as attachments, each saved to the session's tool-results
// folder as image-<sha256>.<ext>; without any the field is absent.
func TestUserPromptSubmitAttachments(t *testing.T) {
	t.Parallel()
	dump := filepath.Join(t.TempDir(), "ups")
	if err := os.MkdirAll(dump, 0o755); err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, envOpts{configure: func(c *config.Config) {
		c.Hooks.UserPromptSubmit = hookList(config.HookSpec{Command: `cat > "` + dump + `/$(date +%s%N).json"`})
	}})
	sid := e.session(e.c, "controller")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"a"}}, fake.TextStep{Chunks: []string{"b"}})

	img := image.NewRGBA(image.Rect(0, 0, 4, 4))
	img.Set(1, 1, color.RGBA{200, 0, 0, 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	input := []any{
		map[string]any{"type": "text", "text": "look at these"},
		map[string]any{"type": "image", "media_type": "image/png", "data": base64.StdEncoding.EncodeToString(buf.Bytes())},
	}
	var tr struct {
		ID string `json:"id"`
	}
	if err := e.c.Do(ctx, "turn.submit", map[string]any{"session_id": sid, "input": input}, &tr); err != nil {
		t.Fatal(err)
	}
	read := func(n int) []map[string]any {
		var out []map[string]any
		deadline := time.Now().Add(20 * time.Second)
		for time.Now().Before(deadline) {
			ents, _ := os.ReadDir(dump)
			if len(ents) >= n {
				out = out[:0]
				for _, en := range ents {
					raw, _ := os.ReadFile(filepath.Join(dump, en.Name()))
					var m map[string]any
					if json.Unmarshal(raw, &m) != nil {
						break
					}
					out = append(out, m)
				}
				if len(out) >= n {
					return out
				}
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatalf("hook ran fewer than %d times", n)
		return nil
	}
	got := read(1)[0]
	atts, _ := got["attachments"].([]any)
	if len(atts) != 1 {
		t.Fatalf("attachments = %v", got["attachments"])
	}
	a := atts[0].(map[string]any)
	sum := sha256.Sum256(buf.Bytes())
	path, _ := a["file_path"].(string)
	if a["type"] != "image" || a["media_type"] != "image/png" || filepath.Base(path) != "image-"+hex.EncodeToString(sum[:])+".png" ||
		!strings.Contains(path, filepath.Join(sid, "tool-results")) {
		t.Fatalf("attachment = %v", a)
	}
	if raw, err := os.ReadFile(path); err != nil || !bytes.Equal(raw, buf.Bytes()) {
		t.Fatalf("saved image: %v", err)
	}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
		var got struct {
			Status string `json:"status"`
		}
		if e.c.Do(ctx, "turn.get", map[string]any{"session_id": sid, "turn_id": tr.ID}, &got) == nil && (got.Status == "COMPLETED" || got.Status == "FAILED" || got.Status == "CANCELLED") {
			break
		}
	}
	e.run(e.c, sid, "plain prompt")
	for _, m := range read(2) {
		if m["prompt"] == "plain prompt" {
			if _, ok := m["attachments"]; ok {
				t.Fatalf("attachments without images: %v", m)
			}
			return
		}
	}
	t.Fatal("no hook input for the plain prompt")
}
