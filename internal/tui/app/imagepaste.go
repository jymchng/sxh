package app

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/composer"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// Image paste (COMP-10), as Claude Code 2.1.337 (chat:imagePaste, bundle
// fa and vJe): Ctrl+V reads an image from the system clipboard and puts
// it in the draft as an `[Image #N]` chip; a pasted path of an image
// file does the same. The prompt's images are sent with it (turn.submit
// image blocks, daemon feature image_input).
//
// The clipboard is read with the desktop's tool: wl-paste on Wayland,
// xclip on X11, osascript on macOS, PowerShell under WSL (OSC 52 cannot
// read images).

// Claude Code's notices of a failed image paste.
const (
	imageNoneText   = "No image found in clipboard"
	imageFailedText = "Couldn't read an image from the clipboard"
)

// imageToolText is the notice when the clipboard tool is missing.
func imageToolText(tool string) string {
	return "No image read. Install " + tool + " to paste images"
}

// errNoClipboardImage: the clipboard holds no image.
var errNoClipboardImage = errors.New("no image in the clipboard")

// missingToolError: the tool that reads the clipboard is not installed.
type missingToolError struct{ tool string }

func (e missingToolError) Error() string { return e.tool + " is not installed" }

// imageReadLimit bounds a pasted image (the daemon's upload limit).
const imageReadLimit = 32 << 20

// readClipboardImage reads the clipboard's image (tests replace it).
var readClipboardImage = systemClipboardImage

type imagePasteMsg struct {
	data []byte
	err  error
	// question is the question interaction whose "Type something else"
	// field takes the image ("" = the draft).
	question string
}

type imagePasteState struct {
	// byText holds the images of a prompt from Enter until it is sent
	// (prompts are queued and sent by their text).
	byText map[string][]composer.Image
}

func imagePasteUI(m *Model) *imagePasteState { return feature[imagePasteState](m, "image_paste") }

// pasteImage is chat:imagePaste.
func (m *Model) pasteImage() tea.Cmd {
	if !m.gate(string(daemonlink.GateImageInput)) {
		return m.unavailable("image paste", string(daemonlink.GateImageInput))
	}
	if m.comp.Disabled() != "" {
		return nil
	}
	return m.readImage("")
}

// readImage reads the clipboard's image for the draft, or for question
// interaction question's field.
func (m *Model) readImage(question string) tea.Cmd {
	ctx := m.ctx
	return func() tea.Msg {
		cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		data, err := readClipboardImage(cctx)
		return imagePasteMsg{data: data, err: err, question: question}
	}
}

// imagePasted puts a read image in the draft, or says why there is none.
func (m *Model) imagePasted(msg imagePasteMsg) tea.Cmd {
	if msg.err == nil && m.s.HasOlder() {
		// The image's number follows the session's highest one: the
		// older prompts are read first (PERF-HIST-06).
		return m.whenHistory(func(m *Model) tea.Cmd { return m.imagePasted(msg) })
	}
	var missing missingToolError
	switch {
	case errors.As(msg.err, &missing):
		m.toasts.Show(imageToolText(missing.tool), m.now, 5*time.Second)
	case errors.Is(msg.err, errNoClipboardImage):
		m.toasts.Show(imageNoneText, m.now, 4*time.Second)
	case msg.err != nil:
		m.toasts.Show(imageFailedText, m.now, 4*time.Second)
	case msg.question != "":
		p, _ := m.dlg.Get(dialogs.QuestionID(msg.question)).(*dialogs.QuestionPane)
		mt := imageMediaType(msg.data)
		switch {
		case p == nil || !p.AcceptsImage():
		case mt == "" || len(msg.data) > imageReadLimit:
			m.toasts.Show(imageNoneText, m.now, 4*time.Second)
		default:
			m.comp.EnsureImageBase(transcriptImageMax(m.s))
			p.AddImage(m.comp.NextImageNumber(), mt, msg.data)
		}
	default:
		if !m.addImage(msg.data) {
			m.toasts.Show(imageNoneText, m.now, 4*time.Second)
		}
	}
	return nil
}

// addImage adds image bytes to the draft as a chip (false when they are
// not a PNG, JPEG, GIF or WebP image, or too large).
func (m *Model) addImage(data []byte) bool {
	mt := imageMediaType(data)
	if mt == "" || len(data) > imageReadLimit {
		return false
	}
	m.comp.EnsureImageBase(transcriptImageMax(m.s))
	m.comp.AddImage(mt, data)
	return true
}

var imageChipRE = regexp.MustCompile(`\[Image #(\d+)\]`)

// transcriptImageMax is the highest image number the session's prompts
// show, so a new image gets a number of its own.
func transcriptImageMax(s *state.Session) int {
	n := 0
	for _, it := range s.Items() {
		if it.Type != state.ItemUser {
			continue
		}
		for _, mt := range imageChipRE.FindAllStringSubmatch(it.Text(), -1) {
			if v, err := strconv.Atoi(mt[1]); err == nil && v > n {
				n = v
			}
		}
	}
	return n
}

// imageMediaType detects PNG, JPEG, GIF and WebP by their first bytes.
func imageMediaType(b []byte) string {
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

// imagePathRE is Claude Code's test of a pasted image path (dBe).
var imagePathRE = regexp.MustCompile(`(?i)\.(png|jpe?g|gif|webp)$`)

// pastedImagePath returns the image file a pasted text names: one
// absolute path (quoted or with escaped spaces, as terminals paste a
// dropped file) ending in an image extension. "" for anything else.
func pastedImagePath(text string) string {
	p := strings.TrimSpace(text)
	if p == "" || strings.ContainsAny(p, "\r\n") {
		return ""
	}
	if len(p) >= 2 && (p[0] == '"' && p[len(p)-1] == '"' || p[0] == '\'' && p[len(p)-1] == '\'') {
		p = p[1 : len(p)-1]
	} else {
		p = regexp.MustCompile(`\\(.)`).ReplaceAllString(p, "$1")
	}
	if !imagePathRE.MatchString(p) || !filepath.IsAbs(p) {
		return ""
	}
	return p
}

// pasteImagePath handles a paste that is the path of an image file: the
// image joins the draft as a chip. false leaves the paste to the
// composer (not a path, no such file, not an image).
func (m *Model) pasteImagePath(text string) (bool, tea.Cmd) {
	if !m.gate(string(daemonlink.GateImageInput)) || m.comp.Disabled() != "" {
		return false, nil
	}
	p := pastedImagePath(text)
	if p == "" {
		return false, nil
	}
	st, err := os.Stat(p)
	if err != nil || st.IsDir() || st.Size() > imageReadLimit {
		return false, nil
	}
	data, err := os.ReadFile(p)
	if err != nil || imageMediaType(data) == "" {
		return false, nil
	}
	if m.s.HasOlder() {
		// Numbered after the older prompts' images (PERF-HIST-06).
		return true, m.whenHistory(func(m *Model) tea.Cmd { m.addImage(data); return nil })
	}
	return m.addImage(data), nil
}

// rememberImages keeps the images of a prompt until it is sent.
func (m *Model) rememberImages(text string, images []composer.Image) {
	if len(images) == 0 {
		return
	}
	st := imagePasteUI(m)
	if st.byText == nil {
		st.byText = map[string][]composer.Image{}
	}
	st.byText[text] = images
}

// takeImages returns the images of a prompt about to be sent.
func (m *Model) takeImages(text string) []daemonlink.SubmitImage {
	st := imagePasteUI(m)
	images := st.byText[text]
	delete(st.byText, text)
	var out []daemonlink.SubmitImage
	for _, im := range images {
		out = append(out, daemonlink.SubmitImage{MediaType: im.MediaType, Data: im.Data})
	}
	return out
}

// systemClipboardImage reads the clipboard's image with the desktop's
// tool.
func systemClipboardImage(ctx context.Context) ([]byte, error) {
	run := func(name string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, name, args...)
		var out bytes.Buffer
		cmd.Stdout = &out
		err := cmd.Run()
		return out.Bytes(), err
	}
	has := func(tool string) bool { _, err := exec.LookPath(tool); return err == nil }
	pick := func(types string) string {
		for _, want := range []string{"image/png", "image/jpeg", "image/webp", "image/gif"} {
			for _, t := range strings.Fields(types) {
				if t == want {
					return want
				}
			}
		}
		return ""
	}
	switch {
	case runtime.GOOS == "darwin":
		if has("pngpaste") {
			if out, err := run("pngpaste", "-"); err == nil && len(out) > 0 {
				return out, nil
			}
		}
		// Claude Code's own way: AppleScript writes the PNG to a file.
		if _, err := run("osascript", "-e", "the clipboard as «class PNGf»"); err != nil {
			return nil, errNoClipboardImage
		}
		dir, err := os.MkdirTemp("", "sxh-paste-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(dir)
		file := filepath.Join(dir, "image.png")
		script := `set png_data to (the clipboard as «class PNGf»)
set fp to open for access POSIX file "` + file + `" with write permission
write png_data to fp
close access fp`
		if _, err := run("osascript", "-e", script); err != nil {
			return nil, err
		}
		return os.ReadFile(file)
	case isWSL():
		if !has("powershell.exe") {
			return nil, errNoClipboardImage
		}
		out, err := run("powershell.exe", "-NoProfile", "-Command",
			"Add-Type -AssemblyName System.Windows.Forms; $i=[Windows.Forms.Clipboard]::GetImage(); if($i -eq $null){exit 3}; $m=New-Object IO.MemoryStream; $i.Save($m,[Drawing.Imaging.ImageFormat]::Png); [Convert]::ToBase64String($m.ToArray())")
		var ee *exec.ExitError
		if errors.As(err, &ee) && ee.ExitCode() == 3 {
			return nil, errNoClipboardImage
		}
		if err != nil {
			return nil, err
		}
		return decodeBase64(strings.TrimSpace(string(out)))
	case os.Getenv("WAYLAND_DISPLAY") != "":
		if !has("wl-paste") {
			return nil, missingToolError{"wl-clipboard"}
		}
		types, err := run("wl-paste", "--list-types")
		if err != nil {
			return nil, errNoClipboardImage // "Nothing is copied"
		}
		t := pick(string(types))
		if t == "" {
			return nil, errNoClipboardImage
		}
		return run("wl-paste", "--type", t)
	case os.Getenv("DISPLAY") != "":
		if !has("xclip") {
			return nil, missingToolError{"xclip"}
		}
		types, err := run("xclip", "-selection", "clipboard", "-t", "TARGETS", "-o")
		if err != nil {
			return nil, errNoClipboardImage
		}
		t := pick(string(types))
		if t == "" {
			return nil, errNoClipboardImage
		}
		return run("xclip", "-selection", "clipboard", "-t", t, "-o")
	}
	return nil, errNoClipboardImage
}

func decodeBase64(s string) ([]byte, error) { return base64.StdEncoding.DecodeString(s) }

func isWSL() bool {
	if runtime.GOOS != "linux" {
		return false
	}
	if os.Getenv("WSL_DISTRO_NAME") != "" {
		return true
	}
	b, err := os.ReadFile("/proc/version")
	return err == nil && strings.Contains(strings.ToLower(string(b)), "microsoft")
}

func init() {
	RegisterActionHandler(keymap.ComposerPasteImage, func(m *Model, _ string) tea.Cmd { return m.pasteImage() })
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(dialogs.QuestionPasteImageIntent); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			return m.readImage(msg.(dialogs.QuestionPasteImageIntent).InteractionID)
		}
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(imagePasteMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.imagePasted(msg.(imagePasteMsg)) }
		}
		return nil
	})
}
