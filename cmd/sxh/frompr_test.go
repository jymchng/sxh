package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// CONF-154: --from-pr finds the session linked to a pull request by
// number or URL, picks among several with a search term or the list,
// and says so when none is linked.
func TestFromPR(t *testing.T) {
	t.Setenv("PATH", t.TempDir()) // no gh: the repository is not checked
	d := daemontest.Start(t, daemontest.Options{})
	ctx := context.Background()
	link, err := daemonlink.Dial(ctx, daemonlink.Options{Socket: d.Socket, ClientID: "frompr", Heartbeat: 200 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = link.Close() })
	ws := filepath.Join(d.Dir, "ws")
	_ = os.MkdirAll(ws, 0o755)
	mk := func(name, number string) string {
		info, err := link.CreateSession(ctx, name, ws, "")
		if err != nil {
			t.Fatal(err)
		}
		if number != "" {
			if _, err := link.Attach(ctx, info.ID, daemonlink.RoleController); err != nil {
				t.Fatal(err)
			}
			if err := link.Call(ctx, "session.update", map[string]any{"session_id": info.ID, "metadata": map[string]string{
				"pr_url": "https://github.com/acme/w/pull/" + number, "pr_number": number, "pr_repository": "acme/w"}}, nil); err != nil {
				t.Fatal(err)
			}
		}
		return info.ID
	}
	if _, err := fromPR(ctx, link, ws, "", false, nil, nil); err == nil || !strings.Contains(err.Error(), "No conversations linked") {
		t.Fatalf("none: %v", err)
	}
	a := mk("parser fix", "12")
	b := mk("docs update", "34")
	mk("unlinked", "")
	if id, err := fromPR(ctx, link, ws, "12", false, nil, nil); err != nil || id != a {
		t.Fatalf("by number: %s %v", id, err)
	}
	if id, err := fromPR(ctx, link, ws, "https://github.com/acme/w/pull/34", false, nil, nil); err != nil || id != b {
		t.Fatalf("by url: %s %v", id, err)
	}
	if _, err := fromPR(ctx, link, ws, "99", false, nil, nil); err == nil || err.Error() != "No conversations found linked to PR #99" {
		t.Fatalf("missing: %v", err)
	}
	if id, err := fromPR(ctx, link, ws, "docs", false, nil, nil); err != nil || id != b {
		t.Fatalf("search: %s %v", id, err)
	}
	var out bytes.Buffer
	id, err := fromPR(ctx, link, ws, "", true, strings.NewReader("2\n"), &out)
	if err != nil || (id != a && id != b) || !strings.Contains(out.String(), "PR #") {
		t.Fatalf("picker: %s %v %s", id, err, out.String())
	}
}
