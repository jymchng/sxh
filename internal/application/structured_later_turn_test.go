package application_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/providers/fake"
)

// Claude Code 2.1.353 (D353-25; probes of 2026-12-20, bgbash with
// --json-schema): a later turn of a --json-schema run that the user did
// not start (a background job's report, another session's message) ends
// with its text when the run already gave its structured output: no
// reminder to call StructuredOutput is added, so the model is asked
// once. A turn the user starts is still held to the schema, and so is a
// first turn of any source. sxh reminded the later turn five times and
// ended it as error_max_structured_output_retries.
func TestStructuredOutputNotAskedAgainOnALaterTurn(t *testing.T) {
	app := newServicesWith(t, nil)
	f := fakeOf(t, app)
	ctx := context.Background()
	sess, err := app.SessionCreate(ctx, "schema", filepath.Join(t.TempDir(), "ws"), "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := app.SessionConfigure(ctx, sess.ID, map[string]string{application.ConfigJSONSchema: `{"type":"object","properties":{"answer":{"type":"string"}}}`}, ""); err != nil {
		t.Fatal(err)
	}
	run := func(opts application.SubmitOptions) int {
		t.Helper()
		before := len(f.Requests())
		opts.SessionID = sess.ID
		tr, err := app.TurnSubmitWith(ctx, opts)
		if err != nil {
			t.Fatal(err)
		}
		modsWaitTurn(t, app, sess.ID, tr.ID)
		return len(f.Requests()) - before
	}
	// A report turn before any structured output: held to the schema.
	f.SetSteps(
		fake.TextStep{Chunks: []string{"early report"}},
		fake.ToolCallStep{CallID: "s0", Tool: application.StructuredOutputTool, Args: []byte(`{"answer":"early"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	// Its StructuredOutput call ends it: no request after the call
	// (Claude Code 2.1.353, parity probe so/both: the report turn's
	// StructuredOutput is its last request).
	if n := run(application.SubmitOptions{Input: "a job ended", Source: application.SourceSystem}); n != 2 {
		t.Fatalf("a first turn of another source made %d requests, want 2 (reminded, then ended by the call)", n)
	}
	// The run gave its output: a later report turn ends with its text.
	f.SetSteps(fake.TextStep{Chunks: []string{"The job is done."}}, fake.TextStep{Chunks: []string{"asked again"}})
	if n := run(application.SubmitOptions{Input: "another job ended", Source: application.SourceSystem}); n != 1 {
		t.Errorf("the later report turn made %d requests, want 1 (no reminder)", n)
	}
	// The user's next turn is held to the schema again.
	f.SetSteps(
		fake.TextStep{Chunks: []string{"plain"}},
		fake.ToolCallStep{CallID: "s2", Tool: application.StructuredOutputTool, Args: []byte(`{"answer":"again"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	if n := run(application.SubmitOptions{Input: "compute again"}); n != 2 {
		t.Errorf("the user's later turn made %d requests, want 2 (reminded, then ended by the call)", n)
	}
}
