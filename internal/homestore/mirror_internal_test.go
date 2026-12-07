package homestore

import (
	"encoding/json"
	"testing"
)

// STORE-15: mcp-needs-auth-cache.json is {"<server>": {"timestamp": ms}}:
// a server that waits for a sign-in is added once, one that no longer
// does is removed, and the servers of other workspaces stay.
func TestMergeNeedsAuth(t *testing.T) {
	read := func(b []byte) map[string]map[string]float64 {
		t.Helper()
		var m map[string]map[string]float64
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatalf("%s: %v", b, err)
		}
		return m
	}
	b := mergeNeedsAuth(nil, []string{"github"}, []string{"files"}, 1000)
	if m := read(b); len(m) != 1 || m["github"]["timestamp"] != 1000 {
		t.Fatalf("first: %s", b)
	}
	// Seen again later: the first time stays. Another server joins.
	b = mergeNeedsAuth(b, []string{"github", "jira"}, nil, 2000)
	if m := read(b); len(m) != 2 || m["github"]["timestamp"] != 1000 || m["jira"]["timestamp"] != 2000 {
		t.Fatalf("second: %s", b)
	}
	// Another workspace reports its own servers: github signed in there
	// is not named, so it stays; jira connected, so it goes.
	b = mergeNeedsAuth(b, nil, []string{"jira", "files"}, 3000)
	if m := read(b); len(m) != 1 || m["github"]["timestamp"] != 1000 {
		t.Fatalf("third: %s", b)
	}
	// A file that does not parse is replaced.
	if m := read(mergeNeedsAuth([]byte("{broken"), []string{"x"}, nil, 5)); len(m) != 1 || m["x"]["timestamp"] != 5 {
		t.Fatalf("broken: %v", m)
	}
	if got := teamName("0f3a9c1e-aaaa-bbbb-cccc-000000000000"); got != "session-0f3a9c1e" {
		t.Fatalf("team name %q", got)
	}
}
