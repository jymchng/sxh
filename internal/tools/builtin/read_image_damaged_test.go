package builtin

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"
)

type pngChunk struct {
	typ  string
	data []byte
}

func pngOf(chunks ...pngChunk) []byte {
	out := []byte("\x89PNG\r\n\x1a\n")
	for _, c := range chunks {
		body := append([]byte(strings.ToUpper(c.typ[:1])+c.typ[1:]), c.data...)
		if c.typ == "tEXt" {
			body[0] = 't'
		}
		out = binary.BigEndian.AppendUint32(out, uint32(len(c.data)))
		out = append(out, body...)
		out = binary.BigEndian.AppendUint32(out, crc32.ChecksumIEEE(body))
	}
	return out
}

func chunksOf(b []byte) (out []pngChunk) {
	for i := 8; i < len(b); {
		n := int(binary.BigEndian.Uint32(b[i:]))
		out = append(out, pngChunk{string(b[i+4 : i+8]), b[i+8 : i+8+n]})
		i += 12 + n
	}
	return out
}

// noisy is an image that does not compress to nothing.
func noisy(w, h int) image.Image {
	im := image.NewRGBA(image.Rect(0, 0, w, h))
	x := uint32(1)
	for i := range im.Pix {
		x = x*1664525 + 1013904223
		im.Pix[i] = uint8(x >> 24)
		if i%4 == 3 {
			im.Pix[i] = 0xff
		}
	}
	return im
}

func encoded(t *testing.T, f func(*bytes.Buffer) error) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := f(&b); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func flip(b []byte, at int) []byte {
	b = append([]byte(nil), b...)
	b[(at+len(b))%len(b)] ^= 0xff
	return b
}

// TestDamagedImages: what Claude Code 2.1.354 sends and refuses, by the
// probes of docs/cc-parity/captures/cc-2.1.354/damaged-images (D354-64).
func TestDamagedImages(t *testing.T) {
	good := encoded(t, func(b *bytes.Buffer) error { return png.Encode(b, noisy(64, 48)) })
	c := chunksOf(good)
	ihdr, end := c[0], pngChunk{typ: "IEND"}
	var pix []byte
	for _, x := range c {
		if x.typ == "IDAT" {
			pix = append(pix, x.data...)
		}
	}
	idat := pngChunk{"IDAT", pix}
	text := pngChunk{"tEXt", []byte("a\x00bcdefghijklmnop")}
	zero := append([]byte(nil), ihdr.data...)
	copy(zero, "\x00\x00\x00\x00")
	jpg := encoded(t, func(b *bytes.Buffer) error { return jpeg.Encode(b, noisy(64, 48), nil) })
	sof := bytes.Index(jpg, []byte("\xff\xc0"))
	noWidth := append([]byte(nil), jpg...)
	noWidth[sof+7], noWidth[sof+8] = 0, 0
	pal := image.NewPaletted(image.Rect(0, 0, 64, 48), color.Palette{color.Black, color.White})
	gf := encoded(t, func(b *bytes.Buffer) error { return gif.Encode(b, pal, nil) })
	noHeight := append([]byte(nil), gf...)
	noHeight[8], noHeight[9] = 0, 0
	textAt := 8 + 12 + len(ihdr.data)

	for _, tc := range []struct {
		name string
		data []byte
		want string // "" = sent as it is
	}{
		{"good", good, ""},
		{"cut in half", good[:len(good)/2], imageDamagedText},
		{"header only", good[:33], imageDamagedText},
		{"signature only", good[:8], imageUnreadableText},
		{"pixels changed", flip(good, len(good)/2), imageDamagedText},
		{"header checksum", flip(good, 8+8+13), imageDamagedText},
		{"no end", good[:len(good)-12], imageDamagedText},
		{"half an end", good[:len(good)-8], imageDamagedText},
		{"end without its checksum", good[:len(good)-4], ""},
		{"end with a wrong checksum", flip(good, -1), ""},
		{"0 wide", pngOf(pngChunk{"IHDR", zero}, idat, end), imageDamagedText},
		{"no pixels", pngOf(ihdr, end), imageDamagedText},
		{"empty pixels", pngOf(ihdr, pngChunk{typ: "IDAT"}, end), ""},
		{"pixels that do not decode", pngOf(ihdr, pngChunk{"IDAT", []byte("no zlib stream")}, end), ""},
		{"text checksum", flip(pngOf(ihdr, text, idat, end), textAt+10), ""},
		{"text cut after the pixels", pngOf(ihdr, idat, text)[:textAt+12+len(pix)+15], ""},
		{"text cut before the pixels", pngOf(ihdr, text)[:textAt+15], imageDamagedText},
		{"junk after the end", append(append([]byte(nil), good...), "junk junk"...), ""},
		{"jpeg", jpg, ""},
		{"jpeg cut", jpg[:len(jpg)*3/4], ""},
		{"jpeg without a frame", jpg[:20], imageUnreadableText},
		{"jpeg 0 wide", noWidth, imageDamagedText},
		{"gif cut", gf[:13], ""},
		{"gif 0 high", noHeight, imageDamagedText},
	} {
		out, mt, err := FitInputImage(tc.data)
		switch {
		case tc.want == "" && (err != nil || !bytes.Equal(out, tc.data)):
			t.Errorf("%s: %s, %d of %d bytes, %v; want it as it is", tc.name, mt, len(out), len(tc.data), err)
		case tc.want != "" && (err == nil || err.Error() != tc.want):
			t.Errorf("%s: %v; want %q", tc.name, err, tc.want)
		}
	}
}

// TestDamagedImagesOverTheLimit: an image over 2000 pixels has to be
// decoded to be sent smaller.
func TestDamagedImagesOverTheLimit(t *testing.T) {
	big := encoded(t, func(b *bytes.Buffer) error { return png.Encode(b, noisy(2100, 300)) })
	_, _, err := FitInputImage(big[:len(big)/2])
	want := "Unable to resize image — its pixels could not be decoded (the file may be damaged, or use an encoding sxh cannot read), and at 2100x300px it is over the 2000x2000px limit, so it cannot be sent. Re-save it as a PNG or JPEG and try again."
	if err == nil || err.Error() != want {
		t.Errorf("cut PNG: %v", err)
	}
	c := chunksOf(big)
	withText := pngOf(append([]pngChunk{c[0], {"tEXt", []byte("a\x00b")}}, c[1:]...)...)
	jpg := encoded(t, func(b *bytes.Buffer) error { return jpeg.Encode(b, noisy(2100, 300), nil) })
	for name, data := range map[string][]byte{"PNG with a damaged text": flip(withText, 8+25+9), "cut JPEG": jpg[:len(jpg)/2]} {
		out, mt, err := FitInputImage(data)
		if err != nil || mt != "image/jpeg" {
			t.Fatalf("%s: %s, %v", name, mt, err)
		}
		if w, h, ok := jpegDims(out); !ok || w != 2000 || h != 285 {
			t.Errorf("%s: sent %dx%d", name, w, h)
		}
	}
}
