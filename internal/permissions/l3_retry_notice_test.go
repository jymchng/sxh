package permissions_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tools"
)

// lastTexts are the text blocks of a request's last user message.
func lastTexts(r providers.Request) []string {
	var out []string
	for i := len(r.Messages) - 1; i >= 0; i-- {
		if r.Messages[i].Role != providers.RoleUser {
			break
		}
		var blocks []string
		for _, b := range r.Messages[i].Blocks {
			if tb, ok := b.(providers.TextBlock); ok {
				blocks = append(blocks, tb.Text)
			}
		}
		out = append(blocks, out...)
	}
	return out
}

// indexOf is the position of the first text containing sub, from at.
func indexOf(texts []string, sub string, at int) int {
	for i := at; i < len(texts); i++ {
		if strings.Contains(texts[i], sub) {
			return i
		}
	}
	return -1
}

// PERM-37: what the model reads of blocked calls approved in
// /permissions, as Claude Code 2.1.341 (live,
// docs/cc-parity/captures/cc-2.1.341/retry-notice): idle, the
// /permissions record (caveat, command, "(no content)") and the grant
// after it; mid-turn, nothing in the running turn, then the grant alone
// at the next prompt. The notice row is an item at once, mid-turn too,
// and the model never reads it.
func TestL3RetryNoticeAsClaudeCode(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	c := d.Client(t)
	sid, _ := interactiveSession(t, c, filepath.Join(d.Dir, "ws"), "approver")
	const cmd1, cmd2 = "sh -c 'echo one'", "sh -c 'echo two'"
	blockedBy := text("<block>yes</block><category>Canned</category><reason>[Canned] Block it</reason>")
	d.Fake().SetSteps(
		fake.MultiToolCallStep{Calls: []fake.ToolCall{
			{ID: "c1", Name: "Bash", Args: json.RawMessage(`{"command":"sh -c 'echo one'"}`)},
			{ID: "c2", Name: "Bash", Args: json.RawMessage(`{"command":"sh -c 'echo two'"}`)},
		}},
		text("<block>yes</block>"), blockedBy, text("<block>yes</block>"), blockedBy, text("blocked"),
	)
	waitTurn(t, d, sid, submit(t, c, sid, "try them"), "COMPLETED")
	blocked, err := c.PermissionBlocked(ctx, sid, 0)
	if err != nil || len(blocked) != 2 {
		t.Fatalf("blocked = %v %+v", err, blocked)
	}

	// Idle approval of the first: the notice, the record, the grant.
	var seq1, seq2 int64
	for _, b := range blocked {
		if strings.Contains(b.Resource, "echo one") {
			seq1 = b.Sequence
		} else {
			seq2 = b.Sequence
		}
	}
	res, err := c.PermissionBlockedRetry(ctx, sid, []int64{seq1}, false)
	if err != nil || res.ItemID == "" || res.TurnID != "" || res.AtNextPrompt {
		t.Fatalf("approve = %+v, %v", res, err)
	}
	d.Fake().SetSteps(text("ok"))
	waitTurn(t, d, sid, submit(t, c, sid, "go on"), "COMPLETED")
	reqs := d.Fake().Requests()
	texts := lastTexts(reqs[len(reqs)-1])
	grant1 := tools.RetryGrantText([]string{cmd1}, true)
	cav := indexOf(texts, "<local-command-caveat>", 0)
	name := indexOf(texts, "<command-name>/permissions</command-name>", max(cav, 0))
	out := indexOf(texts, "<local-command-stdout>(no content)</local-command-stdout>", max(name, 0))
	g := indexOf(texts, grant1, max(out, 0))
	if cav < 0 || name < 0 || out < 0 || g < 0 || strings.TrimSuffix(texts[g], "\n") != grant1 || indexOf(texts, "may retry", 0) >= 0 {
		t.Fatalf("idle approval, the model reads:\n%s", strings.Join(texts, "\n---\n"))
	}

	// Mid-turn approval of the second: the notice lands at once, before
	// the turn's answer; the grant waits for the next prompt.
	d.Fake().SetSteps(fake.ScriptStep{Text: []string{"held answer"}, Hold: "mid"})
	held := submit(t, c, sid, "slow one")
	hctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := d.Fake().WaitHeld(hctx, "mid"); err != nil {
		t.Fatal(err)
	}
	res, err = c.PermissionBlockedRetry(ctx, sid, []int64{seq2}, false)
	if err != nil || res.ItemID == "" || !res.AtNextPrompt {
		t.Fatalf("mid-turn approve = %+v, %v", res, err)
	}
	items, err := c.ConversationList(ctx, sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, it := range items {
		if it.ID == res.ItemID {
			found = true
			if !strings.Contains(string(it.Content), `"at_next_prompt":true`) || !strings.Contains(string(it.Content), `"display":"displayOnly"`) {
				t.Fatalf("notice item: %s", it.Content)
			}
		}
		if strings.Contains(string(it.Content), "Permission granted") && strings.Contains(string(it.Content), "echo two") {
			t.Fatalf("the grant landed mid-turn: %s", it.Content)
		}
	}
	if !found {
		t.Fatal("the notice did not land at once, mid-turn")
	}
	d.Fake().Release("mid")
	waitTurn(t, d, sid, held, "COMPLETED")
	items, _ = c.ConversationList(ctx, sid, 0, 0)
	var noticeSeq, answerSeq int64
	for _, it := range items {
		switch {
		case it.ID == res.ItemID:
			noticeSeq = it.Seq
		case it.TurnID == held && it.Type == "assistant_message":
			answerSeq = it.Seq
		}
	}
	if noticeSeq == 0 || answerSeq == 0 || noticeSeq > answerSeq {
		t.Fatalf("notice seq %d, the turn's answer seq %d: the notice must stay where the dialog closed", noticeSeq, answerSeq)
	}
	d.Fake().SetSteps(text("ok2"))
	waitTurn(t, d, sid, submit(t, c, sid, "next"), "COMPLETED")
	reqs = d.Fake().Requests()
	all := userText(reqs[len(reqs)-1])
	texts = lastTexts(reqs[len(reqs)-1])
	grant2 := tools.RetryGrantText([]string{cmd2}, true)
	// A block before the prompt in its message ends in a newline (the
	// records join the next prompt: Claude Code 2.1.351).
	if g := indexOf(texts, grant2, 0); g < 0 || strings.TrimSuffix(texts[g], "\n") != grant2 {
		t.Fatalf("the next prompt does not carry the grant alone:\n%s", strings.Join(texts, "\n---\n"))
	}
	if n := strings.Count(all, "<command-name>/permissions</command-name>"); n != 1 || strings.Count(all, grant2) != 1 || strings.Contains(all, "may retry") {
		t.Fatalf("mid-turn: %d /permissions records (want the idle one only), the grant %d times:\n%s", n, strings.Count(all, grant2), all)
	}
}
