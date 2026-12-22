package builtin

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	"io"
	"os"
	"strings"

	// Decoders for image.Decode.
	_ "image/gif"
	_ "image/png"

	"github.com/sxh-io/sxh/internal/tools"
)

// Claude Code's image limits for Read (2.1.336: its Zv and TLa): an
// image is sent within 2000x2000 pixels and 5 MiB of base64, aiming at
// 3.75 MiB of bytes; a file over 128 MiB is not read as an image.
const (
	imageMaxWidth      = 2000
	imageMaxHeight     = 2000
	imageMaxBase64     = 5 << 20
	imageTargetRawSize = 3932160
	imageReadLimit     = 128 << 20
)

// ImageMediaType detects PNG, JPEG, GIF and WebP by their magic bytes
// ("" for anything else).
func ImageMediaType(b []byte) string {
	switch {
	case len(b) >= 8 && bytes.Equal(b[:8], []byte("\x89PNG\r\n\x1a\n")):
		return "image/png"
	case len(b) >= 3 && b[0] == 0xFF && b[1] == 0xD8 && b[2] == 0xFF:
		return "image/jpeg"
	case len(b) >= 6 && (string(b[:6]) == "GIF87a" || string(b[:6]) == "GIF89a"):
		return "image/gif"
	case len(b) >= 12 && string(b[:4]) == "RIFF" && string(b[8:12]) == "WEBP":
		return "image/webp"
	}
	return ""
}

// detectedKind names what a file that is not an image holds (Claude
// Code's W9o).
func detectedKind(b []byte) string {
	head := b
	if len(head) > 32 {
		head = head[:32]
	}
	var sb strings.Builder
	for _, c := range head {
		if c >= 0x20 && c <= 0x7e {
			sb.WriteByte(c)
		} else {
			sb.WriteByte('.')
		}
	}
	e := sb.String()
	l := strings.ToLower(e)
	first := e
	if len(first) > 24 {
		first = first[:24]
	}
	switch {
	case strings.Contains(l, "<!doctype") || strings.Contains(l, "<html"):
		return fmt.Sprintf("HTML document (starts with %q)", first)
	case strings.HasPrefix(l, "<?xml") || strings.HasPrefix(l, "<svg"):
		return fmt.Sprintf("XML/SVG document (starts with %q)", first)
	case strings.HasPrefix(l, "{") || strings.HasPrefix(l, "["):
		return fmt.Sprintf("JSON/text (starts with %q)", first)
	case bytes.HasPrefix(head, []byte("%PDF")):
		return "PDF document"
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		return "ZIP archive (Office documents such as .pptx/.docx/.xlsx are ZIPs)"
	}
	n := head
	if len(n) > 8 {
		n = n[:8]
	}
	hx := hex.EncodeToString(n)
	var parts []string
	for i := 0; i+2 <= len(hx); i += 2 {
		parts = append(parts, hx[i:i+2])
	}
	return "unrecognized bytes (hex: " + strings.Join(parts, " ") + ")"
}

// imageDims reads an image's size from its header (ok=false when it
// cannot). A size of 0 is returned as such.
func imageDims(b []byte, mediaType string) (w, h int, ok bool) {
	switch mediaType {
	case "image/webp":
		if len(b) < 30 {
			return 0, 0, false
		}
		switch string(b[12:16]) {
		case "VP8 ":
			return int(binary.LittleEndian.Uint16(b[26:]) & 0x3fff), int(binary.LittleEndian.Uint16(b[28:]) & 0x3fff), true
		case "VP8L":
			v := binary.LittleEndian.Uint32(b[21:])
			return int(v&0x3fff) + 1, int(v>>14&0x3fff) + 1, true
		case "VP8X":
			w := int(b[24]) | int(b[25])<<8 | int(b[26])<<16
			h := int(b[27]) | int(b[28])<<8 | int(b[29])<<16
			return w + 1, h + 1, true
		}
	case "image/png":
		if len(b) >= 24 {
			return int(binary.BigEndian.Uint32(b[16:])), int(binary.BigEndian.Uint32(b[20:])), true
		}
	case "image/gif":
		if len(b) >= 10 {
			return int(binary.LittleEndian.Uint16(b[6:])), int(binary.LittleEndian.Uint16(b[8:])), true
		}
	case "image/jpeg":
		return jpegDims(b)
	}
	return 0, 0, false
}

// jpegDims reads the size from a JPEG's frame header (SOF marker).
func jpegDims(b []byte) (w, h int, ok bool) {
	for i := 2; i+9 <= len(b); {
		if b[i] != 0xFF {
			i++
			continue
		}
		m := b[i+1]
		switch {
		case m == 0xFF: // fill byte
			i++
		case m == 0x00 || m == 0x01 || m >= 0xD0 && m <= 0xD8:
			i += 2
		case m >= 0xC0 && m <= 0xCF && m != 0xC4 && m != 0xC8 && m != 0xCC:
			return int(binary.BigEndian.Uint16(b[i+7:])), int(binary.BigEndian.Uint16(b[i+5:])), true
		case m == 0xDA || m == 0xD9: // the pixels, or the end
			return 0, 0, false
		default:
			i += 2 + int(binary.BigEndian.Uint16(b[i+2:]))
		}
	}
	return 0, 0, false
}

// Claude Code 2.1.354's refusals of an image that would make the API
// refuse the request it is in, and every later one (D354-64; probes of
// 40 files, docs/cc-parity/captures/cc-2.1.354/damaged-images/).
const (
	imageDamagedText    = "Unable to resize image \u2014 the file is incomplete, damaged or 0 pixels wide or high. If it is still being written, read it again later. If not, get a new copy."
	imageUnreadableText = "Unable to resize image \u2014 image processing is unavailable and dimensions could not be read from the file header. Please convert the image to PNG, JPEG, GIF, or WebP."
	imageOverText       = "Unable to resize image \u2014 dimensions exceed the 2000x2000px limit and image processing failed. Please resize the image to reduce its pixel dimensions."
)

// imageUndecodableText refuses an image over the pixel limit whose
// pixels cannot be read, so no smaller copy can be made.
func imageUndecodableText(w, h int) string {
	return fmt.Sprintf("Unable to resize image \u2014 its pixels could not be decoded (the file may be damaged, or use an encoding sxh cannot read), and at %dx%dpx it is over the %dx%dpx limit, so it cannot be sent. Re-save it as a PNG or JPEG and try again.", w, h, imageMaxWidth, imageMaxHeight)
}

// pngIntact reports whether a PNG is complete, by its chunks, as Claude
// Code 2.1.354 checks it: every IHDR, PLTE and IDAT chunk whole with a
// right checksum, pixel data, and an IEND chunk (its own checksum and
// what follows it do not matter). The pixels are not decoded, and the
// other chunks are not checked; a cut one after the pixels passes.
func pngIntact(b []byte) bool {
	pixels := false
	for i := 8; ; {
		if len(b)-i < 8 {
			return false
		}
		n, typ := int64(binary.BigEndian.Uint32(b[i:])), string(b[i+4:i+8])
		if typ == "IEND" {
			return pixels
		}
		end := int64(i) + 12 + n
		switch typ {
		case "IHDR", "PLTE", "IDAT":
			if end > int64(len(b)) || crc32.ChecksumIEEE(b[i+4:end-4]) != binary.BigEndian.Uint32(b[end-4:]) {
				return false
			}
			pixels = pixels || typ == "IDAT"
		}
		if end > int64(len(b)) {
			return pixels
		}
		i = int(end)
	}
}

// ImageUnusable reports whether err of FitInputImage is about an image
// that is one, but cannot be sent (damaged, or too large to make
// smaller): Claude Code then sends the prompt with a text in its place.
func ImageUnusable(err error) bool {
	return err != nil && strings.HasPrefix(err.Error(), "Unable to ")
}

// decodeImage decodes an image to make a smaller copy. A PNG with a
// damaged chunk that does not matter is read without it, and a cut JPEG
// as far as it goes, as Claude Code's decoder does.
func decodeImage(b []byte, mediaType string) (image.Image, error) {
	src, _, err := image.Decode(bytes.NewReader(b))
	switch {
	case err == nil:
	case mediaType == "image/png" && pngIntact(b):
		out := append([]byte(nil), b[:8]...)
		for i := 8; len(b)-i >= 12; {
			end := int64(i) + 12 + int64(binary.BigEndian.Uint32(b[i:]))
			if end > int64(len(b)) {
				break
			}
			if b[i+4]&0x20 == 0 && string(b[i+4:i+8]) != "IEND" {
				out = append(out, b[i:end]...)
			}
			i = int(end)
		}
		out = append(out, "\x00\x00\x00\x00IEND\xaeB`\x82"...)
		src, _, err = image.Decode(bytes.NewReader(out))
	case mediaType == "image/jpeg":
		w, h, _ := jpegDims(b)
		pad := make([]byte, min(int64(w)*int64(h), 1<<26)+2)
		copy(pad[len(pad)-2:], "\xff\xd9")
		src, _, err = image.Decode(io.MultiReader(bytes.NewReader(b), bytes.NewReader(pad)))
	}
	return src, err
}

// image reads an image file: one image block, made to fit Claude
// Code's limits (scaled down and sent as JPEG when it is too large).
func (r *reader) image() (tools.Result, error) {
	st, err := os.Stat(r.abs)
	if err != nil {
		return r.fail(err.Error())
	}
	if st.Size() > imageReadLimit {
		return r.fail(fmt.Sprintf("File is too large to read as an image (the limit is %s): %s. If it is an image, resize it or export a smaller copy, then read that.", humanBytes(imageReadLimit), r.abs))
	}
	f, err := os.Open(r.abs)
	if err != nil {
		return r.fail(err.Error())
	}
	data, err := io.ReadAll(io.LimitReader(f, imageReadLimit+1))
	f.Close()
	if err != nil {
		return r.fail(err.Error())
	}
	if int64(len(data)) > imageReadLimit {
		return r.fail(fmt.Sprintf("Cannot read this as an image: %s is a pipe or a device, not a regular file, and it sent more than %s without ending.", r.abs, humanBytes(imageReadLimit)))
	}
	if len(data) == 0 {
		return r.fail("Image file is empty: " + r.abs)
	}
	mt := ImageMediaType(data)
	if mt == "" {
		return r.fail(fmt.Sprintf("File has an image extension but its content is not a valid PNG/JPEG/GIF/WebP. Detected: %s. This usually means a download saved an error/login page instead of the image. Use `file \"%s\"` to confirm, or read it as text with Bash (e.g. `head -c 500`).", detectedKind(data), r.abs))
	}
	out, outType, note, err := fitImage(data, mt)
	if err != nil {
		return r.fail(err.Error())
	}
	parts := []tools.Part{{Type: tools.PartImage, MediaType: outType, Data: base64.StdEncoding.EncodeToString(out)}}
	if note != "" {
		parts = append(parts, tools.Part{Type: tools.PartText, Text: note})
	}
	return tools.Result{
		Output: fmt.Sprintf("Read image (%s)", humanBytes(int64(len(data)))),
		Parts:  parts,
		Data: map[string]any{"path": r.a.Path, "size": len(data), "read": map[string]any{
			"type": "image", "media_type": outType, "size": len(data),
		}},
	}, nil
}

// fitImage returns the image as sent: unchanged when within the limits,
// else scaled to fit 2000x2000 and re-encoded as JPEG (a smaller copy
// again while its base64 is over 5 MiB). note is Claude Code's line on
// a scaled image ("[Image: original WxH, displayed at wxh. ...]").
func fitImage(data []byte, mediaType string) ([]byte, string, string, error) {
	w, h, ok := imageDims(data, mediaType)
	within := ok && w <= imageMaxWidth && h <= imageMaxHeight
	png := mediaType == "image/png"
	switch {
	case !ok:
		return nil, "", "", errors.New(imageUnreadableText)
	case png && string(data[12:16]) != "IHDR" && !within:
		return nil, "", "", errors.New(imageOverText)
	case w == 0 || h == 0, png && within && !pngIntact(data):
		return nil, "", "", errors.New(imageDamagedText)
	}
	if within && base64.StdEncoding.EncodedLen(len(data)) <= imageMaxBase64 {
		return data, mediaType, "", nil
	}
	src, err := decodeImage(data, mediaType)
	if err != nil {
		if !within && mediaType != "image/webp" { // sxh decodes no WebP: it goes as it is
			return nil, "", "", errors.New(imageUndecodableText(w, h))
		}
		if len(data) > imageTargetRawSize {
			return nil, "", "", fmt.Errorf("Unable to compress image (%s) to under %.1fMB. Resize it or use a smaller image.", humanBytes(int64(len(data))), float64(imageTargetRawSize)/1024/1024)
		}
		return data, mediaType, "", nil
	}
	b := src.Bounds()
	ow, oh := b.Dx(), b.Dy()
	tw, th := ow, oh
	if tw > imageMaxWidth || th > imageMaxHeight {
		scale := min(float64(imageMaxWidth)/float64(tw), float64(imageMaxHeight)/float64(th))
		tw, th = max(1, int(float64(tw)*scale)), max(1, int(float64(th)*scale))
	}
	for quality := 85; ; quality -= 15 {
		var buf bytes.Buffer
		if err := jpeg.Encode(&buf, scaleImage(src, tw, th), &jpeg.Options{Quality: max(quality, 20)}); err != nil {
			return nil, "", "", err
		}
		if buf.Len() <= imageTargetRawSize || (quality <= 20 && tw <= 400) {
			note := ""
			if tw != ow || th != oh {
				note = fmt.Sprintf("[Image: original %dx%d, displayed at %dx%d. Multiply coordinates by %.2f to map to original image.]", ow, oh, tw, th, float64(ow)/float64(tw))
			}
			return buf.Bytes(), "image/jpeg", note, nil
		}
		if quality <= 20 {
			tw, th = max(1, tw*7/10), max(1, th*7/10)
			quality = 35
		}
	}
}

// scaleImage resizes src to w x h by area averaging (box filter, at
// most 4x4 samples an output pixel) onto a white background (JPEG has
// no alpha).
func scaleImage(src image.Image, w, h int) image.Image {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	// Flatten onto white once, then sample the pixels directly.
	flat := image.NewRGBA(image.Rect(0, 0, sw, sh))
	draw.Draw(flat, flat.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.Draw(flat, flat.Bounds(), src, b.Min, draw.Over)
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		y0 := y * sh / h
		y1 := max(y0+1, (y+1)*sh/h)
		sy := max(1, (y1-y0)/4)
		for x := 0; x < w; x++ {
			x0 := x * sw / w
			x1 := max(x0+1, (x+1)*sw/w)
			sx := max(1, (x1-x0)/4)
			var r, g, bl, n int
			for yy := y0; yy < y1; yy += sy {
				row := flat.Pix[yy*flat.Stride:]
				for xx := x0; xx < x1; xx += sx {
					px := row[xx*4:]
					r, g, bl, n = r+int(px[0]), g+int(px[1]), bl+int(px[2]), n+1
				}
			}
			o := dst.Pix[y*dst.Stride+x*4:]
			o[0], o[1], o[2], o[3] = uint8(r/n), uint8(g/n), uint8(bl/n), 0xff
		}
	}
	return dst
}

// FitInputImage prepares an image a user sent with a prompt (a pasted
// image) as Read prepares an image file: PNG, JPEG, GIF or WebP, within
// 2000x2000 pixels and 5 MiB of base64 (scaled down and sent as JPEG
// when it is larger).
func FitInputImage(data []byte) (out []byte, mediaType string, err error) {
	if len(data) == 0 {
		return nil, "", fmt.Errorf("Image file is empty (0 bytes)")
	}
	mediaType = ImageMediaType(data)
	if mediaType == "" {
		return nil, "", fmt.Errorf("not a PNG, JPEG, GIF or WebP image (%s)", detectedKind(data))
	}
	out, mediaType, _, err = fitImage(data, mediaType)
	if err != nil {
		return nil, "", err
	}
	if base64.StdEncoding.EncodedLen(len(out)) > imageMaxBase64 {
		return nil, "", fmt.Errorf("Unable to compress image (%s) to under %.1fMB. Resize it or use a smaller image.", humanBytes(int64(len(data))), float64(imageTargetRawSize)/1024/1024)
	}
	return out, mediaType, nil
}
