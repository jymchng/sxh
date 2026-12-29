package homestore_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/homestore"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/pkg/client"
)

// Claude Code 2.1.351 (hubstate, docs/cc-parity/captures/cc-2.1.351/
// hubstate): Esc on a turn keeps the state the job had (markTurnAborted:
// tempo idle), with the prompt as the detail and no output; a stop from
// an agents view (turn.cancel {stop}) writes stopped. Each change is
// recorded as session.job_state for the hubs.
func TestJobStateOfAnInterruptedAndAStoppedTurn(t *testing.T) {
	e := setup(t, nil)
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "hi", Match: "^hi$", Steps: []fake.ScriptStep{{Text: []string{"Hello."}}}},
		{Name: "slow", Match: "^slow", Then: "repeat_last", Steps: []fake.ScriptStep{{Text: []string{"never"}, Hold: "slow"}}},
	}})
	e.turn(t, "hi")
	e.jobIs(t, "a finished turn", map[string]string{"state": "done", "tempo": "idle"})

	held := func(input string) string {
		tr, err := e.c.TurnSubmitWith(ctx(t), e.sid, input, client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		if err := e.d.Fake().WaitHeld(ctx(t), "slow"); err != nil {
			t.Fatal(err)
		}
		return tr.ID
	}
	ended := func(id string) {
		deadline := time.Now().Add(30 * time.Second)
		for time.Now().Before(deadline) {
			if got, err := e.d.App.TurnGet(context.Background(), e.sid, id); err == nil && got.Status.Terminal() {
				return
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("turn %s did not end", id)
	}

	// A background session from here (only its job states are events).
	if err := e.c.Do(ctx(t), "session.configure", map[string]any{"session_id": e.sid, "background": "true"}, nil); err != nil {
		t.Fatal(err)
	}
	id := held("slow one")
	if _, err := e.c.TurnCancel(ctx(t), e.sid, id); err != nil {
		t.Fatal(err)
	}
	ended(id)
	js := e.jobIs(t, "Esc on a finished job", map[string]string{"state": "done", "tempo": "idle", "detail": "slow one"})
	if _, has := js["output"]; has {
		t.Fatalf("an interrupted turn has no output: %v", js)
	}

	id = held("slow two")
	if err := e.c.Do(ctx(t), "turn.cancel", map[string]any{"session_id": e.sid, "turn_id": id, "stop": true}, nil); err != nil {
		t.Fatal(err)
	}
	ended(id)
	e.jobIs(t, "a stop", map[string]string{"state": "stopped", "tempo": "idle", "detail": "stopped"})

	// Each job state of a background session's ended turn is on its log.
	var states []string
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		evs, err := e.d.App.EventsReplay(context.Background(), e.sid, 0, 10000, []string{"session.job_state"})
		if err != nil {
			t.Fatal(err)
		}
		states = states[:0]
		for _, ev := range evs {
			if ev.Type == "session.job_state" {
				var p struct {
					State string `json:"state"`
				}
				_ = json.Unmarshal(ev.Payload, &p)
				states = append(states, p.State)
			}
		}
		if len(states) >= 2 && states[len(states)-1] == "stopped" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("session.job_state states %v", states)
}

// A daemon that closes right after a turn ended cuts the lookups of the
// job state's writer short. A finished session was then kept as blocked,
// as one without a prompt is, and stood under Needs input ("answer
// question") in the next daemon's agents view (ci, 2026-12-29).
func TestJobStateIsNotWrittenFromLookupsCutShort(t *testing.T) {
	e := setup(t, nil)
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"Hello."}})
	e.turn(t, "hi")
	want := map[string]string{"state": "done", "tempo": "idle"}
	e.jobIs(t, "a finished turn", want)
	cut, cancel := context.WithCancel(context.Background())
	cancel()
	homestore.FromServices(e.d.App).OnEvent(cut, "turn.completed", e.sid)
	e.jobIs(t, "after a write that was cut short", want)
}
