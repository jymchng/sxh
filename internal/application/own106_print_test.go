package application_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

const own106Schema = `{"type":"object","properties":{"a":{"type":"string"}},"required":["a"]}`

func own106Session(t *testing.T, app *application.Services, cfg map[string]string) string {
	t.Helper()
	ctx := context.Background()
	sess, err := app.SessionCreate(ctx, "s", filepath.Join(t.TempDir(), "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg) > 0 {
		if _, err := app.SessionConfigure(ctx, sess.ID, cfg, ""); err != nil {
			t.Fatal(err)
		}
	}
	return sess.ID
}

func own106Turn(t *testing.T, app *application.Services, sid, input string) *turn.Turn {
	t.Helper()
	tr, err := app.TurnSubmitWith(context.Background(), application.SubmitOptions{SessionID: sid, Input: input})
	if err != nil {
		t.Fatal(err)
	}
	return modsWaitTurn(t, app, sid, tr.ID)
}

func requestJSON(r providers.Request) string {
	b, _ := json.Marshal(r.Messages)
	return string(b)
}

// D354-24: a response the safeguards stopped is asked once more; the
// second refusal ends the turn with an API error. Its tool calls do not
// run, but for the structured output, after which there is no second
// request.
func TestRefusedResponse(t *testing.T) {
	refused := func(text string, calls ...fake.ToolCall) fake.Step {
		return fake.MultiToolCallStep{Text: text, Calls: calls, StopReason: providers.StopRefusal}
	}
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)

	t.Run("once", func(t *testing.T) {
		sid := own106Session(t, app, nil)
		f.SetSteps(refused("partial", fake.ToolCall{ID: "c1", Name: "Bash", Args: []byte(`{"command":"echo hi"}`)}), fake.TextStep{Chunks: []string{"second answer"}})
		n := len(f.Requests())
		tr := own106Turn(t, app, sid, "say hi")
		reqs := f.Requests()[n:]
		if tr.Status != turn.Completed || tr.Result != "second answer" || len(reqs) != 2 {
			t.Fatalf("%s %q, %d requests", tr.Status, tr.Result, len(reqs))
		}
		got := requestJSON(reqs[1])
		for _, want := range []string{"partial", agent.RefusedCallText, "stopped by a safety classifier"} {
			if !strings.Contains(got, want) {
				t.Errorf("the second request lacks %q: %s", want, got)
			}
		}
	})
	t.Run("twice, then the next prompt", func(t *testing.T) {
		sid := own106Session(t, app, nil)
		f.SetSteps(refused("partial"), refused("partial again"), fake.TextStep{Chunks: []string{"fine"}})
		n := len(f.Requests())
		tr := own106Turn(t, app, sid, "a refused prompt")
		if tr.Status != turn.Failed || len(f.Requests())-n != 2 || tr.Metadata[application.MetaErrorRefusal] == "" {
			t.Fatalf("%s, %d requests, %v", tr.Status, len(f.Requests())-n, tr.Metadata)
		}
		if msg := application.TurnErrorMessage(tr); !strings.Contains(msg, "safeguards flagged this message") {
			t.Errorf("message %q", msg)
		}
		if tr := own106Turn(t, app, sid, "something else"); tr.Status != turn.Completed {
			t.Fatalf("next: %s %s", tr.Status, tr.Error)
		}
		got := requestJSON(f.Requests()[len(f.Requests())-1])
		if strings.Contains(got, "a refused prompt") || strings.Contains(got, "partial") || !strings.Contains(got, "A message from the user stood here") {
			t.Errorf("the refused prompt was not withdrawn: %s", got)
		}
	})
	t.Run("with the structured output", func(t *testing.T) {
		sid := own106Session(t, app, map[string]string{application.ConfigJSONSchema: own106Schema})
		f.SetSteps(refused("partial", fake.ToolCall{ID: "c1", Name: application.StructuredOutputTool, Args: []byte(`{"a":"x"}`)}), fake.TextStep{Chunks: []string{"no"}})
		n := len(f.Requests())
		tr := own106Turn(t, app, sid, "say hi")
		var r application.TurnRefusal
		_ = json.Unmarshal([]byte(tr.Metadata[application.MetaErrorRefusal]), &r)
		if tr.Status != turn.Failed || len(f.Requests())-n != 1 || !r.Structured {
			t.Fatalf("%s, %d requests, %+v", tr.Status, len(f.Requests())-n, r)
		}
	})
}

// The --json-schema flow of Claude Code 2.1.354: an accepted call ends
// the turn; without a call the model is reminded once and the turn ends
// with its text; the fifth call that does not match ends it.
func TestStructuredOutputFlow(t *testing.T) {
	call := func(id, args string) fake.Step {
		return fake.ToolCallStep{CallID: id, Tool: application.StructuredOutputTool, Args: []byte(args)}
	}
	text := func(s string) fake.Step { return fake.TextStep{Chunks: []string{s}} }
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	for _, c := range []struct {
		name     string
		steps    []fake.Step
		status   turn.Status
		requests int
		err      string
	}{
		{"accepted", []fake.Step{call("1", `{"a":"x"}`), text("closing")}, turn.Completed, 1, ""},
		{"never called", []fake.Step{text("plain"), text("still plain"), text("a third")}, turn.Completed, 2, ""},
		{"corrected", []fake.Step{call("1", `{"b":1}`), call("2", `{"a":"x"}`), text("closing")}, turn.Completed, 2, ""},
		{"never right", []fake.Step{call("1", `{"b":1}`), call("2", `{"b":1}`), call("3", `{"b":1}`), call("4", `{"b":1}`), call("5", `{"b":1}`), call("6", `{"b":1}`)},
			turn.Failed, 5, "Failed to provide valid structured output after 5 attempts — last StructuredOutput error: Output does not match required schema: root: must have required property 'a'"},
	} {
		t.Run(c.name, func(t *testing.T) {
			sid := own106Session(t, app, map[string]string{application.ConfigJSONSchema: own106Schema})
			f.SetSteps(c.steps...)
			n := len(f.Requests())
			tr := own106Turn(t, app, sid, "say hi")
			if tr.Status != c.status || len(f.Requests())-n != c.requests || !strings.Contains(tr.Error, c.err) {
				t.Fatalf("%s %q, %d requests, want %s %q %d", tr.Status, tr.Error, len(f.Requests())-n, c.status, c.err, c.requests)
			}
			if c.name == "never called" {
				if got := requestJSON(f.Requests()[n+1]); !strings.Contains(got, "[structured-output-enforce] You MUST call the StructuredOutput tool") {
					t.Errorf("no reminder: %s", got)
				}
			}
		})
	}
}

// D354-39: an agent's tools list does not take StructuredOutput away.
func TestStructuredOutputWithAgentTools(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	sid := own106Session(t, app, map[string]string{application.ConfigJSONSchema: own106Schema, "agent": "narrow", application.ConfigAgents: `{"narrow":{"description":"d","prompt":"p","tools":["Read"]}}`})
	f.SetSteps(fake.ToolCallStep{CallID: "1", Tool: application.StructuredOutputTool, Args: []byte(`{"a":"x"}`)})
	if tr := own106Turn(t, app, sid, "say hi"); tr.Status != turn.Completed {
		t.Fatalf("%s %s", tr.Status, tr.Error)
	}
	var names []string
	for _, d := range f.Requests()[len(f.Requests())-1].Tools {
		names = append(names, d.Name)
	}
	if got := strings.Join(names, " "); !strings.Contains(got, "Read") || !strings.Contains(got, application.StructuredOutputTool) || strings.Contains(got, "Bash") {
		t.Errorf("tools %s", got)
	}
}
