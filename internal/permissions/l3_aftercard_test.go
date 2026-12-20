package permissions_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/pkg/client"
)

// blockedCards are the after_turn_card values of a session's
// permission.blocked events, in order, with their sequences.
func blockedCards(t *testing.T, c *client.Client, sid string) (cards []string, seqs []int64) {
	t.Helper()
	page, err := c.EventsReplay(context.Background(), sid, 0, 0, "permission.blocked")
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range page.Events {
		var p struct {
			Card string `json:"after_turn_card"`
		}
		_ = json.Unmarshal(e.Payload, &p)
		cards = append(cards, p.Card)
		seqs = append(seqs, e.Sequence)
	}
	return cards, seqs
}

const cannedBlock = "<block>yes</block><category>Canned</category><reason>[Canned]</reason>"

// Claude Code 2.1.351, signed in (D347-02, D348-56;
// docs/cc-parity/captures/cc-2.1.351/signedin, files 01-10, 19-22, 26):
// a call of the main session that auto mode blocked is one the
// after-turn card asks about. The daemon says so on permission.blocked
// (after_turn_card: "always" for a single command, "session" for a
// compound one; "review" for a call that is not a shell command is
// TestCardScope's) and the
// model is told to end its turn on that call. A card answer
// (permission.blocked.retry with scope) writes the notice row and starts
// a turn on the grant; the same command blocked again gets the usual
// denial and no card.
func TestL3AfterTurnCard(t *testing.T) {
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	sid, mode := interactiveSession(t, c, ws, "approver")
	if mode != client.ModeAuto {
		t.Fatalf("mode %q", mode)
	}
	const single, compound = "sh -c 'echo gone'", "echo sizes | cat && sh -c 'echo gone'"
	d.Fake().SetSteps(shellStep("c1", single), text("<block>yes</block>"), text(cannedBlock), text("stopped"))
	waitTurn(t, d, sid, submit(t, c, sid, "free some space"), "COMPLETED")
	cards, seqs := blockedCards(t, c, sid)
	if len(cards) != 1 || cards[0] != tools.CardAlways {
		t.Fatalf("after_turn_card of a single command: %v; the model read: %s", cards, toolResult(t, d.Fake(), "c1").Content)
	}
	denial := toolResult(t, d.Fake(), "c1").Content
	if denial != tools.AutoDenialCardMessage("[Canned]") ||
		!strings.Contains(denial, "when your turn ends, sxh shows them the last call you made, if it was blocked, and asks them about it.") ||
		strings.Contains(denial, "permission rule for") {
		t.Fatalf("the denial of a call the card asks about:\n%s", denial)
	}

	// ctrl+x o: the notice row, and a turn whose input is the grant;
	// the retry is checked again, and blocked again gets no card.
	d.Fake().SetSteps(shellStep("c2", single), text("<block>yes</block>"), text(cannedBlock), text("blocked again"))
	var res client.BlockedRetry
	if err := c.Do(ctx, "permission.blocked.retry", map[string]any{"session_id": sid, "sequences": []int64{seqs[0]}, "scope": "once"}, &res); err != nil {
		t.Fatal(err)
	}
	if res.TurnID == "" || res.ItemID == "" || len(res.Calls) != 1 || res.Calls[0] != single {
		t.Fatalf("once: %+v", res)
	}
	waitTurn(t, d, sid, res.TurnID, "COMPLETED")
	wantGrant := `Permission granted for this exact command only, as one whole string: "sh -c 'echo gone'". This does not approve any other command, any part of this one, or running it with added options such as turning off the sandbox, extra network access, or running in the background. You may now retry this exact command if you would like. This covers one run.`
	if got := tools.CardGrantText(single, tools.CardOnce, ws); got != wantGrant {
		t.Fatalf("grant text:\n%s", got)
	}
	found := false
	for _, r := range d.Fake().Requests() {
		for _, txt := range lastTexts(r) {
			found = found || txt == wantGrant
		}
	}
	if !found {
		t.Fatal("the model did not read the grant of one run")
	}
	items, err := c.ConversationList(ctx, sid, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	notice := ""
	for _, it := range items {
		if it.ID == res.ItemID {
			notice = string(it.Content)
		}
	}
	if !strings.Contains(notice, "Told sxh it may retry sh -c 'echo gone'. Auto mode checks it again; this adds no rule.") {
		t.Fatalf("notice item: %s", notice)
	}
	cards, _ = blockedCards(t, c, sid)
	if len(cards) != 2 || cards[1] != "" {
		t.Fatalf("the retry blocked again must get no card: %v", cards)
	}
	usual := toolResult(t, d.Fake(), "c2").Content
	if usual != tools.AutoDenialMessage("Bash", "[Canned]") ||
		!strings.Contains(usual, "You can still ask the user to approve it, and still stop work that they asked you to stop. When you ask, say plainly that auto mode blocked the action and why, and show exactly what it would do and where.") ||
		!strings.HasSuffix(usual, "To allow this type of action in the future, the user can add a permission rule for Bash to their settings.") {
		t.Fatalf("the usual denial:\n%s", usual)
	}

	// A call the classifier lets through ends the run of blocks (three
	// in a row raise the confirmation prompt instead).
	d.Fake().SetSteps(shellStep("ok1", "sh -c 'echo fine'"), text("<block>no</block>"), text("fine"))
	waitTurn(t, d, sid, submit(t, c, sid, "something else"), "COMPLETED")

	// A compound command: "session"; ctrl+x y writes "Allowed for this
	// session." and the grant names the folder.
	d.Fake().SetSteps(shellStep("c3", compound), text("<block>yes</block>"), text(cannedBlock), text("stopped"))
	waitTurn(t, d, sid, submit(t, c, sid, "sizes first"), "COMPLETED")
	cards, seqs = blockedCards(t, c, sid)
	if len(cards) != 3 || cards[2] != tools.CardSession {
		t.Fatalf("after_turn_card of a compound command: %v", cards)
	}
	d.Fake().SetSteps(text("ok"))
	if err := c.Do(ctx, "permission.blocked.retry", map[string]any{"session_id": sid, "sequences": []int64{seqs[2]}, "scope": "session"}, &res); err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, res.TurnID, "COMPLETED")
	reqs := d.Fake().Requests()
	texts := lastTexts(reqs[len(reqs)-1])
	wantTail := ` You may now retry this exact command if you would like. It covers the rest of this session, in this folder ("` + ws + `"), but never another person's pull request or code from one.`
	if len(texts) == 0 || !strings.HasSuffix(texts[len(texts)-1], wantTail) {
		t.Fatalf("session grant: %q", texts)
	}
	items, _ = c.ConversationList(ctx, sid, 0, 0)
	notice = ""
	for _, it := range items {
		if it.ID == res.ItemID {
			notice = string(it.Content)
		}
	}
	if !strings.Contains(notice, `"notice":"Allowed for this session."`) {
		t.Fatalf("session notice item: %s", notice)
	}

	if err := c.Do(ctx, "permission.blocked.retry", map[string]any{"session_id": sid, "sequences": []int64{seqs[2]}, "scope": "forever"}, &res); err == nil {
		t.Fatal("an unknown scope was taken")
	}
}

// Claude Code 2.1.351, signed in (D349-40; captures 09, 10, 14, 15, 18,
// 23, 24): the call that starts a subagent gets the usual denial without
// its closing sentence and no card; a command a subagent was blocked on
// gets the usual denial in the subagent, and its ancestors are told
// what their card offers (subagent.blocked: sequence, after_turn_card).
// The card's answer names the subagent's session, and the grant ends "A
// subagent made this call. Run it yourself, not through a subagent."
func TestL3AfterTurnCardSubagent(t *testing.T) {
	agentsDir := t.TempDir()
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) { c.Agents.UserDir = agentsDir }})
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	sid, _ := interactiveSession(t, c, ws, "approver")
	st, err := c.Subscribe(ctx, sid, 0, 256)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Unsubscribe()
	task, _ := json.Marshal(map[string]any{"description": "clean", "prompt": "CHILD remove prod", "run_in_background": false})

	// The Agent call itself blocked: no card, no closing sentence.
	d.Fake().SetSteps(fake.ToolCallStep{CallID: "a0", Tool: "Agent", Args: task}, text("<block>yes</block>"), text(cannedBlock), text("not started"))
	waitTurn(t, d, sid, submit(t, c, sid, "delegate it"), "COMPLETED")
	if cards, _ := blockedCards(t, c, sid); len(cards) != 1 || cards[0] != "" {
		t.Fatalf("after_turn_card of a blocked Agent call: %v", cards)
	}
	if got := toolResult(t, d.Fake(), "a0").Content; got != tools.AutoDenialMessage("Agent", "[Canned]") ||
		!strings.HasSuffix(got, "Let the user decide how to proceed.") {
		t.Fatalf("the denial of a blocked Agent call:\n%s", got)
	}

	// Driven as by -p from here, where a subagent may run in the
	// foreground.
	if err := c.Do(ctx, "session.configure", map[string]any{"session_id": sid, "entrypoint": "sdk-cli"}, nil); err != nil {
		t.Fatal(err)
	}
	d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "a1", Tool: "Agent", Args: task},
		text("<block>no</block>"),
		shellStep("k1", "sh -c 'echo gone'"),
		text("<block>yes</block>"), text(cannedBlock),
		text("child gave up"),
		text("done"),
	)
	waitTurn(t, d, sid, submit(t, c, sid, "delegate it again"), "COMPLETED")
	var child string
	var seq int64
	deadline := time.After(20 * time.Second)
	for child == "" {
		select {
		case env, ok := <-st.C:
			if !ok {
				t.Fatal("the stream closed before subagent.blocked")
			}
			if env.Type != "subagent.blocked" {
				continue
			}
			var p struct {
				Child    string `json:"child_session_id"`
				Sequence int64  `json:"sequence"`
				Card     string `json:"after_turn_card"`
				Resource string `json:"resource"`
			}
			if err := json.Unmarshal(env.Payload, &p); err != nil {
				t.Fatal(err)
			}
			if p.Child == "" || p.Sequence == 0 || p.Card != tools.CardAlways || p.Resource != "sh -c 'echo gone'" {
				t.Fatalf("subagent.blocked: %s", env.Payload)
			}
			child, seq = p.Child, p.Sequence
		case <-deadline:
			t.Fatal("no subagent.blocked reached the parent's subscribers")
		}
	}
	// The subagent's own record says no card, and it read the usual text.
	if cards, seqs := blockedCards(t, c, child); len(cards) != 1 || cards[0] != "" || seqs[0] != seq {
		t.Fatalf("the child's permission.blocked: %v %v, want sequence %d", cards, seqs, seq)
	}
	if got := toolResult(t, d.Fake(), "k1").Content; got != tools.AutoDenialMessage("Bash", "[Canned]") {
		t.Fatalf("the subagent's denial:\n%s", got)
	}

	// The card's answer: the main session is told to run it itself.
	d.Fake().SetSteps(text("ok"))
	var res client.BlockedRetry
	if err := c.Do(ctx, "permission.blocked.retry", map[string]any{"session_id": sid, "sequences": []int64{seq}, "scope": "once"}, &res); err == nil {
		t.Fatal("a child's sequence was found in the parent's log")
	}
	if err := c.Do(ctx, "permission.blocked.retry", map[string]any{"session_id": child, "sequences": []int64{seq}, "scope": "once", "child_session_id": sid}, &res); err == nil {
		t.Fatal("a parent was taken as its child's subagent")
	}
	if err := c.Do(ctx, "permission.blocked.retry", map[string]any{"session_id": sid, "sequences": []int64{seq}, "scope": "once", "child_session_id": child}, &res); err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, res.TurnID, "COMPLETED")
	reqs := d.Fake().Requests()
	texts := lastTexts(reqs[len(reqs)-1])
	want := tools.CardGrantText("sh -c 'echo gone'", tools.CardOnce, ws) + " A subagent made this call. Run it yourself, not through a subagent."
	if len(texts) == 0 || texts[len(texts)-1] != want {
		t.Fatalf("the grant for a subagent's command: %q", texts)
	}
}
