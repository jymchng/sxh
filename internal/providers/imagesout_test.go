package providers

import "testing"

// TestLeaveOutImages: which images a model gets after one refused them
// (Claude Code 2.1.354, captures cc-2.1.354/image-refusing-model).
func TestLeaveOutImages(t *testing.T) {
	img := func(d string) ContentBlock { return ImageBlock{MediaType: "image/png", Data: d} }
	tool := func(id string) Message {
		return Message{Role: RoleTool, Blocks: []ContentBlock{ToolResultBlock{CallID: id, Parts: []ResultPart{{Type: "image", MediaType: "image/png", Data: id}}}}}
	}
	seen := Message{Role: RoleAssistant, Blocks: []ContentBlock{TextBlock{Text: "seen"}}}
	refusedAt := tool("t2")
	refusedAt.ImagesRefusedBy = "blind"
	blind := Message{Role: RoleAssistant, Blocks: []ContentBlock{TextBlock{Text: "?"}}, ImagesLeftOutFor: "blind"}
	msgs := []Message{
		{Role: RoleUser, Blocks: []ContentBlock{img("u1")}}, seen, tool("t1"), seen,
		refusedAt, blind,
		{Role: RoleUser, Blocks: []ContentBlock{TextBlock{Text: "x"}, img("u2")}}, blind,
		tool("t3"),
	}
	// of names what stands at each image's place.
	of := func(ms []Message) (out []string) {
		for _, m := range ms {
			for _, b := range m.Blocks {
				text := ""
				switch b := b.(type) {
				case ImageBlock:
					out = append(out, b.Data)
				case TextBlock:
					text = b.Text
				case ToolResultBlock:
					if text = b.Parts[0].Text; text == "" {
						out = append(out, b.Parts[0].Data)
					}
				}
				switch text {
				case ImageRefusedText, "<system-reminder>\n" + ImageRefusedText + "\n</system-reminder>":
					out = append(out, "-")
				case ImageUnseenText:
					out = append(out, "unseen")
				}
			}
		}
		return out
	}
	same := func(name string, got []string, want ...string) {
		t.Helper()
		if len(got) != len(want) {
			t.Fatalf("%s: %q, want %q", name, got, want)
		}
		for i := range got {
			if got[i] != want[i] {
				t.Fatalf("%s: %q, want %q", name, got, want)
			}
		}
	}
	got, out := LeaveOutImages(msgs, "blind")
	same("the model that refused", of(got), "-", "-", "-", "-", "-")
	if !out {
		t.Error("nothing reported as left out")
	}
	got, out = LeaveOutImages(msgs, "other")
	same("another model", of(got), "u1", "t1", "unseen", "u2", "t3")
	if out {
		t.Error("images reported as left out for a model that takes them")
	}
	same("the conversation itself", of(msgs), "u1", "t1", "t2", "u2", "t3")
	if got, out := LeaveOutImages(msgs[6:], "blind"); out || of(got)[0] != "u2" {
		t.Error("the refusal outlives the messages before a compaction")
	}
}
