package history_test

import (
	"context"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// TestForkAtItem: session.fork {at_item_id} copies through one message,
// and $.session.load's plan and branch (ModsLoadPlan, ModsBranch) cut
// where the rows with handles end (MOD-139).
func TestForkAtItem(t *testing.T) {
	e := setup(t, daemontest.Options{})
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"one"}}, fake.TextStep{Chunks: []string{"two"}})
	e.run(t, "first")
	e.run(t, "second")
	items := e.items(t, false)
	var firstReply string
	for _, it := range items {
		if it.Type == "assistant_message" {
			firstReply = it.ID
			break
		}
	}
	if firstReply == "" {
		t.Fatalf("no reply in %+v", items)
	}
	fork, err := e.c.SessionFork(ctx(t), e.sid, client.ForkOptions{AtItemID: firstReply})
	if err != nil {
		t.Fatal(err)
	}
	got, err := e.c.ConversationListWith(ctx(t), fork.ID, 0, 0, false)
	if err != nil {
		t.Fatal(err)
	}
	var texts []string
	for _, it := range got {
		if it.Type == "user_message" || it.Type == "assistant_message" {
			texts = append(texts, string(it.Content))
		}
	}
	if len(texts) != 2 || !strings.Contains(texts[0], "first") || !strings.Contains(texts[1], "one") {
		t.Fatalf("fork items = %q", texts)
	}

	app := e.d.App
	bg := context.Background()
	msgs, err := app.ModsMessages(bg, e.sid, "")
	if err != nil || len(msgs) != 4 {
		t.Fatalf("messages = %+v, %v", msgs, err)
	}
	row := func(i int) map[string]any {
		return map[string]any{"role": msgs[i].Role, "text": msgs[i].Text, "handle": msgs[i].UUID}
	}
	plan, err := app.ModsLoadPlan(bg, e.sid, []map[string]any{row(0), row(1), {"role": "user", "text": "NOTE"}})
	if err != nil || plan.AtItem != firstReply || len(plan.Notes) != 1 || plan.Notes[0] != "NOTE" {
		t.Fatalf("plan = %+v, %v", plan, err)
	}
	if _, err := app.ModsLoadPlan(bg, e.sid, []map[string]any{row(1)}); err == nil || !strings.Contains(err.Error(), "next message") {
		t.Fatalf("rows not opening the conversation: %v", err)
	}
	if _, err := app.ModsLoadPlan(bg, e.sid, []map[string]any{{"role": "assistant", "text": "x"}}); err == nil {
		t.Fatal("an assistant row with no handle was taken")
	}
	branch, err := app.ModsBranch(bg, e.sid, plan.AtItem)
	if err != nil {
		t.Fatal(err)
	}
	bm, err := app.ModsMessages(bg, branch, "")
	if err != nil || len(bm) != 2 || bm[0].Text != "first" || bm[1].Text != "one" {
		t.Fatalf("branch messages = %+v, %v", bm, err)
	}
}
