package agents_test

import (
	"bufio"
	"encoding/json"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/pkg/client"
)

// HUB-18: per-principal client preferences. Two clients of the local
// principal share the "hub" document; a write bumps the revision, an
// expected_revision that is stale is refused, and the other connection
// hears client.prefs.changed.
func TestClientPrefsSharedPerPrincipal(t *testing.T) {
	h := start(t)
	caps, err := h.c.Capabilities(h.ctx)
	if err != nil || !caps.Has("client_prefs") || !caps.HasMethod("client.prefs.get") || !caps.HasMethod("client.prefs.set") {
		t.Fatalf("runtime.capabilities lacks client_prefs (%v)", err)
	}
	type prefs struct {
		Key       string          `json:"key"`
		Principal string          `json:"principal"`
		Value     json.RawMessage `json:"value"`
		Revision  int64           `json:"revision"`
		UpdatedBy string          `json:"updated_by"`
		Unchanged bool            `json:"unchanged"`
	}
	var got prefs
	if err := h.c.Do(h.ctx, "client.prefs.get", map[string]any{"key": "hub"}, &got); err != nil {
		t.Fatal(err)
	}
	if got.Principal != "local" || got.Revision != 0 || string(got.Value) != "null" {
		t.Fatalf("empty document %+v", got)
	}

	// A raw second connection listens for the change notification.
	conn, err := net.Dial("unix", h.d.Socket)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	lines := make(chan string, 16)
	go func() {
		sc := bufio.NewScanner(conn)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	if _, err := conn.Write([]byte(`{"jsonrpc":"2.0","id":1,"method":"runtime.health","params":{}}` + "\n")); err != nil {
		t.Fatal(err)
	}
	select {
	case <-lines: // the connection is registered
	case <-time.After(10 * time.Second):
		t.Fatal("no answer on the raw connection")
	}

	value := map[string]any{"pinned": []string{"ses_a"}, "collapsed": []string{"idle"}, "seen": map[string]any{"ses_b": "2026-12-03T10:00:00Z"}}
	var set prefs
	if err := h.c.Do(h.ctx, "client.prefs.set", map[string]any{"key": "hub", "value": value, "expected_revision": 0}, &set); err != nil {
		t.Fatal(err)
	}
	if set.Revision != 1 || set.UpdatedBy == "" {
		t.Fatalf("set %+v", set)
	}
	deadline := time.After(10 * time.Second)
	for heard := false; !heard; {
		select {
		case l, ok := <-lines:
			if !ok {
				t.Fatal("raw connection closed")
			}
			heard = strings.Contains(l, `"client.prefs.changed"`) && strings.Contains(l, `"revision":1`)
		case <-deadline:
			t.Fatal("no client.prefs.changed on the other connection")
		}
	}

	// Another client of the same principal reads the same document.
	other := h.d.Client(t, client.Options{ClientID: "laptop"})
	if err := other.Do(h.ctx, "client.prefs.get", map[string]any{"key": "hub"}, &got); err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(got.Value, &v); err != nil || got.Revision != 1 || v["pinned"].([]any)[0] != "ses_a" {
		t.Fatalf("other client read %+v (%v)", got, err)
	}
	// A stale expected_revision is refused with the current revision.
	err = other.Do(h.ctx, "client.prefs.set", map[string]any{"key": "hub", "value": map[string]any{"pinned": []string{}}, "expected_revision": 0}, nil)
	if err == nil || !strings.Contains(err.Error(), "revision_mismatch") && !strings.Contains(err.Error(), "revision 1") {
		t.Fatalf("stale write: %v", err)
	}
	// The same value again is not a new revision.
	if err := other.Do(h.ctx, "client.prefs.set", map[string]any{"key": "hub", "value": value}, &set); err != nil || !set.Unchanged || set.Revision != 1 {
		t.Fatalf("unchanged write %+v %v", set, err)
	}
	// Bad input.
	for _, bad := range []map[string]any{
		{"key": "Hub!", "value": map[string]any{}},
		{"key": "hub", "value": []int{1}},
	} {
		if err := other.Do(h.ctx, "client.prefs.set", bad, nil); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
}
