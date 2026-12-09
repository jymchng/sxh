package dialogs

import (
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Images in the "Type something else" field, as Claude Code 2.1.339's
// input option: Ctrl+V pastes an image into the focused field (the app
// reads the clipboard and calls AddImage); the field shows the images'
// `[Image #N]` chips on a row below the text with `(↓ to select)`. Down
// selects the chips (Claude Code's Attachments context): → and ← move
// between them, Backspace or Delete removes one, Down or Esc goes back to
// the text, each hint on the row (`→ to next · ← to prev · backspace to
// remove · esc to cancel`). Backspace on an empty field removes the last
// image. The answer carries every pasted image (feature
// question_images); the model gets them after the answer's text.

// QuestionPasteImageIntent asks the app to read the clipboard's image
// into the focused field of the question pane.
type QuestionPasteImageIntent struct{ InteractionID string }

func init() {
	keymap.RegisterBinding(keymap.Binding{Context: keymap.Question, Keys: "ctrl+v", Action: keymap.ComposerPasteImage})
}

// QuestionImage is one image pasted into the dialog.
type QuestionImage struct {
	N         int
	MediaType string
	Data      []byte
}

// AcceptsImage reports whether a pasted image goes to this pane: its
// "Type something else" field has the focus.
func (p *QuestionPane) AcceptsImage() bool {
	return !p.sent && p.o.CanAnswer && p.o.Images && p.onOther() && !p.noting
}

// AddImage puts image n in the focused field.
func (p *QuestionPane) AddImage(n int, mediaType string, data []byte) {
	if p.imgs == nil {
		p.imgs = make([][]QuestionImage, len(p.qs))
	}
	p.imgs[p.tab] = append(p.imgs[p.tab], QuestionImage{N: n, MediaType: mediaType, Data: data})
	p.notice = ""
}

// images of question i.
func (p *QuestionPane) images(i int) []QuestionImage {
	if p.imgs == nil || i >= len(p.imgs) {
		return nil
	}
	return p.imgs[i]
}

func (p *QuestionPane) allImages() []QuestionImage {
	var out []QuestionImage
	for i := range p.qs {
		out = append(out, p.images(i)...)
	}
	return out
}

// imagesSelected: the chips of the focused field have the keys.
func (p *QuestionPane) imagesSelected() bool {
	return p.imgSel && p.onOther() && len(p.images(p.tab)) > 0
}

// removeImage drops image k of the current question.
func (p *QuestionPane) removeImage(k int) {
	ims := p.imgs[p.tab]
	p.imgs[p.tab] = append(ims[:k:k], ims[k+1:]...)
}

// imageAction applies Claude Code's Attachments actions, and Down that
// selects the chips.
func (p *QuestionPane) imageAction(a keymap.Action, key string) (bool, tea.Cmd) {
	if a == keymap.ComposerPasteImage {
		if !p.AcceptsImage() {
			return true, nil
		}
		return true, intent(QuestionPasteImageIntent{InteractionID: p.iid})
	}
	if !p.onOther() || p.noting {
		p.imgSel = false
		return false, nil
	}
	ims := p.images(p.tab)
	if !p.imagesSelected() {
		if a == keymap.SelectNext && key == "down" && len(ims) > 0 {
			p.imgSel, p.imgIdx = true, 0
			return true, nil
		}
		return false, nil
	}
	switch a {
	case keymap.AttachmentsNext:
		if len(ims) > 1 {
			p.imgIdx = (p.imgIdx + 1) % len(ims)
		}
	case keymap.AttachmentsPrevious:
		if len(ims) > 1 {
			p.imgIdx = (p.imgIdx - 1 + len(ims)) % len(ims)
		}
	case keymap.AttachmentsRemove:
		p.removeImage(min(p.imgIdx, len(ims)-1))
		if len(ims) <= 1 {
			p.imgSel = false
		} else {
			p.imgIdx = min(p.imgIdx, len(ims)-2)
		}
	case keymap.AttachmentsExit:
		p.imgSel = false
	default:
		return true, nil // the chips hold the keys
	}
	return true, nil
}

// imageKey: Backspace or Delete on an empty field removes the last image
// (Claude Code's attachments:remove while the text is empty).
func (p *QuestionPane) imageKey(msg tea.KeyPressMsg) bool {
	if p.imagesSelected() {
		return true
	}
	ims := p.images(p.tab)
	if len(ims) == 0 || p.other[p.tab] != "" {
		return false
	}
	switch msg.String() {
	case "backspace", "delete":
		p.removeImage(len(ims) - 1)
		return true
	}
	return false
}

// otherRowView is the "Type something else" row and, with images, the
// row of their chips.
func (p *QuestionPane) otherRowView(env Env, w int) []string {
	lines := p.otherRowText(env, w)
	ims := p.images(p.tab)
	if len(ims) == 0 {
		return lines
	}
	th := env.Theme
	// The text column of the row (otherRowText's iw).
	indent := 2 + len(strconv.Itoa(p.otherRow(p.tab)+1)) + 2
	if p.qs[p.tab].MultiSelect {
		indent += 4
	}
	sel := p.imagesSelected()
	inv := th.Spec(theme.Text)
	inv.Reverse = true
	var parts []string
	for k, im := range ims {
		chip := "[Image #" + strconv.Itoa(im.N) + "]"
		if sel && k == p.imgIdx {
			chip = inv.Render(chip)
		}
		parts = append(parts, chip)
	}
	var hint string
	switch {
	case sel:
		var hs []string
		if len(ims) > 1 {
			hs = append(hs, "→ to next", "← to prev")
		}
		hs = append(hs, "backspace to remove", "esc to cancel")
		hint = strings.Join(hs, " · ")
	case p.onOther():
		hint = "(↓ to select)"
	}
	row := strings.Repeat(" ", indent) + strings.Join(parts, " ")
	if hint != "" {
		row += " " + th.Render(theme.Subtle, hint)
	}
	return append(lines, term.Truncate(row, w))
}
