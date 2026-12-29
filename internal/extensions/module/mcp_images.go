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
func contentParts(server, dir string, content []mcp.Content) []tools.Part {
	var parts []tools.Part
	for _, c := range content {
		if c.Type == "image" {
			parts = append(parts, tools.Part{Type: tools.PartImage, MediaType: c.MimeType, Data: c.Data})
			continue
		}
		if r := c.Resource; c.Type == "resource" && r != nil && r.Text == "" && r.Blob != "" && strings.HasPrefix(r.MimeType, "image/") {
			// A resource that is a picture (Claude Code 2.1.358, live,
			// probe me of round 7): where it is from, then the image.
			parts = append(parts, tools.Part{Type: tools.PartText, Text: "[Resource from " + server + " at " + r.URI + "] "},
				tools.Part{Type: tools.PartImage, MediaType: r.MimeType, Data: r.Blob})
			continue
		}
		// A text that is empty or white space alone is not sent: the
		// Anthropic API refuses such a text block, and the adapter
		// leaves it out (anthropic.resultBlocks). Claude Code 2.1.358
		// sends it: known difference a-mcp-empty-text-block.
		if text := blockText(server, dir, c); strings.TrimSpace(text) != "" {
			parts = append(parts, tools.Part{Type: tools.PartText, Text: text})
		}
	}
	return parts
}

// blockText is the text of one block of a result that is not an image.
// Binary content (audio, a resource's blob) is saved to dir and the
// text says where (Claude Code 2.1.358, live, probe md of round 7:
// "[Audio from odd] Binary content (audio/wav, 3 bytes) saved to
// <path>.wav", "[Resource from odd at file:///b.bin] Binary content
// (application/octet-stream, 3 bytes) saved to <path>.bin"); without a
// folder, or when it cannot be saved, it is described.
func blockText(server, dir string, c mcp.Content) string {
	lead, mime, data := "", "", ""
	switch {
	case c.Type == "audio":
		lead, mime, data = "[Audio from "+server+"] ", c.MimeType, c.Data
	case c.Type == "resource" && c.Resource != nil && c.Resource.Text == "" && c.Resource.Blob != "":
		lead, mime, data = "[Resource from "+server+" at "+c.Resource.URI+"] ", c.Resource.MimeType, c.Resource.Blob
	default:
		return mcp.ResultText(server, c)
	}
	raw, err := base64.StdEncoding.DecodeString(data)
	if err != nil || len(raw) == 0 {
		return mcp.ResultText(server, c)
	}
	path := saveMCPBlob(raw, server, dir, blobExt(mime))
	if path == "" {
		return mcp.ResultText(server, c)
	}
	return fmt.Sprintf("%sBinary content (%s, %d bytes) saved to %s", lead, mime, len(raw), path)
}

// blockTexts joins blockText of the blocks, one a line.
func blockTexts(server, dir string, content []mcp.Content) string {
	texts := make([]string, 0, len(content))
	for _, c := range content {
		texts = append(texts, blockText(server, dir, c))
	}
	return strings.Join(texts, "\n")
}

// blobExt is the file extension of saved binary content of a media
// type: the known ones, else "bin" (seen live: wav for audio/wav, bin
// for application/octet-stream; the others are the usual extensions).
func blobExt(mime string) string {
	mime, _, _ = strings.Cut(strings.ToLower(strings.TrimSpace(mime)), ";")
	if ext := map[string]string{
		"audio/wav": "wav", "audio/x-wav": "wav", "audio/wave": "wav", "audio/mpeg": "mp3", "audio/mp3": "mp3", "audio/ogg": "ogg",
		"audio/flac": "flac", "audio/aac": "aac", "audio/mp4": "m4a", "audio/webm": "webm", "video/mp4": "mp4", "video/webm": "webm",
		"application/pdf": "pdf", "application/json": "json", "application/zip": "zip", "application/gzip": "gz",
		"text/plain": "txt", "text/html": "html", "text/csv": "csv", "text/markdown": "md",
		"image/png": "png", "image/jpeg": "jpg", "image/gif": "gif", "image/webp": "webp", "image/svg+xml": "svg",
	}[strings.TrimSpace(mime)]; ext != "" {
		return ext
	}
	return "bin"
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
	if ext == "" {
		ext = "bin"
	}
	return saveMCPBlob(raw, server, dir, ext)
}

// saveMCPBlob writes binary content of a result to dir under Claude
// Code's name (mcp-<server>-blob-<ms>-<random>.<ext>) and returns its
// path; "" when it cannot.
func saveMCPBlob(raw []byte, server, dir, ext string) string {
	if dir == "" || len(raw) == 0 {
		return ""
	}
	var rnd [3]byte
	_, _ = rand.Read(rnd[:])
	path := filepath.Join(dir, fmt.Sprintf("mcp-%s-blob-%d-%x.%s", mcpFileNameUnsafe.ReplaceAllString(server, "_"), time.Now().UnixMilli(), rnd, ext))
	if os.MkdirAll(dir, 0o700) != nil || os.WriteFile(path, raw, 0o600) != nil {
		return ""
	}
	return path
}
