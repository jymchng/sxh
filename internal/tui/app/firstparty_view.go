package app

import (
	"fmt"
	"github.com/sxh-io/sxh/internal/tui/state"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	uv "github.com/charmbracelet/ultraviolet"

	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// What Claude Code 2.1.354 shows in fullscreen "except on third-party
// providers": sideways scrolling of wide tables and code (D354-22) and
// image thumbnails in iTerm2 (D354-23). sxh follows the rule: they are on
// when the session's provider is Anthropic's own API.

// richView is the state of both.
type richView struct {
	// vendorAPI: the providers that call api.anthropic.com, and the
	// daemon's default provider (model.list).
	vendorAPI       map[string]bool
	anthropicWire   map[string]bool // the providers of type anthropic, gateways too
	defaultProvider string
	thumbs          *transcript.Thumbs
	placed          []transcript.Placement
	cellW, cellH    int
	notify          func()
	out             *hiddenCursorOutput
}

func richUI(m *Model) *richView { return feature[richView](m, "rich_view") }

// thumbReadyMsg: a picture was loaded; the frame is drawn again.
type thumbReadyMsg struct{}

func init() {
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case thumbReadyMsg:
			return func(*Model, tea.Msg) tea.Cmd { return nil }
		case uv.CellSizeEvent:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				s := msg.(uv.CellSizeEvent)
				richUI(m).cellW, richUI(m).cellH = s.Width, s.Height
				return nil
			}
		}
		return nil
	})
}

// noteProviders remembers which providers are Anthropic's own API.
func (m *Model) noteProviders(l modelList) {
	r := richUI(m)
	r.vendorAPI, r.defaultProvider = map[string]bool{}, l.Default.Provider
	r.anthropicWire = map[string]bool{}
	for _, p := range l.Providers {
		if p.Kind == "anthropic" {
			r.anthropicWire[p.Name] = true
			url, _ := baseURLRow(p.Name, p.Kind, p.BaseURL)
			r.vendorAPI[p.Name] = url == ""
		}
	}
}

// firstPartyAPI reports whether the session talks to Anthropic's own API.
func (m *Model) firstPartyAPI() bool {
	r := richUI(m)
	name := m.s.Info().Config["provider"]
	if name == "" {
		name = r.defaultProvider
	}
	return r.vendorAPI[name]
}

// ccEnvOff reports whether a switch is set to off ("0", "false", ...).
func (m *Model) ccEnvOff(name string) bool {
	v, _ := m.ccEnv(name)
	switch strings.ToLower(v) {
	case "0", "false", "no", "off":
		return true
	}
	return false
}

// sidewaysOn reports whether wide tables and code scroll sideways:
// CLAUDE_CODE_HORIZONTAL_SCROLL=0 wraps them. As in Claude Code, no value
// turns it on for another provider. Without a mouse nothing could scroll.
func (m *Model) sidewaysOn() bool {
	return m.o.Term.Mouse && !m.o.Term.Linear && m.firstPartyAPI() && !m.ccEnvOff("CLAUDE_CODE_HORIZONTAL_SCROLL")
}

// thumbsOn reports whether image thumbnails are drawn: in iTerm2, not
// inside tmux or screen, with colours. CLAUDE_CODE_IMAGE_THUMBNAILS=0
// turns them off; 1 turns them on for every provider (live, 2.1.354).
func (m *Model) thumbsOn() bool {
	t := m.o.Term
	if t.Linear || t.NoColor || t.InTmux || t.Profile < colorprofile.ANSI256 || scrollGetenv("STY") != "" ||
		m.ccEnvOff("CLAUDE_CODE_IMAGE_THUMBNAILS") || m.ccEnvTrue("CLAUDE_CODE_ALT_SCREEN_FULL_REPAINT") {
		return false
	}
	return term.ITermShowsImages(feature[xtversionState](m, "xtversion").name) &&
		(m.firstPartyAPI() || m.ccEnvTrue("CLAUDE_CODE_IMAGE_THUMBNAILS"))
}

// thumbs is the transcript's pictures (nil: none are drawn).
func (m *Model) thumbs() *transcript.Thumbs {
	if !m.thumbsOn() {
		return nil
	}
	r := richUI(m)
	if r.thumbs == nil {
		r.thumbs = transcript.NewThumbs(r.notify)
	}
	r.thumbs.SetScreen(m.h, r.cellW, r.cellH)
	return r.thumbs
}

// placeThumbs tells the output where the frame's pictures are.
func (m *Model) placeThumbs(frame []string) {
	r := richUI(m)
	t := m.thumbs()
	placed := t.Placements(frame)
	if len(placed) == 0 && len(r.placed) == 0 {
		return
	}
	r.placed = placed
	if r.out != nil {
		r.out.setPictures(t, placed)
	}
}

// previewOver draws the picture of the image chip the caret stands at,
// as just after a paste, over the last rows above the prompt: at the
// right, two columns in, a row free under it. Typing takes it away
// (Claude Code 2.1.354, captures cc-2.1.354/image-thumbnails).
func (m *Model) previewOver(upper []string, w int) []string {
	t := m.thumbs()
	if t == nil || m.dlg.Top() != nil {
		return upper
	}
	im, ok := m.comp.ImageAtCaret()
	if !ok {
		return upper
	}
	box := transcript.ThumbPreview(fmt.Sprintf("%s/%d/%d", m.sid(), im.N, len(im.Data)), im.Data, w, m.trOptions())
	top := len(upper) - 1 - len(box)
	if len(box) == 0 || top < 0 {
		return upper
	}
	left := w - 2 - term.Width(box[0])
	upper = slices.Clone(upper)
	for i, l := range box {
		row := ansi.Truncate(upper[top+i], left, "")
		upper[top+i] = row + "\x1b[m" + strings.Repeat(" ", left-term.Width(row)) + l
	}
	return upper
}

// thumbClick shows the picture under the click large, or small again.
func (m *Model) thumbClick(x, y int) bool {
	r := richUI(m)
	i := slices.IndexFunc(r.placed, func(p transcript.Placement) bool { return p.Contains(x, y) })
	if i < 0 || r.thumbs == nil {
		return false
	}
	r.thumbs.Toggle(r.placed[i].ID)
	return true
}

// wheelSideways scrolls the wide table or code block under the pointer:
// the wheel's sideways events, and the wheel with Shift held.
func (m *Model) wheelSideways(msg tea.MouseWheelMsg) bool {
	n := 0
	switch {
	case msg.Button == tea.MouseWheelLeft, msg.Button == tea.MouseWheelUp && msg.Mod.Contains(tea.ModShift):
		n = -1
	case msg.Button == tea.MouseWheelRight, msg.Button == tea.MouseWheelDown && msg.Mod.Contains(tea.ModShift):
		n = 1
	}
	return n != 0 && m.dlg.Top() == nil && m.inTranscriptRows(msg.Y) && m.tr.ScrollSideways(msg.Y, n)
}

// anthropicWire reports whether the session's provider speaks
// Anthropic's API (its own or a gateway's).
func (m *Model) anthropicWire() bool {
	r := richUI(m)
	name, _ := state.EffectiveModel(m.s)
	if name == "" {
		name = r.defaultProvider
	}
	return r.anthropicWire[name]
}
