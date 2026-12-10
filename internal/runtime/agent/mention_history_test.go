package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
)

// COMP-17: a prompt's "@" mentions go to the model as Claude Code 2.1.339
// sends them (captured 2026-12-10): the first reminder a user message of
// its own; the others and the mentioned images (in mention order) in the
// next one before the prompt, a reminder followed by text ending in a
// newline; the notes a system message after the prompt.
func TestHistoryMentionLayout(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"text":           "z9 @src/sub @pic.png @a.txt",
		"attachments":    []string{"CALLED-LS", "RESULT-LS", "CALLED-PIC", "CALLED-A", "RESULT-A"},
		"mention_images": []map[string]any{{"media_type": "image/png", "data": "UE5H", "at": 3}},
		"mention_notes":  []string{"NOTE-HUGE", "NOTE-AGENT"},
	})
	it, err := conversation.New("s", "t", conversation.UserMessage, raw)
	if err != nil {
		t.Fatal(err)
	}
	msgs := HistoryToMessages([]conversation.Item{*it})
	var got []string
	for _, m := range msgs {
		var bs []string
		for _, b := range m.Blocks {
			switch b := b.(type) {
			case providers.TextBlock:
				bs = append(bs, b.Text)
			case providers.ImageBlock:
				bs = append(bs, "<image>")
			}
		}
		got = append(got, string(m.Role)+":"+strings.Join(bs, "|"))
	}
	want := []string{
		"user:CALLED-LS",
		"user:RESULT-LS\n|CALLED-PIC|<image>|CALLED-A\n|RESULT-A\n|z9 @src/sub @pic.png @a.txt",
		"system:NOTE-HUGE\n\nNOTE-AGENT",
	}
	if strings.Join(got, "\n#\n") != strings.Join(want, "\n#\n") {
		t.Fatalf("got\n%q\nwant\n%q", got, want)
	}
}
