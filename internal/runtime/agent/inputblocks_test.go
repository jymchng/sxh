package agent

import (
	"encoding/json"
	"testing"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
)

// A user_message with blocks (turn.MetaInputBlocks) reaches the model as
// one user message of one text block each; a plain one stays one block.
func TestHistoryInputBlocks(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{"text": "relay\n\ntask", "blocks": []string{"relay", "task"}})
	multi, _ := conversation.New("s", "t1", conversation.UserMessage, raw)
	plain, _ := conversation.NewUserMessage("s", "t2", "hello")
	reply, _ := conversation.NewAssistantMessage("s", "t1", "ok")
	msgs := HistoryToMessages([]conversation.Item{*multi, *reply, *plain})
	if len(msgs) != 3 || msgs[0].Role != providers.RoleUser || len(msgs[0].Blocks) != 2 {
		t.Fatalf("messages %+v", msgs)
	}
	for i, want := range []string{"relay", "task"} {
		if b, ok := msgs[0].Blocks[i].(providers.TextBlock); !ok || b.Text != want {
			t.Fatalf("block %d %+v", i, msgs[0].Blocks[i])
		}
	}
	if len(msgs[2].Blocks) != 1 || msgs[2].Blocks[0].(providers.TextBlock).Text != "hello" {
		t.Fatalf("plain %+v", msgs[2])
	}
}
