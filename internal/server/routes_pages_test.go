package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/pages"
	"github.com/sxh-io/sxh/internal/workspace"
)

func rpcCall(t *testing.T, url, token, method string, params any) map[string]any {
	t.Helper()
	body, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	req, _ := http.NewRequest(http.MethodPost, url+"/rpc", strings.NewReader(string(body)))
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	if out["error"] != nil {
		t.Fatalf("%s: %v", method, out["error"])
	}
	res, _ := out["result"].(map[string]any)
	return res
}

// ART-10 (L3): an Artifact publish, the page served by the daemon's HTTP
// server without the protocol token (its unguessable id is the key,
// the Host check still applies), page.* over the protocol, a viewer's
// comment, and an edit republished to the same link.
func TestL3ArtifactRoundTripThroughDaemonHTTP(t *testing.T) {
	d := newGuardDaemon(t, nil, nil)
	ts, token := d.serve(t)
	pm := application.PagesOf(d.Srv.App())
	if pm == nil {
		t.Fatal("pages module not loaded")
	}
	pm.SetHTTPAddr(ts.Listener.Addr().String())

	dir := t.TempDir()
	sess, err := d.Srv.App().SessionCreate(context.Background(), "art", dir, "")
	if err != nil {
		t.Fatal(err)
	}
	ws, _ := workspace.New(dir)
	tool := pm.SessionTool(ws, sess.ID)
	if tool == nil {
		t.Fatal("Artifact not offered with the HTTP server on")
	}
	_ = os.WriteFile(filepath.Join(dir, "plan.html"), []byte("<title>Plan</title><h1>v1</h1>"), 0o644)
	run := func(in map[string]any) (string, map[string]any) {
		raw, _ := json.Marshal(in)
		res, err := tool.Execute(context.Background(), raw)
		if err != nil || res.IsError {
			t.Fatalf("%v: %v %s", in, err, res.Output)
		}
		return res.Output, res.Data
	}
	_, data := run(map[string]any{"file_path": "plan.html"})
	url := data["url"].(string)
	if !strings.HasPrefix(url, ts.URL+pages.RoutePrefix) {
		t.Fatalf("link %s not on the daemon (%s)", url, ts.URL)
	}
	get := func(u, host string) (int, string) {
		req, _ := http.NewRequest(http.MethodGet, u, nil)
		if host != "" {
			req.Host = host
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	if code, body := get(url, ""); code != 200 || !strings.Contains(body, "<h1>v1</h1>") {
		t.Fatalf("GET page: %d %s", code, body)
	}
	if code, _ := get(url, "evil.example:80"); code != http.StatusForbidden {
		t.Fatalf("foreign Host served: %d", code)
	}
	if code, _ := get(ts.URL+"/rpc", ""); code == 200 {
		t.Fatal("the protocol lost its guard")
	}

	list := rpcCall(t, ts.URL, token, "page.list", map[string]any{"session_id": sess.ID})
	pgs := list["pages"].([]any)
	if len(pgs) != 1 || pgs[0].(map[string]any)["url"] != url || list["available"] != true {
		t.Fatalf("page.list: %v", list)
	}
	th := rpcCall(t, ts.URL, token, "page.comment.add", map[string]any{"url": url, "text": "@claude bigger title", "author": "ann"})
	out, _ := run(map[string]any{"action": "comments", "url": url})
	if !strings.Contains(out, "bigger title") || !strings.Contains(out, "activated for Claude") {
		t.Fatalf("comments: %s", out)
	}
	run(map[string]any{"action": "reply", "url": url, "thread_id": th["id"], "text": "Done."})

	run(map[string]any{"action": "read", "url": url})
	_, data = run(map[string]any{"file_path": "plan.html", "url": url, "edits": []map[string]string{{"old_str": "v1", "new_str": "v2"}}})
	if data["url"] != url || data["version"] != 2 {
		t.Fatalf("edit: %v", data)
	}
	if code, body := get(url, ""); code != 200 || !strings.Contains(body, "<h1>v2</h1>") {
		t.Fatalf("GET after edit: %d %s", code, body)
	}
	caps := rpcCall(t, ts.URL, token, "runtime.capabilities", map[string]any{})
	if b, _ := json.Marshal(caps); !strings.Contains(string(b), FeatureArtifactPages) {
		t.Fatalf("capabilities lack %s", FeatureArtifactPages)
	}
}
