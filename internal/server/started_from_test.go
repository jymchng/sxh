package server_test

import (
	"context"
	"testing"
)

// The agents view's mark (OWN-129, HUB-10) joins the metadata a session
// has and replaces none of it.
func TestStartedFromKeepsTheOtherMetadata(t *testing.T) {
	e := startE1(t, nil)
	ctx := context.Background()
	if err := e.c.Do(ctx, "session.update", map[string]any{"session_id": e.sid, "metadata": map[string]string{"background": "1"}}, nil); err != nil {
		t.Fatal(err)
	}
	if err := e.c.Do(ctx, "session.update", map[string]any{"session_id": e.sid, "merge_metadata": map[string]string{"started_from": "agents_view"}}, nil); err != nil {
		t.Fatal(err)
	}
	var s struct {
		Metadata map[string]string `json:"metadata"`
	}
	if err := e.c.Do(ctx, "session.get", map[string]any{"session_id": e.sid}, &s); err != nil {
		t.Fatal(err)
	}
	if s.Metadata["started_from"] != "agents_view" || s.Metadata["background"] != "1" {
		t.Fatalf("metadata %v", s.Metadata)
	}
}
