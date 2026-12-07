package cli

import "testing"

// HUB-34: `sxh session list` leaves out the sessions that only hold an
// agent hub; --all lists them.
func TestListedSessionsHideHubHolders(t *testing.T) {
	sessions := []map[string]any{
		{"id": "a", "metadata": map[string]any{}},
		{"id": "holder", "metadata": map[string]any{"hub_holder": "1"}},
		{"id": "b"},
		{"id": "was", "metadata": map[string]any{"hub_holder": ""}},
	}
	got := listedSessions(sessions, false)
	if len(got) != 3 || got[0]["id"] != "a" || got[1]["id"] != "b" || got[2]["id"] != "was" {
		t.Fatalf("listed: %v", got)
	}
	if all := listedSessions(sessions, true); len(all) != 4 {
		t.Fatalf("--all: %v", all)
	}
	if empty := listedSessions(nil, false); empty == nil || len(empty) != 0 {
		t.Fatalf("no sessions must print [], got %v", empty)
	}
}
