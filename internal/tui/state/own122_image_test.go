package state

import (
	"encoding/json"
	"strings"
	"testing"
)

// TestMCPImageResultShown: the result of an MCP tool with an image shows
// as in Claude Code 2.1.358 (live): the text, `[Image]`, and the
// `[Image: source: <file>]` row only when the daemon saved the file (the
// text is in the parts only then).
func TestMCPImageResultShown(t *testing.T) {
	const text = "a picture\n[image image/png, 96 base64 bytes omitted]"
	for name, c := range map[string]struct {
		content map[string]any
		want    string
	}{
		"saved": {map[string]any{"call_id": "c1", "output": text, "parts": []map[string]string{
			{"type": "text", "text": "a picture"},
			{"type": "image", "media_type": "image/png", "data": "aGk="},
			{"type": "text", "text": "[Image: source: /h/tool-results/mcp-labsrv-blob-1-aa.png]"},
		}}, "a picture\n[Image]\n[Image: source: /h/tool-results/mcp-labsrv-blob-1-aa.png]"},
		"not saved": {map[string]any{"call_id": "c1", "output": text, "parts": []map[string]string{
			{"type": "text", "text": "a picture"},
			{"type": "image", "media_type": "image/png", "data": "aGk="},
		}}, "a picture\n[Image]"},
		// The output limit put the whole text first.
		"limited": {map[string]any{"call_id": "c1", "output": text, "parts": []map[string]string{
			{"type": "text", "text": text},
			{"type": "image", "media_type": "image/png", "data": "aGk="},
		}}, "a picture\n[Image]"},
		// No parts (an older daemon), no image, or another tool's
		// parts: the output as it is.
		"no parts": {map[string]any{"call_id": "c1", "output": text}, text},
		"text only": {map[string]any{"call_id": "c1", "output": "plain", "parts": []map[string]string{
			{"type": "text", "text": "other"}}}, "plain"},
		"another tool": {map[string]any{"call_id": "c1", "output": "Read image (1KB)", "parts": []map[string]string{
			{"type": "image", "media_type": "image/png", "data": "aGk="}}}, "Read image (1KB)"},
	} {
		raw, err := json.Marshal(c.content)
		if err != nil {
			t.Fatal(err)
		}
		if got := decodeResult(raw); got.Shown != c.want || got.Output != c.content["output"] {
			t.Errorf("%s: shown %q (output %q), want %q", name, got.Shown, got.Output, c.want)
		}
		if got := decodeResult(raw); (got.Blocks != nil) != (c.want != c.content["output"]) || (got.Blocks != nil && strings.Join(got.Blocks, "\n") != c.want) {
			t.Errorf("%s: blocks %q", name, got.Blocks)
		}
	}
}
