package agent

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/providers"
)

type locator struct {
	providers.Provider
	n int
}

func (l locator) LocateMedia(context.Context, providers.Request, providers.MediaRefusal) (int, bool) {
	return l.n, true
}

// D345-07: which blocks a refusal removes, and the texts that replace
// them (Claude Code 2.1.346, capture cc-2.1.346/media).
func TestRefusedMedia(t *testing.T) {
	req := providers.Request{Messages: []providers.Message{
		{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.ImageBlock{Data: "one"}, providers.ImageBlock{Data: "two"}}},
		{Role: providers.RoleTool, Blocks: []providers.ContentBlock{providers.ToolResultBlock{CallID: "c", Parts: []providers.ResultPart{
			{Type: "document", Data: "pdf"}, {Type: "image", Data: "one"},
		}}}},
	}}
	ctx := context.Background()
	located := providers.MediaRefusal{Kind: providers.MediaImage, Located: true, Reason: "messages.1.content.2.image.source.base64.data: At least one of the image dimensions exceed max allowed size: 8000 pixels"}
	// The named block only.
	got := refusedMedia(ctx, locator{n: 1}, req, located)
	if len(got) != 1 || got[0].SHA256 != mediaHash("two") || got[0].Reason != "At least one of the image dimensions exceed max allowed size: 8000 pixels" {
		t.Fatalf("located: %+v", got)
	}
	// No location (or a provider that cannot tell): every block of the kind.
	got = refusedMedia(ctx, nil, req, located)
	if len(got) != 2 || got[0].SHA256 != mediaHash("one") || got[1].SHA256 != mediaHash("two") {
		t.Fatalf("all pictures: %+v", got)
	}
	got = refusedMedia(ctx, nil, req, providers.MediaRefusal{Kind: providers.MediaDocument, Reason: "The PDF specified was not valid."})
	if len(got) != 1 || got[0].Kind != providers.MediaDocument || got[0].SHA256 != mediaHash("pdf") {
		t.Fatalf("all documents: %+v", got)
	}
	if got := refusedMedia(ctx, nil, providers.Request{}, located); got != nil {
		t.Fatalf("no media: %+v", got)
	}
	if got, want := MediaRemovedBlockText(providers.MediaDocument, "The PDF specified was not valid."),
		"[Document removed: the API could not process this document (The PDF specified was not valid.). Do not retry reading it. If you need to inspect it, use a shell command instead.]"; got != want {
		t.Fatalf("document text:\n got %q\nwant %q", got, want)
	}
}
