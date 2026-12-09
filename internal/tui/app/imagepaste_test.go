package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

var tinyPNG = []byte("\x89PNG\r\n\x1a\n" + "0000IHDR-not-a-real-image")

// COMP-10: Ctrl+V reads the clipboard's image into an `[Image #N]` chip;
// the prompt's images go out with turn.submit; without an image, without
// the tool and on an error the notices are Claude Code's.
func TestImagePaste(t *testing.T) {
	old := readClipboardImage
	defer func() { readClipboardImage = old }()

	f := newFixtureWith(t, fixtureOpts{link: newScriptLink("image_input")})
	readClipboardImage = func(context.Context) ([]byte, error) { return tinyPNG, nil }
	f.typeText("what is ")
	f.key("ctrl+v")
	if got := f.m.comp.Value(); got != "what is [Image #1] " {
		t.Fatalf("draft %q", got)
	}
	if !strings.Contains(f.screen(), "[Image #1]") {
		t.Fatalf("the chip is not drawn:\n%s", f.screen())
	}
	f.typeText("this?")
	f.key("enter")
	calls := f.link.CallsTo("turn.submit")
	if len(calls) != 1 {
		t.Fatalf("turn.submit calls: %d", len(calls))
	}
	o, _ := calls[0].Args[2].(daemonlink.SubmitOptions)
	if calls[0].Args[1] != "what is [Image #1] this?" || len(o.Images) != 1 || o.Images[0].MediaType != "image/png" ||
		string(o.Images[0].Data) != string(tinyPNG) {
		t.Fatalf("submitted %q with %d images", calls[0].Args[1], len(o.Images))
	}

	for _, c := range []struct {
		err  error
		data []byte
		want string
	}{
		{errNoClipboardImage, nil, "No image found in clipboard"},
		{missingToolError{"xclip"}, nil, "No image read. Install xclip to paste images"},
		{missingToolError{"wl-clipboard"}, nil, "No image read. Install wl-clipboard to paste images"},
		{errors.New("boom"), nil, "Couldn't read an image from the clipboard"},
		{nil, []byte("plain text"), "No image found in clipboard"},
	} {
		readClipboardImage = func(context.Context) ([]byte, error) { return c.data, c.err }
		f.key("ctrl+v")
		if got := f.toast(); got != c.want {
			t.Errorf("notice %q, want %q", got, c.want)
		}
		if v := f.m.comp.Value(); strings.Contains(v, "[Image") {
			t.Fatalf("a chip without an image: %q", v)
		}
	}

	// The path of an image file, pasted (a dropped file), is an image.
	file := filepath.Join(t.TempDir(), "shot one.png")
	if err := os.WriteFile(file, tinyPNG, 0o600); err != nil {
		t.Fatal(err)
	}
	f.paste(strings.ReplaceAll(file, " ", `\ `))
	if got := f.m.comp.Value(); got != "[Image #2] " {
		t.Fatalf("pasted path: %q", got)
	}
	f.m.comp.SetValue("")
	f.paste("/no/such/file.png")
	if got := f.m.comp.Value(); got != "/no/such/file.png" {
		t.Fatalf("a path of no file: %q", got)
	}

	// A daemon without image input: the key says so.
	g := newFixtureWith(t, fixtureOpts{})
	g.key("ctrl+v")
	if !strings.Contains(g.toast(), "image_input") || g.m.comp.Value() != "" {
		t.Fatalf("gated paste: %q %q", g.toast(), g.m.comp.Value())
	}
}
