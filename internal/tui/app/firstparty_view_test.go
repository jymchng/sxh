package app

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/charmbracelet/colorprofile"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// firstPartyFixture is a session on a provider with this base URL, on a
// screen of 120 by 40.
func firstPartyFixture(t *testing.T, baseURL string, env map[string]string) *fixture {
	t.Helper()
	scrollEnv(t, env)
	was := ccEnvLookup
	ccEnvLookup = func(k string) (string, bool) { v, ok := env[k]; return v, ok }
	t.Cleanup(func() { ccEnvLookup = was })
	f := newFixtureWith(t, fixtureOpts{opts: func(o *Options) {
		o.Term.Mouse, o.Term.MouseClicks, o.Term.Profile = true, true, colorprofile.TrueColor
	}})
	var l modelList
	if err := json.Unmarshal([]byte(fmt.Sprintf(`{"default":{"provider":"claude"},"providers":[{"name":"claude","type":"anthropic","base_url":%q}]}`, baseURL)), &l); err != nil {
		t.Fatal(err)
	}
	f.m.noteProviders(l)
	f.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	return f
}

func (f *fixture) findRow(part string) int {
	f.t.Helper()
	for i, l := range strings.Split(f.screen(), "\n") {
		if strings.Contains(l, part) {
			return i
		}
	}
	f.t.Fatalf("no row with %q:\n%s", part, f.screen())
	return -1
}

// D354-22: wide code scrolls sideways under the mouse on Anthropic's own
// API; it wraps on another endpoint and with
// CLAUDE_CODE_HORIZONTAL_SCROLL=0, and 1 does not turn it on.
func TestSidewaysScrolling(t *testing.T) {
	long := strings.Repeat("0123456789", 14) + "END"
	reply := func(f *fixture) {
		ev := f.ev("message.created", map[string]any{"item_id": "a1", "type": state.ItemAssistant})
		ev.Item = item("a1", "T1", state.ItemAssistant, 2, map[string]any{"text": "```\n" + long + "\n```"})
		f.emit(ev)
	}
	const vendor, other = "https://api.anthropic.com", "http://127.0.0.1:4000"
	for _, c := range []struct {
		url, env string
		on       bool
	}{{vendor, "", true}, {vendor, "0", false}, {other, "", false}, {other, "1", false}} {
		f := firstPartyFixture(t, c.url, map[string]string{"CLAUDE_CODE_HORIZONTAL_SCROLL": c.env})
		reply(f)
		if on := !strings.Contains(f.screen(), "END"); on != c.on {
			t.Fatalf("%s %q: cut %v, want %v\n%s", c.url, c.env, on, c.on, f.screen())
		}
	}
	f := firstPartyFixture(t, vendor, nil)
	reply(f)
	y := f.findRow("0123456789")
	for range 10 {
		f.send(tea.MouseWheelMsg{X: 5, Y: y, Button: tea.MouseWheelRight})
	}
	if !strings.Contains(f.screen(), "END") {
		t.Fatalf("scrolled right:\n%s", f.screen())
	}
	for range 10 {
		f.send(tea.MouseWheelMsg{X: 5, Y: y, Button: tea.MouseWheelUp, Mod: tea.ModShift})
	}
	if strings.Contains(f.screen(), "END") {
		t.Fatalf("scrolled back with Shift:\n%s", f.screen())
	}
	f.checkFrame()
}

// D354-23: image thumbnails in iTerm2 3.7.9 and later: on Anthropic's own
// API, or anywhere with CLAUDE_CODE_IMAGE_THUMBNAILS=1; a click shows the
// picture large and small again, and the picture follows its blank cells
// into the output.
func TestImageThumbnails(t *testing.T) {
	path := filepath.Join(t.TempDir(), "p.png")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(file, image.NewGray(image.Rect(0, 0, 1000, 1000))); err != nil {
		t.Fatal(err)
	}
	_ = file.Close()
	prompt := func(f *fixture) {
		ev := f.ev("message.created", map[string]any{"item_id": "u1", "type": state.ItemUser})
		ev.Item = item("u1", "T1", state.ItemUser, 1, map[string]any{"text": "[Image #1] look", "images": []map[string]string{{"path": path}}})
		f.emit(ev)
	}
	const vendor, other = "https://api.anthropic.com", "http://127.0.0.1:4000"
	for _, c := range []struct {
		url, env, term, sty string
		on                  bool
	}{
		{vendor, "", "iTerm2 3.7.9", "", true}, {vendor, "", "iTerm2 3.10.0beta1", "", true}, {vendor, "", "iTerm2 3.7.8", "", false},
		{vendor, "0", "iTerm2 3.7.9", "", false}, {vendor, "", "iTerm2 3.7.9", "1.pts", false}, {vendor, "", "ghostty 1.3", "", false},
		{other, "", "iTerm2 3.7.9", "", false}, {other, "1", "iTerm2 3.7.9", "", true},
	} {
		f := firstPartyFixture(t, c.url, map[string]string{"CLAUDE_CODE_IMAGE_THUMBNAILS": c.env, "STY": c.sty})
		f.send(tea.TerminalVersionMsg{Name: c.term})
		prompt(f)
		if on := strings.Contains(f.screen(), "\u2800"); on != c.on {
			t.Fatalf("%+v: %v\n%s", c, on, f.screen())
		}
	}
	f := firstPartyFixture(t, vendor, nil)
	f.send(tea.TerminalVersionMsg{Name: "iTerm2 3.7.9"})
	f.send(uv.CellSizeEvent{Width: 8, Height: 16})
	prompt(f)
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	hc := &hiddenCursorOutput{File: w}
	hc.on.Store(true)
	richUI(f.m).out = hc
	_ = f.m.drawView()
	y := f.findRow("Image #1]") // the prompt's own row
	click := func() {
		f.clock.Advance(1e9)
		f.m.now = f.clock.Now()
		f.send(tea.MouseClickMsg{X: 5, Y: y + 4, Button: tea.MouseLeft})
		f.send(tea.MouseReleaseMsg{X: 5, Y: y + 4, Button: tea.MouseLeft})
		_ = f.m.drawView()
	}
	if p := richUI(f.m).placed; len(p) != 1 || p[0].Cols != 16 || p[0].Rows != 8 {
		t.Fatalf("placed %+v\n%s", p, f.screen())
	}
	small := richUI(f.m).placed[0]
	click()
	if p := richUI(f.m).placed; len(p) != 1 || p[0].Rows <= 8 {
		t.Fatalf("large: %+v\n%s", p, f.screen())
	}
	click()
	if p := richUI(f.m).placed; len(p) != 1 || p[0] != small {
		t.Fatalf("small again: %+v", p)
	}
	f.checkFrame()

	// The image just put in the prompt shows above it, at the right, until
	// something is typed.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f.m.comp.AddImage("image/png", raw)
	_ = f.m.drawView()
	p := richUI(f.m).placed
	if n := len(p) - 1; n < 1 || p[n].X != 120-3-16 || p[n].Rows != 8 || p[n].Cols != 16 {
		t.Fatalf("preview %+v\n%s", p, f.screen())
	}
	f.checkFrame()
	f.typeText("x")
	_ = f.m.drawView()
	if p := richUI(f.m).placed; len(p) != 1 || p[0] != small {
		t.Fatalf("after typing: %+v", p)
	}

	// The output: after the frame's blank cells, and not after a write
	// that leaves them alone.
	for _, p := range []string{"x\u2800\x1b[?25h", "tick"} {
		if n, err := hc.Write([]byte(p)); err != nil || n != len(p) {
			t.Fatal(n, err)
		}
	}
	_ = w.Close()
	var got strings.Builder
	buf := make([]byte, 1<<16)
	for {
		n, err := r.Read(buf)
		got.Write(buf[:n])
		if err != nil {
			break
		}
	}
	data := richUI(f.m).thumbs.PNG(small)
	want := "x\u2800\x1b[?25l" + term.ITermImage(data, small.X, small.Y, 16, 8) + "tick"
	if got.String() != want || len(data) == 0 || !strings.Contains(want, base64.StdEncoding.EncodeToString(data)) {
		t.Fatalf("output %.200q", got.String())
	}
}
