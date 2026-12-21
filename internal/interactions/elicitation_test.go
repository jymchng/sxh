package interactions

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/storage/sqlite"
)

const testSchema = `{"type":"object","properties":{` +
	`"name":{"type":"string","title":"Your name","minLength":1},` +
	`"age":{"type":"integer","minimum":0,"maximum":150},` +
	`"subscribe":{"type":"boolean"},` +
	`"color":{"type":"string","enum":["red","green"]},` +
	`"tags":{"type":"array","items":{"type":"string","enum":["a","b","c"]},"maxItems":2}},` +
	`"required":["name"]}`

func elicitPayload() ElicitationPayload {
	return ElicitationPayload{Server: "forms", Message: "Who are you?", RequestedSchema: json.RawMessage(testSchema), Mode: "form"}
}

func TestParseRequestedSchema(t *testing.T) {
	s, err := ParseRequestedSchema(json.RawMessage(testSchema))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"name", "age", "subscribe", "color", "tags"}; !reflect.DeepEqual(s.Order, want) {
		t.Fatalf("order = %v", s.Order)
	}
	for _, bad := range []string{
		`{"type":"array"}`,
		`{"type":"object","properties":{"x":{"type":"object"}}}`,
		`{"type":"object","properties":{"x":{"type":"string"}},"required":["y"]}`,
		`{"type":"object","properties":{"x":{"type":"array","items":{"type":"string"}}}}`,
	} {
		if _, err := ParseRequestedSchema(json.RawMessage(bad)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", bad, err)
		}
	}
}

func TestParseElicitationAnswer(t *testing.T) {
	p := elicitPayload()
	a, norm, err := ParseElicitationAnswer(p, json.RawMessage(`{"action":"accept","content":{"name":"Ada","age":36,"subscribe":true,"color":"red","tags":["a","c"]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if a.Action != ActionAccept || !strings.Contains(string(norm), `"age":36`) || !strings.Contains(string(norm), `"tags":["a","c"]`) {
		t.Fatalf("norm = %s", norm)
	}
	if _, norm, err = ParseElicitationAnswer(p, json.RawMessage(`{"action":"decline"}`)); err != nil || string(norm) != `{"action":"decline"}` {
		t.Fatalf("decline = %s, %v", norm, err)
	}
	for _, bad := range []string{
		`{"action":"accept","content":{}}`,                         // name is required
		`{"action":"accept","content":{"name":"Ada","age":1.5}}`,   // not an integer
		`{"action":"accept","content":{"name":"Ada","age":200}}`,   // above maximum
		`{"action":"accept","content":{"name":""}}`,                // minLength
		`{"action":"accept","content":{"name":"Ada","color":"x"}}`, // not in the enum
		`{"action":"accept","content":{"name":"Ada","tags":["a","b","c"]}}`,
		`{"action":"accept","content":{"name":"Ada","other":1}}`, // unknown field
		`{"action":"accept","content":{"name":7}}`,
		`{"action":"cancel"}`,
		`{"action":"decline","content":{"name":"x"}}`,
		`{"action":"maybe"}`,
	} {
		if _, _, err := ParseElicitationAnswer(p, json.RawMessage(bad)); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v", bad, err)
		}
	}
}

// EXT-10: an elicitation is persisted and answered like a question; the
// outcome maps onto the MCP result.
func TestElicitationRoundTrip(t *testing.T) {
	f := newFixture(t, 0)
	ctx := context.Background()
	id, res := f.ask(ctx, KindElicitation, elicitPayload())
	if h := f.hook(); h != "true:elicitation" {
		t.Fatalf("turn hook = %q", h)
	}
	req := f.ev.last(EventRequested)
	if req["kind"] != "elicitation" || req["required_role"] != "controller" {
		t.Fatalf("requested = %v", req)
	}
	in, _ := f.svc.Get(ctx, id)
	if it := f.item(in.ItemID); it["_type"] != "elicitation" || it["server"] != "forms" || it["message"] != "Who are you?" {
		t.Fatalf("item = %v", it)
	}
	if _, err := f.svc.Answer(ctx, id, "cli", json.RawMessage(`{"action":"accept","content":{"name":"Ada"}}`), AnswerOptions{}); err != nil {
		t.Fatal(err)
	}
	r := f.wait(res)
	if r.err != nil || r.out.State != sqlite.InteractionAnswered {
		t.Fatalf("outcome = %+v", r)
	}
	got := ElicitationResult(r.out)
	if got["action"] != "accept" || got["content"].(map[string]any)["name"] != "Ada" {
		t.Fatalf("result = %v", got)
	}
	if h := f.hook(); h != "false:elicitation" {
		t.Fatalf("turn hook = %q", h)
	}
}

func TestElicitationCancelAndExpiryAnswerCancel(t *testing.T) {
	f := newFixture(t, 0)
	ctx := context.Background()
	id, res := f.ask(ctx, KindElicitation, elicitPayload())
	if _, err := f.svc.Cancel(ctx, id, "cli", ""); err != nil {
		t.Fatal(err)
	}
	if got := ElicitationResult(f.wait(res).out); got["action"] != "cancel" {
		t.Fatalf("cancel result = %v", got)
	}

	g := newFixture(t, 50*time.Millisecond)
	out, err := g.svc.Ask(ctx, Request{SessionID: g.sessID, TurnID: "trn_1", CallID: "call_1", Kind: KindElicitation, Payload: mustJSON(t, elicitPayload())})
	r := askResult{out, err}
	if r.err != nil || r.out.State != sqlite.InteractionExpired || ElicitationResult(r.out)["action"] != "cancel" {
		t.Fatalf("expired = %+v", r)
	}
}

func TestElicitationPayloadValidation(t *testing.T) {
	p := elicitPayload()
	p.Server = ""
	if p.Validate() == nil {
		t.Fatal("empty server accepted")
	}
	p = elicitPayload()
	p.Mode = "url"
	if p.Validate() == nil {
		t.Fatal("url mode without a url accepted")
	}
	p.URL = "javascript:alert(1)"
	if p.Validate() == nil {
		t.Fatal("a url that is not http(s) accepted")
	}
	p.URL, p.RequestedSchema = "https://example.com/authorize?x=1", nil
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, norm, err := ParseElicitationAnswer(p, json.RawMessage(`{"action":"accept"}`)); err != nil || string(norm) != `{"action":"accept"}` {
		t.Fatalf("url accept = %s, %v", norm, err)
	}
	if _, _, err := ParseElicitationAnswer(p, json.RawMessage(`{"action":"accept","content":{"a":1}}`)); err == nil {
		t.Fatal("url accept with content accepted")
	}
	p.Mode = "sideways"
	if p.Validate() == nil {
		t.Fatal("unknown mode accepted")
	}
}

// TestElicitationSignInConfirmPurpose (D353-98): purpose sign_in_confirm
// is a form-mode question with an empty form; sign_in stays url-only.
func TestElicitationSignInConfirmPurpose(t *testing.T) {
	ok := ElicitationPayload{Server: "osrv", Message: "Finish signing in to osrv? …", Mode: "form", Tool: "mcp__osrv__authenticate",
		Purpose: PurposeSignInConfirm, RequestedSchema: json.RawMessage(`{"type":"object","properties":{},"title":"http://127.0.0.1:1"}`)}
	if err := ok.Validate(); err != nil {
		t.Fatalf("sign_in_confirm refused: %v", err)
	}
	withField := ok
	withField.RequestedSchema = json.RawMessage(`{"type":"object","properties":{"a":{"type":"string"}}}`)
	if withField.Validate() == nil {
		t.Fatal("sign_in_confirm with a form field accepted")
	}
	url := ok
	url.Mode, url.URL, url.RequestedSchema = "url", "https://example.com/", nil
	if url.Validate() == nil {
		t.Fatal("sign_in_confirm in url mode accepted")
	}
	form := ok
	form.Purpose = PurposeSignIn
	if form.Validate() == nil {
		t.Fatal("sign_in in form mode accepted")
	}
	other := ok
	other.Purpose = "other"
	if other.Validate() == nil {
		t.Fatal("unknown purpose accepted")
	}
}
