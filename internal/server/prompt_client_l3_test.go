package server_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// SESS-02: the user_message of a turn.submit names the client that sent
// it when another client is attached to the session, so that it can
// mark the prompt as not its own; a slash command's row and a prompt queued
// behind a turn name it too. The feature is advertised.
func TestPromptNamesItsClient(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	one := d.Client(t, client.Options{ClientID: "client-one"})
	two := d.Client(t, client.Options{ClientID: "client-two"})
	var caps struct {
		Features []string `json:"features"`
	}
	if err := one.Do(ctx, "runtime.capabilities", nil, &caps); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range caps.Features {
		found = found || f == "prompt_client"
	}
	if !found {
		t.Fatalf("prompt_client is not advertised")
	}
	d.Fake().SetScript(&fakeScript{Rules: []fake.Rule{{Match: ".", Steps: []fakeStep{{Text: []string{"ok"}}}}}})
	sid := newSession(t, one, filepath.Join(d.Dir, "ws"), "admin")
	// Alone on the session, a prompt names nobody: a client that comes
	// later (a resume, an attach to a background session) shows it as
	// the session's own, as Claude Code does.
	alone, err := one.TurnSubmitWith(ctx, sid, "alone", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	waitTurn(t, d, sid, alone.ID, "COMPLETED")
	if _, err := two.SessionAttach(ctx, sid, "controller"); err != nil {
		t.Fatal(err)
	}
	for _, c := range []*client.Client{one, two} {
		tr, err := c.TurnSubmitWith(ctx, sid, "hello", client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		waitTurn(t, d, sid, tr.ID, "COMPLETED")
	}
	items, err := two.ConversationList(ctx, sid, 0, 500)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, it := range items {
		if it.Type != "user_message" {
			continue
		}
		var c struct {
			Text   string `json:"text"`
			Client string `json:"client"`
		}
		if err := json.Unmarshal(it.Content, &c); err != nil {
			t.Fatal(err)
		}
		got = append(got, c.Client)
	}
	if len(got) != 3 || got[0] != "" || got[1] != "client-one" || got[2] != "client-two" {
		t.Fatalf("clients of the prompts = %q, want none, client-one, client-two", got)
	}
	// The model's input is the prompt as typed.
	for _, req := range d.Fake().Requests() {
		if b, _ := json.Marshal(req.Messages); strings.Contains(string(b), "client-one") || strings.Contains(string(b), "client-two") {
			t.Fatalf("the client id reached the model: %s", b)
		}
	}
}
