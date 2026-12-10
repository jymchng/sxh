package application

import (
	"context"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
)

// Claude Code 2.1.339 sends the first request without the local command
// records that open the conversation (a /model before the first prompt);
// a record after a prompt is sent.
func TestLeadingLocalCommandsLeftOut(t *testing.T) {
	items := []conversation.Item{
		{Seq: 1, Type: ItemLocalCommand}, {Seq: 2, Type: ItemLocalCommand},
		{Seq: 3, Type: conversation.UserMessage}, {Seq: 4, Type: ItemLocalCommand},
	}
	got, err := leadingLocalCommandsView(context.Background(), "s", items)
	if err != nil || len(got) != 2 || got[0].Seq != 3 || got[1].Seq != 4 {
		t.Fatalf("view = %+v, %v", got, err)
	}
	only := items[:2]
	if got, _ := leadingLocalCommandsView(context.Background(), "s", only); len(got) != 0 {
		t.Fatalf("records alone: %+v", got)
	}
}
