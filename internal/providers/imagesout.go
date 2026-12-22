package providers

import "regexp"

// A model that takes no images refuses every request with one
// ("<model> does not support image input."). Claude Code 2.1.354
// (D354-63; captures cc-2.1.354/image-refusing-model) then leaves the
// images out of its requests to that model:
//
//   - each is replaced, in place, by a text; the conversation keeps them;
//   - another model gets the images of prompts again. A tool's image that
//     no model was shown stays out: it says to call the tool again;
//   - a compaction forgets the refusal with the messages before it.
//
// The conversation carries what is needed: the message the refusal came
// after names the model (Message.ImagesRefusedBy), and a reply to a
// request without its images says so (Message.ImagesLeftOutFor).

const (
	// ImageRefusedText replaces an image in a request to a model that
	// refused images.
	ImageRefusedText = "[Image removed: this model does not accept images, so reading it again, or any other image or screenshot, shows this same note. Tell the user that you cannot see it. This is not a problem with the file. If you know its path, extract its text with a shell command, such as pdftotext for a PDF or an OCR tool for a picture.]"
	// ImageUnseenText replaces a tool's image that only a model without
	// image input was asked about, in a request to another model.
	ImageUnseenText = "[Image removed: the model in use at the time did not accept images. To see it, call the tool again, or ask the user to send it again.]"
	// ModelNoImagesText is the notice the user reads.
	ModelNoImagesText = APIErrorPrefix + ": This model can\u2019t read images. Switch models to use them."
)

// noImagesRe is the API's refusal of any image by a model (Claude Code
// 2.1.354's pattern; it matches the whole message).
var noImagesRe = regexp.MustCompile(`^('?)[^\s']{1,200}('?) does not support (?:image input|images)\.$`)

func refusesImages(text string) bool {
	g := noImagesRe.FindStringSubmatch(text)
	return g != nil && g[1] == g[2]
}

// LeaveOutImages is msgs as they go to model: without the images when
// the model refused them earlier in msgs (out is true when some were
// left out for that), and without the tool images no model was shown.
// msgs and its blocks are not changed.
func LeaveOutImages(msgs []Message, model string) (_ []Message, out bool) {
	refused := false
	for _, m := range msgs {
		refused = refused || m.ImagesRefusedBy != "" && m.ImagesRefusedBy == model
	}
	return withoutImages(msgs, refused)
}

// WithoutImages is msgs with every image left out, for a model that just
// refused them; out is false when there was none.
func WithoutImages(msgs []Message) (_ []Message, out bool) { return withoutImages(msgs, true) }

func withoutImages(msgs []Message, all bool) (_ []Message, out bool) {
	copied := false
	set := func(i int, blocks []ContentBlock) {
		if !copied {
			msgs, copied = append([]Message(nil), msgs...), true
		}
		msgs[i].Blocks = blocks
	}
	// unseen: the next reply was given without the images.
	unseen := false
	for i := len(msgs) - 1; i >= 0; i-- {
		m := msgs[i]
		if m.Role == RoleAssistant {
			unseen = m.ImagesLeftOutFor != ""
			continue
		}
		if !all && !unseen {
			continue
		}
		var blocks []ContentBlock
		for bi, b := range m.Blocks {
			var nb ContentBlock
			switch tb := b.(type) {
			case ImageBlock:
				if all {
					nb = TextBlock{Text: "<system-reminder>\n" + ImageRefusedText + "\n</system-reminder>"}
				}
			case ToolResultBlock:
				var parts []ResultPart
				for pi, p := range tb.Parts {
					if p.Type != MediaImage {
						continue
					}
					if parts == nil {
						parts = append([]ResultPart(nil), tb.Parts...)
					}
					text := ImageUnseenText
					if all {
						text = ImageRefusedText
					}
					parts[pi] = ResultPart{Type: "text", Text: text}
				}
				if parts != nil {
					tb.Parts = parts
					nb = tb
				}
			}
			if nb == nil {
				continue
			}
			if blocks == nil {
				blocks = append([]ContentBlock(nil), m.Blocks...)
			}
			blocks[bi] = nb
			out = out || all
		}
		if blocks != nil {
			set(i, blocks)
		}
	}
	return msgs, out
}
