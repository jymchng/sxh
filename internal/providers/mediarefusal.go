package providers

import (
	"regexp"
	"strconv"
	"strings"
)

// MediaRefusal is an API refusal of a picture or a document of the
// request, as Claude Code 2.1.337 classifies it (`IRa`, `gVo`) before
// it removes the block and sends the request again
// ("retry:media-strip", D345-07; the retry itself is the agent loop's).
type MediaRefusal struct {
	// Kind is MediaImage or MediaDocument.
	Kind string
	// Located: the error names the block: messages[MessageIdx]
	// .content[ContentIdx], and inside a tool result
	// .tool_result.content[NestedIdx] when Nested is true. The indexes
	// count the request's messages as they were sent. Without a
	// location Claude Code removes the newest blocks of the kind.
	Located    bool
	MessageIdx int
	ContentIdx int
	Nested     bool
	NestedIdx  int
	// Budget: the request carried too much media ("too much media").
	Budget bool
	// UnsupportedByModel: the model reads no PDFs, or no images.
	UnsupportedByModel bool
	// Reason is the API's message.
	Reason string
}

// Media kinds of a MediaRefusal.
const (
	MediaImage    = "image"
	MediaDocument = "document"
)

var mediaPathRe = regexp.MustCompile(`messages[.\[](\d+)[\].]+content[.\[](\d+)[\].]+(?:tool_result[.\[]content[.\[](\d+)[\].]+)?(image|document|pdf)`)

// Claude Code's phrase lists (2.1.337 `Tr`, `jt`, `Cr`).
var (
	imageRefusalPhrases = []string{
		"could not process image", "image exceeds", "image dimensions exceed",
		"image does not match the provided media type", "image cannot be empty", "exceeds api limit",
		"images exceed the api limit", "unable to resize image", "unable to compress image", "image file is empty",
	}
	noPDFPhrases           = []string{"does not support pdf input", "does not support pdfs"}
	documentRefusalPhrases = append([]string{
		"could not process pdf", "pdf pages", "the pdf specified was not valid",
		"the pdf specified is password protected", "pdf cannot be empty",
	}, append(noPDFPhrases, "too much media")...)
)

// ClassifyMediaRefusal reports whether err is the API refusing a
// picture or a document of the request (an HTTP 400, 413 or 422 of the
// provider), and which one.
func ClassifyMediaRefusal(err error) (MediaRefusal, bool) {
	pe, ok := AsError(err)
	if !ok || pe.Stream {
		return MediaRefusal{}, false
	}
	switch pe.StatusCode {
	case 400, 413, 422:
	default:
		return MediaRefusal{}, false
	}
	reason := jsonMessage(pe.raw())
	if reason == "" {
		reason = pe.raw()
	}
	if refusesImages(reason) {
		return MediaRefusal{Kind: MediaImage, UnsupportedByModel: true, Reason: reason}, true
	}
	m, ok := classifyMediaText(reason)
	if !ok {
		// The path may be outside the message (error.details).
		if m, ok = classifyMediaText(pe.raw()); !ok {
			return MediaRefusal{}, false
		}
	}
	m.Reason = reason
	return m, true
}

// RefusesMedia reports whether the body of an error answer refuses a
// picture or a document (ClassifyMediaRefusal before the error exists).
func RefusesMedia(body []byte) bool {
	raw := string(body)
	if refusesImages(jsonMessage(raw)) {
		return true
	}
	_, ok := classifyMediaText(raw)
	return ok
}

func classifyMediaText(text string) (MediaRefusal, bool) {
	lower := strings.ToLower(text)
	contains := func(list []string) bool {
		for _, p := range list {
			if strings.Contains(lower, p) {
				return true
			}
		}
		return false
	}
	m := MediaRefusal{Budget: strings.Contains(lower, "too much media"), UnsupportedByModel: contains(noPDFPhrases)}
	if g := mediaPathRe.FindStringSubmatch(text); g != nil {
		m.Located = true
		m.MessageIdx, _ = strconv.Atoi(g[1])
		m.ContentIdx, _ = strconv.Atoi(g[2])
		if g[3] != "" {
			m.Nested = true
			m.NestedIdx, _ = strconv.Atoi(g[3])
		}
		m.Kind = MediaDocument
		if g[4] == "image" {
			m.Kind = MediaImage
		}
		return m, true
	}
	switch {
	case contains(imageRefusalPhrases):
		m.Kind = MediaImage
	case contains(documentRefusalPhrases):
		m.Kind = MediaDocument
	default:
		return MediaRefusal{}, false
	}
	return m, true
}

// MediaRemovedText is Claude Code's notice for a picture or document
// that was removed after the API refused it (2.1.337 `Jxe`): the text
// of the API error message the user reads. interactive selects the
// ending for a session at the terminal.
func MediaRemovedText(kind string, interactive bool) string {
	what := "an image"
	if kind == MediaDocument {
		what = "a document"
	}
	end := "Re-read the file with a different approach if you still need it."
	if interactive {
		end = "Double press esc to edit your message, or re-read the file if you still need it."
	}
	return APIErrorPrefix + ": " + what + " in the conversation could not be processed and was removed. " + end
}
