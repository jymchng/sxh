package linear

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

const formSchema = `{"type":"object","required":["title","priority"],"properties":{
 "title":{"type":"string","title":"Title","description":"One line"},
 "priority":{"type":"string","enum":["p1","p2"],"enumNames":["High","Low"]},
 "labels":{"type":"array","items":{"enum":["bug","ui","docs"]}},
 "count":{"type":"integer","default":3},
 "notify":{"type":"boolean"},
 "note":{"type":"string"}}}`

func requestForm(l *lin) {
	l.event("interaction.requested", map[string]any{
		"interaction_id": "e1", "kind": "elicitation", "state": "PENDING", "turn_id": "t1",
		"payload": map[string]any{"server": "tracker", "message": "Which ticket?", "mode": "form", "requested_schema": rawJSON(formSchema)},
	})
}

// D345-29 (OWN-034): an MCP form in linear mode, one field per line;
// every choice is read back and the form is reviewed before it is sent.
func TestLinearElicitationForm(t *testing.T) {
	l := newLin(t)
	requestForm(l)
	l.want(l.flush(),
		`MCP input: MCP server "tracker" requests your input`,
		"  Which ticket?",
		"Field 1 of 6: Title (required) - One line",
		"Type the value and Enter. 0 declines the request.")
	in := func(line string) (*Reply, string) {
		r, handled := l.p.Input(l.s, line)
		if !handled {
			t.Fatalf("%q was not taken by the form", line)
		}
		got := l.out.String()
		l.out.Reset()
		return r, got
	}
	if r, got := in(""); r != nil || !strings.Contains(got, "warning: Title is required") {
		t.Fatalf("empty required field: %v %q", r, got)
	}
	_, got := in("Fix login")
	l.want(got, "Selected: Title: Fix login", "Field 2 of 6: priority (required)", "  1. High", "  2. Low", "Type 1-2 and Enter. 0 declines the request.")
	if _, got := in("7"); !strings.Contains(got, `"7" isn't an option. Enter a number between 1 and 2.`) {
		t.Fatalf("out of range: %q", got)
	}
	_, got = in("1")
	l.want(got, "Selected: priority: High", "Field 3 of 6: labels", "  1. bug", "  2. ui", "  3. docs",
		"Type one or more of 1-3 separated by commas, and Enter. Enter alone skips it. 0 declines the request.")
	_, got = in("1, 3")
	l.want(got, "Selected: labels: bug, docs", "Field 4 of 6: count", "Type a number and Enter. Enter alone keeps 3. 0 declines the request.")
	if _, got := in("x"); !strings.Contains(got, "type a whole number") {
		t.Fatalf("not a number: %q", got)
	}
	_, got = in("") // keeps the default
	l.want(got, "Selected: count: 3", "Field 5 of 6: notify", "Type y or n and Enter. Enter alone skips it. 0 declines the request.")
	_, got = in("y")
	l.want(got, "Selected: notify: yes", "Field 6 of 6: note", "Type the value and Enter. Enter alone skips it. 0 declines the request.")
	_, got = in("")
	l.want(got, "Skipped: note", "Review: Title: Fix login; priority: High; labels: bug, docs; count: 3; notify: yes", "  1. Accept", "  2. Decline", "Type 1-2 and Enter.")
	r, _ := in("1")
	want := map[string]any{"action": "accept", "content": map[string]any{
		"title": "Fix login", "priority": "p1", "labels": []string{"bug", "docs"}, "count": float64(3), "notify": true}}
	if r == nil || r.Kind != ReplyAnswer || r.ID != "e1" || !reflect.DeepEqual(r.Answer, want) {
		t.Fatalf("reply = %#v", r)
	}
	// The answer comes back: the outcome is one line.
	l.event("interaction.answered", map[string]any{"interaction_id": "e1", "kind": "elicitation", "state": "ANSWERED",
		"answer": want, "payload": map[string]any{"server": "tracker", "requested_schema": rawJSON(formSchema)}})
	if l.flush(); l.p.Pending() {
		t.Fatal("the prompt stays after the answer")
	}
}

func TestLinearElicitationDeclineAndURL(t *testing.T) {
	l := newLin(t)
	requestForm(l)
	l.flush()
	r, _ := l.p.Input(l.s, "0")
	if r == nil || !reflect.DeepEqual(r.Answer, map[string]any{"action": "decline"}) {
		t.Fatalf("0 declines: %#v", r)
	}

	l = newLin(t)
	l.event("interaction.requested", map[string]any{
		"interaction_id": "e2", "kind": "elicitation", "state": "PENDING",
		"payload": map[string]any{"server": "pay", "message": "Finish in the browser", "mode": "url", "url": "https://example.com/pay"},
	})
	l.want(l.flush(),
		`MCP input: MCP server "pay" requests your input`,
		"  Finish in the browser",
		"  Open this address in a browser: https://example.com/pay",
		"  1. Accept (I am opening it)", "  2. Decline", "Type 1-2 and Enter.")
	r, _ = l.p.Input(l.s, "1")
	if r == nil || !reflect.DeepEqual(r.Answer, map[string]any{"action": "accept"}) {
		t.Fatalf("url accept: %#v", r)
	}
	// The sign-in prompt at a tool call (D349-03): Claude Code's words,
	// and the page with its sentence for a page that does not open.
	l = newLin(t)
	l.event("interaction.requested", map[string]any{
		"interaction_id": "e4", "kind": "elicitation", "state": "PENDING",
		"payload": map[string]any{"server": "linear", "message": `"linear" needs you to sign in to use this tool. Sign in now?`,
			"mode": "url", "url": "https://auth.example/authorize", "purpose": "sign_in"},
	})
	l.want(l.flush(),
		`MCP input: Sign in to "linear"`,
		`  "linear" needs you to sign in to use this tool. Sign in now?`,
		"  If it doesn't open, use this link to the server's sign-in page: https://auth.example/authorize",
		"  1. Accept (I am opening it)", "  2. Decline", "Type 1-2 and Enter.")
	if r, _ := l.p.Input(l.s, "1"); r == nil || !reflect.DeepEqual(r.Answer, map[string]any{"action": "accept"}) {
		t.Fatalf("sign-in accept: %#v", r)
	}
	// A number field takes 0 as a value.
	l = newLin(t)
	l.event("interaction.requested", map[string]any{
		"interaction_id": "e3", "kind": "elicitation", "state": "PENDING",
		"payload": map[string]any{"server": "s", "message": "n", "mode": "form", "requested_schema": rawJSON(`{"type":"object","properties":{"n":{"type":"number"}}}`)},
	})
	l.flush()
	if r, _ := l.p.Input(l.s, "0"); r != nil || !strings.Contains(l.out.String(), "Selected: n: 0") {
		t.Fatalf("0 in a number field: %#v %q", r, l.out.String())
	}
}

func rawJSON(s string) json.RawMessage { return json.RawMessage(s) }
