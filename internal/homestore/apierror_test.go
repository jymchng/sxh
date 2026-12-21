package homestore_test

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/pkg/client"
)

// A turn a provider failure ended: the turn carries Claude Code's text
// of the failure (error_message), and the transcript gets Claude Code's
// API error message, an assistant row with that text, the request id,
// the HTTP status and the error class; the raw error stays in the turn.
func TestAPIErrorMessageRow(t *testing.T) {
	e := setup(t, nil)
	body := `{"type":"error","error":{"type":"invalid_request_error","message":"Your credit balance is too low to access the Anthropic API."},"request_id":"req_011CXYZ"}`
	e.d.Fake().SetSteps(fake.ErrorStep{Err: &providers.Error{Provider: "fake", Kind: providers.ErrBadRequest, StatusCode: 400,
		Msg: body, Body: body, RequestID: "req_011CXYZ", Host: "api.anthropic.com", Anthropic: true}})
	tr, err := e.c.TurnSubmitWith(ctx(t), e.sid, "hello", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	e.waitTurn(t, tr.ID)
	got, err := e.d.App.TurnGet(context.Background(), e.sid, tr.ID)
	if err != nil {
		t.Fatal(err)
	}
	if msg := application.TurnErrorMessage(got); msg != providers.TextCreditBalance+providers.TextCreditAddFunds { // api.anthropic.com: Claude Code 2.1.353 adds the link
		t.Fatalf("error_message = %q (error %q)", msg, got.Error)
	}
	if !strings.Contains(got.Error, "req_011CXYZ") || got.Metadata[application.MetaErrorRequestID] != "req_011CXYZ" ||
		got.Metadata[application.MetaErrorStatus] != "400" || got.Metadata[application.MetaErrorClass] != "billing_error" {
		t.Errorf("turn: error %q, metadata %v", got.Error, got.Metadata)
	}
	path := filepath.Join(e.d.Dir, "projects", sxhhome.ProjectSlug(e.ws), e.sid+".jsonl")
	eventually(t, "the API error row", func() bool {
		b, _ := os.ReadFile(path)
		return strings.Contains(string(b), `"isApiErrorMessage":true`)
	})
	var row map[string]any
	for _, r := range readRows(t, path) {
		if r["isApiErrorMessage"] == true {
			if row != nil {
				t.Fatalf("two API error rows")
			}
			row = r
		}
	}
	msg, _ := row["message"].(map[string]any)
	blocks, _ := msg["content"].([]any)
	if row["type"] != "assistant" || msg["model"] != "<synthetic>" || len(blocks) != 1 ||
		blocks[0].(map[string]any)["text"] != providers.TextCreditBalance+providers.TextCreditAddFunds ||
		row["requestId"] != "req_011CXYZ" || row["apiErrorStatus"] != float64(400) || row["error"] != "billing_error" {
		t.Errorf("API error row: %v", row)
	}
}
