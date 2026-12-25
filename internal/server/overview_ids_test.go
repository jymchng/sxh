package server_test

import (
	"context"
	"encoding/json"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// session.overview {session_ids} (feature overview_session_ids,
// OWN-121): the answer holds the named sessions only, each as the full
// overview gives it; an unknown id names nothing; the feature is
// advertised.
func TestOverviewSessionIDs(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	a := newSession(t, c, ws, "controller")
	b := newSession(t, c, ws, "controller")
	newSession(t, c, ws, "controller")

	type answer struct {
		Sessions []map[string]any `json:"sessions"`
	}
	read := func(params map[string]any) map[string]map[string]any {
		t.Helper()
		var r answer
		if err := c.Do(ctx, "session.overview", params, &r); err != nil {
			t.Fatalf("session.overview %v: %v", params, err)
		}
		out := map[string]map[string]any{}
		for _, e := range r.Sessions {
			out[e["session_id"].(string)] = e
		}
		return out
	}
	all := read(map[string]any{})
	if len(all) != 3 {
		t.Fatalf("the overview lists %d sessions, want 3", len(all))
	}
	two := read(map[string]any{"session_ids": []string{b, a, "ses_unknown"}})
	if len(two) != 2 {
		t.Fatalf("session_ids [second first unknown] answered %d sessions, want 2", len(two))
	}
	for _, id := range []string{a, b} {
		if !reflect.DeepEqual(two[id], all[id]) {
			x, _ := json.Marshal(two[id])
			y, _ := json.Marshal(all[id])
			t.Errorf("the entry of %s differs from the full overview's:\n%s\n%s", id, x, y)
		}
	}
	if none := read(map[string]any{"session_ids": []string{"ses_unknown"}}); len(none) != 0 {
		t.Errorf("an unknown id answered %d sessions", len(none))
	}
	// An empty list is no filter.
	if got := read(map[string]any{"session_ids": []string{}}); len(got) != 3 {
		t.Errorf("an empty session_ids answered %d sessions, want 3", len(got))
	}
	var caps struct {
		Features []string `json:"features"`
	}
	if err := c.Do(ctx, "runtime.capabilities", nil, &caps); err != nil {
		t.Fatalf("runtime.capabilities: %v", err)
	}
	if !slices.Contains(caps.Features, "overview_session_ids") {
		t.Error("the feature overview_session_ids is not advertised")
	}
}
