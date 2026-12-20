package homestore_test

import (
	"os"
	"testing"

	"github.com/sxh-io/sxh/internal/providers/fake"
)

// session.list {facts: true} (feature session_list_facts): each session
// carries has_prompt, the first prompt's text and the size of its
// transcript file, what Claude Code 2.1.351's /resume picker shows
// (`25 seconds ago · HEAD · 155.4KB`, the first prompt as the title) and
// filters on (a session nothing was asked in is not listed). Without
// facts the entries are as before.
func TestSessionListFacts(t *testing.T) {
	e := setup(t, nil)
	var caps struct {
		Features []string `json:"features"`
	}
	if err := e.c.Do(ctx(t), "runtime.capabilities", nil, &caps); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range caps.Features {
		found = found || f == "session_list_facts"
	}
	if !found {
		t.Fatal("session_list_facts is not advertised")
	}
	empty, err := e.c.SessionCreate(ctx(t), "empty", e.ws, "")
	if err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"fine"}})
	e.turn(t, "  first prompt of the session\nsecond line  ")
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"fine again"}})
	e.turn(t, "a later prompt")

	type entry struct {
		ID          string  `json:"id"`
		HasPrompt   *bool   `json:"has_prompt"`
		FirstPrompt *string `json:"first_prompt"`
		SizeBytes   *int64  `json:"size_bytes"`
	}
	list := func(params map[string]any) map[string]entry {
		t.Helper()
		var out struct {
			Sessions []entry `json:"sessions"`
		}
		if err := e.c.Do(ctx(t), "session.list", params, &out); err != nil {
			t.Fatal(err)
		}
		by := map[string]entry{}
		for _, s := range out.Sessions {
			by[s.ID] = s
		}
		return by
	}
	path := e.status(t).Session.TranscriptPath
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	got := list(map[string]any{"facts": true})
	s := got[e.sid]
	if s.HasPrompt == nil || !*s.HasPrompt || s.FirstPrompt == nil || *s.FirstPrompt != "first prompt of the session\nsecond line" {
		t.Fatalf("facts of the session with prompts: %+v (first %v)", s, s.FirstPrompt)
	}
	if s.SizeBytes == nil || *s.SizeBytes != fi.Size() || fi.Size() == 0 {
		t.Fatalf("size_bytes = %v, the transcript file has %d bytes", s.SizeBytes, fi.Size())
	}
	if x := got[empty["id"].(string)]; x.HasPrompt == nil || *x.HasPrompt || x.FirstPrompt != nil {
		t.Fatalf("facts of the session without a prompt: %+v", x)
	}
	for id, s := range list(nil) {
		if s.HasPrompt != nil || s.FirstPrompt != nil || s.SizeBytes != nil {
			t.Fatalf("session.list without facts gave them for %s: %+v", id, s)
		}
	}
}
