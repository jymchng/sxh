package providers

import "testing"

// D345-07 (provider half): an API refusal of a picture or a document is
// classified as Claude Code does, with the block's place when the error
// names it.
func TestClassifyMediaRefusal(t *testing.T) {
	const url = "https://api.anthropic.com/v1/messages"
	cases := []struct {
		name   string
		status int
		msg    string
		want   MediaRefusal
		ok     bool
	}{
		{"located image", 400, "messages.3.content.1.image.source.base64.data: Image does not match the provided media type image/png",
			MediaRefusal{Kind: MediaImage, Located: true, MessageIdx: 3, ContentIdx: 1}, true},
		{"image in a tool result", 400, "messages.5.content.0.tool_result.content.2.image.source.base64: image exceeds 5 MB maximum",
			MediaRefusal{Kind: MediaImage, Located: true, MessageIdx: 5, ContentIdx: 0, Nested: true, NestedIdx: 2}, true},
		{"located pdf", 400, "messages[2].content[0].document.source: The PDF specified was not valid.",
			MediaRefusal{Kind: MediaDocument, Located: true, MessageIdx: 2, ContentIdx: 0}, true},
		{"image without a path", 400, "Could not process image", MediaRefusal{Kind: MediaImage}, true},
		{"pdf without a path", 400, "The PDF specified is password protected.", MediaRefusal{Kind: MediaDocument}, true},
		{"model without PDFs", 400, "This model does not support PDF input.", MediaRefusal{Kind: MediaDocument, UnsupportedByModel: true}, true},
		{"too much media", 400, "Too much media: 120 document pages + 10 images > 100", MediaRefusal{Kind: MediaDocument, Budget: true}, true},
		{"422", 422, "Could not process image", MediaRefusal{Kind: MediaImage}, true},
		{"model without images", 400, "claude-x does not support image input.", MediaRefusal{Kind: MediaImage, UnsupportedByModel: true}, true},
		{"model without images, quoted", 400, "'claude-x' does not support images.", MediaRefusal{Kind: MediaImage, UnsupportedByModel: true}, true},
		{"a sentence about images", 400, "The model claude-x does not support image input.", MediaRefusal{}, false},
		{"another 400", 400, "max_tokens: 99999 > 64000", MediaRefusal{}, false},
		{"a 500", 500, "Could not process image", MediaRefusal{}, false},
	}
	for _, c := range cases {
		err := refusal(t, url, c.status, anthropicBody("invalid_request_error", c.msg), nil)
		got, ok := ClassifyMediaRefusal(err)
		if ok != c.ok {
			t.Errorf("%s: ok = %v", c.name, ok)
			continue
		}
		if !ok {
			continue
		}
		if got.Reason != c.msg {
			t.Errorf("%s: reason %q", c.name, got.Reason)
		}
		got.Reason = ""
		if got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
	if _, ok := ClassifyMediaRefusal(nil); ok {
		t.Error("nil error classified")
	}
	if got, want := MediaRemovedText(MediaImage, true), "API Error: an image in the conversation could not be processed and was removed. Double press esc to edit your message, or re-read the file if you still need it."; got != want {
		t.Errorf("got %q", got)
	}
	if got, want := MediaRemovedText(MediaDocument, false), "API Error: a document in the conversation could not be processed and was removed. Re-read the file with a different approach if you still need it."; got != want {
		t.Errorf("got %q", got)
	}
}
