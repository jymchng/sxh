package state

import (
	"encoding/json"
	"testing"
)

// A mirror that starts from another's Snapshot shares nothing with it:
// linear mode runs a command on one while the daemon's events reach the
// other ("fatal error: concurrent map read and map write", ci run
// 51062876848). Run with -race to see a map they still share.
func TestSnapshotIsIndependent(t *testing.T) {
	a := New()
	a.Load(Snapshot{Session: SessionInfo{ID: "ses_1", Config: map[string]string{"model": "m0"}, Metadata: map[string]string{"k": "v"}},
		Turns:   []Turn{{ID: "turn_1", Status: TurnRunning, Metadata: map[string]string{"source": "user"}}},
		Items:   []Item{{ID: "item_1", TurnID: "turn_1", Type: ItemUser, Content: json.RawMessage(`{"text":"hi"}`)}},
		Workers: []Worker{{ID: "w1", Metadata: map[string]string{"k": "v"}}}, Cursor: 1})
	_ = a.Items()[0].Text() // fills the decode cache
	snap := a.Snapshot()
	b := New()
	b.Load(snap)

	done := make(chan struct{})
	go func() {
		defer close(done)
		for i := 0; i < 200; i++ {
			_ = b.Info().Config["model"]
			_ = b.Turns()[0].Metadata["source"]
			_ = b.Items()[0].Text()
		}
	}()
	for i := int64(2); i < 200; i++ {
		a.Apply(Event{Sequence: i, Type: "session.config_changed", SessionID: "ses_1", Payload: json.RawMessage(`{"changed":{"model":"m1"}}`)})
		_ = a.Items()[0].Text()
		a.Turns()[0].Metadata["prompt_hook"] = "x"
	}
	<-done
	if got := a.Info().Config["model"]; got != "m1" {
		t.Fatalf("the first mirror's model = %q: the event was not applied", got)
	}
	if got := b.Info().Config["model"]; got != "m0" {
		t.Errorf("the second mirror's model = %q, want m0", got)
	}
	if b.Turns()[0].Metadata["prompt_hook"] != "" {
		t.Error("the turns' metadata is shared")
	}
	if b.Items()[0].Text() != "hi" {
		t.Errorf("text = %q", b.Items()[0].Text())
	}
}
