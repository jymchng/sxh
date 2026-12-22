package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
)

func TestStreamPromptImages(t *testing.T) {
	png := []byte("\x89PNG\r\n\x1a\n rest")
	img := func(b []byte) any {
		return map[string]any{"type": "image", "source": map[string]any{"type": "base64", "media_type": "image/png", "data": base64.StdEncoding.EncodeToString(b)}}
	}
	text := map[string]any{"type": "text", "text": "look"}
	for _, c := range []struct {
		content []any
		text    string
		images  int
	}{
		{[]any{text, img(png)}, "look", 1},
		{[]any{img(png), img(png)}, "[Image #1] [Image #2]", 2},
		{[]any{text, img([]byte("BM no"))}, "look\n[Image could not be processed: ", 0},
		{[]any{text}, "look", 0},
	} {
		got, images := promptOf(map[string]any{"content": c.content})
		if !strings.HasPrefix(got, c.text) || len(images) != c.images {
			t.Errorf("%v: %q, %d images", c.content, got, len(images))
		}
		for _, im := range images {
			if !bytes.Equal(im.Data, png) {
				t.Errorf("image %q", im.Data)
			}
		}
	}
}

// A model that takes no images: the notice and the reply name it
// (Claude Code 2.1.354, D354-63).
func TestHeadlessModelWithoutImages(t *testing.T) {
	notice := own106Item("i1", state.ItemSystem, map[string]any{"text": "API Error: no images", "kind": "api_error", "level": "glyph_notice",
		"error": "invalid_request", "api_error": "media_removed", "api_error_params": map[string]any{"media": "image", "media_reason": "unsupported_by_model"},
		"images_refused_by": "m1"})
	reply := own106Item("i2", state.ItemAssistant, map[string]any{"text": "hello", "images_left_out_for": "m1"})
	_, out := own106Run(t, formatStreamJSON, state.TurnCompleted, "", "", nil, notice, reply)
	var got []string
	for _, l := range ndjson(t, out) {
		if l["type"] == "assistant" {
			b, _ := json.Marshal([]any{l["error"], l["api_error"], l["api_error_params"], l["images_left_out_for"], l["is_api_error_message"]})
			got = append(got, string(b))
		}
	}
	want := `["invalid_request","media_removed",{"media":"image","media_reason":"unsupported_by_model"},"m1",true]|[null,null,null,"m1",null]`
	if strings.Join(got, "|") != want {
		t.Errorf("messages %s\nwant     %s", strings.Join(got, "|"), want)
	}
}

// A print run says once that the transcript cannot be written, also when
// the event came before it listened.
func TestTranscriptUnsavedWarning(t *testing.T) {
	failing := map[string]any{"state": "failing", "root": "/x", "reason": "permission denied", "code": "EACCES"}
	const want = "Warning: sxh couldn't save this session's transcript under /x (permission denied, EACCES). "
	for _, c := range []struct {
		health map[string]any
		told   bool
		want   bool
	}{{failing, false, true}, {failing, true, false}, {map[string]any{"state": "blocked"}, false, false}, {nil, false, false}} {
		f := daemonlink.NewFake()
		f.CallFn = func(method string, _, result any) error {
			b, _ := json.Marshal(map[string]any{"session": map[string]any{"session_id": "ses-1", "transcript_health": c.health}})
			return json.Unmarshal(b, result)
		}
		var e bytes.Buffer
		r := headlessRun{link: f, sid: "ses-1", errw: &e, unsavedTold: &c.told, caps: daemonlink.Capabilities{Features: map[string]bool{"transcript_health": true}}}
		r.tellUnsaved(context.Background())
		r.tellUnsaved(context.Background())
		if got := e.String(); strings.Count(got, want) != map[bool]int{true: 1}[c.want] || !c.want && got != "" {
			t.Errorf("%v: %q", c.health, got)
		}
	}
}
