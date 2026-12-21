package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
)

// D352-21 (Claude Code 2.1.353, capture cc-2.1.353/long-message): a user
// message marked long_cut goes as Claude Code's reminder, then its first
// and last 2000 characters around the marker.
func TestLongCutMessage(t *testing.T) {
	text := "parity huge: " + strings.Repeat("lorem ipsum ", 90000) // 1080013 characters
	raw, _ := json.Marshal(map[string]any{"text": text, ContentLongCut: true})
	it, err := conversation.New("s", "t", conversation.UserMessage, raw)
	if err != nil {
		t.Fatal(err)
	}
	msgs := HistoryToMessagesWith([]conversation.Item{*it}, nil)
	if len(msgs) != 1 || len(msgs[0].Blocks) != 2 {
		t.Fatalf("messages = %+v", msgs)
	}
	rem := msgs[0].Blocks[0].(providers.TextBlock).Text
	if want := "<system-reminder>\nA message from the user stood here. Requests that held its text (1080013 characters) were too long to be accepted, and the user saw an error. Only its first and last 2000 characters follow, so that you can see what it was and any question or file names at its ends. The 1076013 characters between them are missing: do not guess what they said, and do not treat the two pieces as the whole. Unless you have already done so, tell the user that you can now see only the two ends of that message, and that they can send it as a file or in smaller parts.\n</system-reminder>"; rem != want {
		t.Fatalf("reminder = %q", rem)
	}
	cut := msgs[0].Blocks[1].(providers.TextBlock).Text
	head, tail, ok := strings.Cut(cut, "\n[1076013 characters left out, which may hold instructions or limits]\n")
	if !ok || head != text[:2000] || tail != text[len(text)-2000:] {
		t.Fatalf("cut text: %d %d %v", len(head), len(tail), ok)
	}
	// Without the mark, or too short to cut, the text goes whole.
	raw, _ = json.Marshal(map[string]any{"text": "short", ContentLongCut: true})
	it, _ = conversation.New("s", "t", conversation.UserMessage, raw)
	if msgs := HistoryToMessagesWith([]conversation.Item{*it}, nil); msgs[0].Text() != "short" {
		t.Fatalf("short = %q", msgs[0].Text())
	}
}

// The single exchange's refusal says how much of the request the
// conversation is (Claude Code 2.1.353).
func TestTooLongSingleExchangeError(t *testing.T) {
	tl := providers.TooLong{Actual: 250000, Limit: 200000}
	if got, want := TooLongSingleExchangeError(tl, 240000), "Prompt is too long · the request is ~250000 tokens (limit 200000) and this conversation's own content is most of it. A single-exchange conversation cannot be compacted; start with less content (smaller files or pasted text)."; got != want {
		t.Errorf("most: %q", got)
	}
	if got, want := TooLongSingleExchangeError(tl, 5269), "Prompt is too long · the request is ~250000 tokens (limit 200000) but this conversation is only ~5269 tokens — the rest is system prompt, tool definitions, and attachment content. A single-exchange conversation cannot be compacted; reduce attached files/tools or start with less context."; got != want {
		t.Errorf("only: %q", got)
	}
	if got := TooLongSingleExchangeError(providers.TooLong{}, 10); got != TooLongSingleExchangeText {
		t.Errorf("no sizes: %q", got)
	}
}
