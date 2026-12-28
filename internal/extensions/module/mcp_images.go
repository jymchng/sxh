package extmodule

import (
	"crypto/rand"
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
)

// The images of an MCP tool's result reach the model as images, each
// followed by the file it was saved to; a damaged one is replaced by a
// text (Claude Code 2.1.354, live, capture cc-2.1.354/damaged-images).
// Clients and logs keep the text of the result.

// contentParts is the content of a tool's result block by block, in
// order: Claude Code sends a result that worked as its blocks, one text
// block for each of the server's (2.1.358, live, capture
// cc-2.1.358/extensions-runtime, case mc1). nil when nothing is said.
func contentParts(server string, content []mcp.Content) []tools.Part {
	var parts []tools.Part
	for _, c := range content {
		if c.Type == "image" {
			parts = append(parts, tools.Part{Type: tools.PartImage, MediaType: c.MimeType, Data: c.Data})
			continue
		}
		if text := mcp.ResultText(server, c); text != "" {
			parts = append(parts, tools.Part{Type: tools.PartText, Text: text})
		}
	}
	return parts
}

func hasImage(parts []tools.Part) bool {
	for _, p := range parts {
		if p.Type == tools.PartImage {
			return true
		}
	}
	return false
}

// withMCPImages checks, fits and saves the images of res. When the
// output limit changed the text (whole is the text before), that text
// stands in place of the text blocks.
func withMCPImages(res tools.Result, whole, server, dir string) tools.Result {
	if len(res.Parts) == 0 {
		return res
	}
	if !hasImage(res.Parts) {
		// Text alone: the blocks stand while the text is whole; a text
		// the limit replaced is sent as it is.
		if res.Output != whole || strings.TrimSpace(res.Output) == "" {
			res.Parts = nil
		}
		return res
	}
	var parts []tools.Part
	if res.Output != whole {
		parts = append(parts, tools.Part{Type: tools.PartText, Text: res.Output})
	}
	for _, p := range res.Parts {
		if p.Type != tools.PartImage {
			if res.Output == whole {
				parts = append(parts, p)
			}
			continue
		}
		raw, err := base64.StdEncoding.DecodeString(p.Data)
		var fit []byte
		mediaType := ""
		if err == nil {
			fit, mediaType, err = builtin.FitInputImage(raw)
		}
		source := "Image: source"
		if err != nil {
			parts = append(parts, tools.Part{Type: tools.PartText, Text: tools.UnusableImageText(err.Error())})
			source = "Image source"
		} else {
			parts = append(parts, tools.Part{Type: tools.PartImage, MediaType: mediaType, Data: base64.StdEncoding.EncodeToString(fit)})
		}
		if path := saveMCPImage(raw, server, dir); path != "" {
			parts = append(parts, tools.Part{Type: tools.PartText, Text: "[" + source + ": " + path + "]"})
		}
	}
	res.Parts = parts
	return res
}

// saveMCPImage writes an image as the server sent it to dir and returns
// its path; "" when it cannot.
func saveMCPImage(raw []byte, server, dir string) string {
	ext := map[string]string{"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp"}[builtin.ImageMediaType(raw)]
	if dir == "" || len(raw) == 0 {
		return ""
	}
	if ext == "" {
		ext = "bin"
	}
	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	path := filepath.Join(dir, fmt.Sprintf("mcp-%s-blob-%d-%x.%s", mcpFileNameUnsafe.ReplaceAllString(server, "_"), time.Now().UnixMilli(), rnd, ext))
	if os.MkdirAll(dir, 0o700) != nil || os.WriteFile(path, raw, 0o600) != nil {
		return ""
	}
	return path
}
