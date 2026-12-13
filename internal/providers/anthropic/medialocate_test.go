package anthropic

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

// D345-07: the indexes of a media refusal count the messages as they
// were sent; LocateMedia maps them onto the request's pictures and
// documents.
func TestLocateMedia(t *testing.T) {
	a := New(Options{Model: "claude-sonnet-4-5"})
	text := func(s string) providers.ContentBlock { return providers.TextBlock{Text: s} }
	req := providers.Request{Messages: []providers.Message{
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{text("look"), providers.ImageBlock{MediaType: "image/png", Data: "AAAA"}}},
		{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{providers.ToolUseBlock{CallID: "c1", Name: "Read"}, providers.ToolUseBlock{CallID: "c2", Name: "Read"}}},
		{Role: providers.RoleTool, Blocks: []providers.ContentBlock{
			providers.ToolResultBlock{CallID: "c1", Parts: []providers.ResultPart{{Type: "text", Text: "a picture"}, {Type: "image", MediaType: "image/png", Data: "BBBB"}}},
			providers.ToolResultBlock{CallID: "c2", Parts: []providers.ResultPart{{Type: "text", Text: " "}, {Type: "document", MediaType: "application/pdf", Data: "CCCC"}}},
		}},
		// Input taken at the tool round joins the message of the results.
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{text("and this"), providers.ImageBlock{MediaType: "image/png", Data: "DDDD"}}},
	}}
	for _, tc := range []struct {
		r    providers.MediaRefusal
		want int
		ok   bool
	}{
		{providers.MediaRefusal{Located: true, MessageIdx: 0, ContentIdx: 1}, 0, true},
		{providers.MediaRefusal{Located: true, MessageIdx: 2, ContentIdx: 0, Nested: true, NestedIdx: 1}, 1, true},
		// The blank text part is not sent: the document is the first block.
		{providers.MediaRefusal{Located: true, MessageIdx: 2, ContentIdx: 1, Nested: true, NestedIdx: 0}, 2, true},
		{providers.MediaRefusal{Located: true, MessageIdx: 2, ContentIdx: 3}, 3, true},
		{providers.MediaRefusal{Located: true, MessageIdx: 0, ContentIdx: 0}, 0, false}, // a text block
		{providers.MediaRefusal{Located: true, MessageIdx: 9, ContentIdx: 0}, 0, false},
		{providers.MediaRefusal{MessageIdx: 0, ContentIdx: 1}, 0, false},
	} {
		got, ok := a.LocateMedia(context.Background(), req, tc.r)
		if got != tc.want || ok != tc.ok {
			t.Errorf("LocateMedia(%+v) = %d, %v; want %d, %v", tc.r, got, ok, tc.want, tc.ok)
		}
	}
}
