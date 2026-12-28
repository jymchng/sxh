package extmodule

import (
	"encoding/base64"
	"os"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/tools"
)

// onePixel is a whole 1x1 PNG.
const onePixel = "iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVR42mNk+M9QDwADhgGAWjR9awAAAABJRU5ErkJggg=="

// The images of an MCP result reach the model, each with the file it is
// saved to; a damaged one as a text, the good one beside it whole.
func TestMCPResultImages(t *testing.T) {
	good, err := base64.StdEncoding.DecodeString(onePixel)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	res := callResult("im", "pic", mcp.CallResult{Content: []mcp.Content{
		{Type: "text", Text: "pics"},
		{Type: "image", MimeType: "image/png", Data: onePixel},
		{Type: "image", MimeType: "image/png", Data: base64.StdEncoding.EncodeToString(good[:len(good)-20])},
	}}, nil)
	got := withMCPImages(res, res.Output, "im", dir).Parts
	if len(got) != 5 || got[0].Text != "pics" || got[1].Type != tools.PartImage || got[1].Data != onePixel || got[1].MediaType != "image/png" {
		t.Fatalf("parts %+v", got)
	}
	path, ok := strings.CutPrefix(got[2].Text, "[Image: source: "+dir+"/mcp-im-blob-")
	if !ok || !strings.HasSuffix(path, ".png]") {
		t.Errorf("source %q", got[2].Text)
	}
	if b, err := os.ReadFile(strings.TrimSuffix(strings.TrimPrefix(got[2].Text, "[Image: source: "), "]")); err != nil || string(b) != string(good) {
		t.Errorf("saved image: %v", err)
	}
	if !strings.HasPrefix(got[3].Text, "[Image could not be processed: Unable to resize image — the file is incomplete") || !strings.HasPrefix(got[4].Text, "[Image source: "+dir) {
		t.Errorf("damaged image: %q %q", got[3].Text, got[4].Text)
	}

	// The output limit cut the text: its replacement, then the images.
	cut := res
	cut.Output = "cut"
	if p := withMCPImages(cut, res.Output, "im", "").Parts; len(p) != 3 || p[0].Text != "cut" || p[1].Type != tools.PartImage {
		t.Errorf("after the limit: %+v", p)
	}
	// Text alone is its text blocks (Claude Code 2.1.358, live:
	// TestCallResult358).
	if p := callResult("im", "pic", mcp.CallResult{Content: []mcp.Content{{Type: "text", Text: "x"}}}, nil).Parts; len(p) != 1 || p[0].Type != tools.PartText || p[0].Text != "x" {
		t.Errorf("text only: %+v", p)
	}
}
