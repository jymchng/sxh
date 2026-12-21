package pages

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/workspace"
)

type fixture struct {
	t    *testing.T
	ws   string
	tool *Tool
	srv  *httptest.Server
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root := t.TempDir()
	ws := filepath.Join(root, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	w, err := workspace.New(ws)
	if err != nil {
		t.Fatal(err)
	}
	st := &Store{Dir: filepath.Join(root, "pages")}
	mux := http.NewServeMux()
	mux.Handle(RoutePrefix, st.Handler())
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return &fixture{t: t, ws: ws, srv: srv, tool: &Tool{
		Store: st, Workspace: w, SessionID: "ses_1", CacheDir: filepath.Join(root, "cache"), Session: NewSession(),
		Link: func(id string) string { return URLOf(srv.URL, id) },
	}}
}

func (f *fixture) write(name, content string) {
	f.t.Helper()
	p := filepath.Join(f.ws, name)
	_ = os.MkdirAll(filepath.Dir(p), 0o755)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) call(in map[string]any) tools.Result {
	f.t.Helper()
	raw, _ := json.Marshal(in)
	res, err := f.tool.Execute(context.Background(), raw)
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

func (f *fixture) get(url string) (int, string, http.Header) {
	f.t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b), resp.Header
}

// ART-01: the definition is Claude Code's, edited for sxh's store.
func TestDefinitionIsClaudeCodes(t *testing.T) {
	d := (&Tool{}).Definition()
	if d.Name != "Artifact" || !strings.Contains(d.Description, "a web page that sxh hosts itself") || strings.Contains(d.Description, "claude.ai") {
		t.Fatalf("description: %.300s", d.Description)
	}
	var sch struct {
		Properties map[string]struct {
			Enum []string `json:"enum"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(d.InputSchema, &sch); err != nil {
		t.Fatal(err)
	}
	want := "publish list read list_types comments reply resolve watch unwatch status resume_replies read_db write_db list_files read_file"
	if got := strings.Join(sch.Properties["action"].Enum, " "); got != want {
		t.Fatalf("actions %q", got)
	}
	if strings.Contains(string(d.InputSchema), "claude.ai link") {
		t.Fatal("schema still names claude.ai links")
	}
}

// ART-02..04: publish wraps the page in Claude Code's skeleton, serves it
// under an unguessable id with the viewer's CSP, and a read returns it.
func TestPublishReadServe(t *testing.T) {
	f := newFixture(t)
	f.write("report.html", "<title>Launch Plan</title><style>h1{}</style><h1>Hi</h1>")
	res := f.call(map[string]any{"file_path": "report.html", "icon": "chart", "description": "The plan."})
	if res.IsError || !strings.Contains(res.Output, `Published "Launch Plan" as a new artifact`) {
		t.Fatalf("publish: %s", res.Output)
	}
	url := res.Data["url"].(string)
	id, ok := IDOf(url)
	if !ok || !strings.HasPrefix(url, f.srv.URL+"/artifact/") {
		t.Fatalf("url %s", url)
	}
	code, body, h := f.get(url)
	if code != 200 || !strings.HasPrefix(body, Skeleton) || !strings.Contains(body, "<h1>Hi</h1>") {
		t.Fatalf("GET %d %s", code, body)
	}
	if csp := h.Get("Content-Security-Policy"); !strings.Contains(csp, "sandbox allow-scripts") || strings.Contains(csp, "allow-same-origin") {
		t.Fatalf("CSP %q", csp)
	}
	if code, _, _ := f.get(f.srv.URL + "/artifact/" + strings.Repeat("0", 8) + "-0000-4000-8000-000000000000/"); code != 404 {
		t.Fatalf("unknown id: %d", code)
	}
	read := f.call(map[string]any{"action": "read", "url": id})
	if read.IsError || !strings.Contains(read.Output, "<title>Launch Plan</title>") || strings.Contains(read.Output, Skeleton) || !strings.Contains(read.Output, "writer") {
		t.Fatalf("read: %s", read.Output)
	}
	// Same file path: a redeploy to the same URL.
	f.write("report.html", "<title>Launch Plan</title><h1>Hi again</h1>")
	res2 := f.call(map[string]any{"file_path": "report.html"})
	if res2.Data["url"] != url || res2.Data["version"] != 2 {
		t.Fatalf("redeploy: %s %v", res2.Output, res2.Data)
	}
	list := f.call(map[string]any{"action": "list"})
	if !strings.Contains(list.Output, "Launch Plan") || !strings.Contains(list.Output, url) {
		t.Fatalf("list: %s", list.Output)
	}
}

// ART-05: edits apply all or none and are saved to the file.
func TestPublishEdits(t *testing.T) {
	f := newFixture(t)
	f.write("p.html", "<title>T</title><p>one</p><p>two</p>")
	if r := f.call(map[string]any{"file_path": "p.html", "edits": []map[string]string{{"old_str": "one", "new_str": "uno"}, {"old_str": "missing", "new_str": "x"}}}); !r.IsError || !strings.Contains(r.Output, "Edit 2 of 2") {
		t.Fatalf("bad edit: %s", r.Output)
	}
	if b, _ := os.ReadFile(filepath.Join(f.ws, "p.html")); !strings.Contains(string(b), "one") {
		t.Fatal("a failed edit changed the file")
	}
	r := f.call(map[string]any{"file_path": "p.html", "edits": []map[string]string{{"old_str": "one", "new_str": "uno"}}})
	if r.IsError {
		t.Fatal(r.Output)
	}
	if b, _ := os.ReadFile(filepath.Join(f.ws, "p.html")); !strings.Contains(string(b), "uno") {
		t.Fatal("edits not saved")
	}
	_, body, _ := f.get(r.Data["url"].(string))
	if !strings.Contains(body, "<p>uno</p>") {
		t.Fatal(body)
	}
	if fx := f.tool.CallEffects(json.RawMessage(`{"file_path":"p.html","edits":[{"old_str":"a","new_str":"b"}]}`)); fx[0] != tools.EffectWrite {
		t.Fatal("edits are a write")
	}
}

// ART-06: a publish to an artifact this session has not read is refused
// with the live version; a stale base version conflicts unless forced.
func TestPublishNeedsReadAndConflicts(t *testing.T) {
	f := newFixture(t)
	f.write("a.html", "<title>A</title>v1")
	url := f.call(map[string]any{"file_path": "a.html"}).Data["url"].(string)
	other := *f.tool
	other.Session = NewSession()
	f.write("b.html", "<title>A</title>mine")
	raw, _ := json.Marshal(map[string]any{"file_path": "b.html", "url": url})
	r, _ := other.Execute(context.Background(), raw)
	if !r.IsError || !strings.Contains(r.Output, "has neither read nor published") || !strings.Contains(r.Output, "is saved at") {
		t.Fatalf("unread: %s", r.Output)
	}
	// The refusal counts as the read.
	r, _ = other.Execute(context.Background(), raw)
	if r.IsError {
		t.Fatalf("after refusal: %s", r.Output)
	}
	// The first session is now behind.
	f.write("a.html", "<title>A</title>v3")
	r = f.call(map[string]any{"file_path": "a.html"})
	if !r.IsError || !strings.Contains(r.Output, "changed since") {
		t.Fatalf("conflict: %s", r.Output)
	}
	r = f.call(map[string]any{"file_path": "a.html", "force": true})
	if r.IsError {
		t.Fatalf("force: %s", r.Output)
	}
}

// ART-07: supporting files, list_files and read_file.
func TestFiles(t *testing.T) {
	f := newFixture(t)
	f.write("site/index.html", `<title>S</title><link rel=stylesheet href="style.css">`)
	f.write("site/style.css", "body{color:red}")
	f.write("site/data/a.json", `{"a":1}`)
	r := f.call(map[string]any{"file_path": "site/index.html", "root": "site", "files": map[string]any{"style.css": "style.css", "data/a.json": map[string]any{"from": "data/a.json"}}})
	if r.IsError {
		t.Fatal(r.Output)
	}
	url := r.Data["url"].(string)
	code, body, h := f.get(url + "style.css")
	if code != 200 || body != "body{color:red}" || !strings.HasPrefix(h.Get("Content-Type"), "text/css") {
		t.Fatalf("style.css %d %q %q", code, body, h.Get("Content-Type"))
	}
	lf := f.call(map[string]any{"action": "list_files", "url": url})
	if !strings.Contains(lf.Output, "3 files") || !strings.Contains(lf.Output, "data/a.json") {
		t.Fatalf("list_files: %s", lf.Output)
	}
	rf := f.call(map[string]any{"action": "read_file", "url": url, "path": "data/a.json"})
	if rf.IsError || !strings.Contains(rf.Output, `{"a":1}`) {
		t.Fatalf("read_file: %s", rf.Output)
	}
	// Removing a file it listed is allowed; outside the workspace is not.
	if r := f.call(map[string]any{"file_path": "site/index.html", "files": map[string]any{"data/a.json": nil}}); r.IsError {
		t.Fatal(r.Output)
	}
	if code, _, _ := f.get(url + "data/a.json"); code != 404 {
		t.Fatalf("removed file served: %d", code)
	}
	if r := f.call(map[string]any{"file_path": "/etc/hostname"}); !r.IsError {
		t.Fatal("published a file outside the workspace")
	}
	if r := f.call(map[string]any{"file_path": "site/index.html", "files": map[string]any{"../x": "style.css"}}); !r.IsError {
		t.Fatal("accepted a published path with ..")
	}
}

// ART-08: comments: only activated threads take replies and resolves.
func TestComments(t *testing.T) {
	f := newFixture(t)
	f.write("c.html", "<title>C</title>x")
	url := f.call(map[string]any{"file_path": "c.html"}).Data["url"].(string)
	id, _ := IDOf(url)
	plain, err := f.tool.Store.AddComment(id, CommentRequest{Text: "nice", Author: "ann"})
	if err != nil {
		t.Fatal(err)
	}
	sent, _ := f.tool.Store.AddComment(id, CommentRequest{Text: "@claude make it blue", Author: "bob"})
	c := f.call(map[string]any{"action": "comments", "url": url})
	if !strings.Contains(c.Output, "NOT activated") || !strings.Contains(c.Output, "(sent to you)") {
		t.Fatalf("comments: %s", c.Output)
	}
	if r := f.call(map[string]any{"action": "reply", "url": url, "thread_id": plain.ID, "text": "ok"}); !strings.Contains(r.Output, "not activated") {
		t.Fatalf("reply to plain: %s", r.Output)
	}
	if r := f.call(map[string]any{"action": "reply", "url": url, "thread_id": sent.ID, "text": "Made it blue."}); r.IsError {
		t.Fatal(r.Output)
	}
	if r := f.call(map[string]any{"action": "reply", "url": url, "thread_id": sent.ID, "text": "again"}); !r.IsError {
		t.Fatal("duplicate reply accepted")
	}
	if r := f.call(map[string]any{"action": "resolve", "url": url, "thread_id": sent.ID}); r.IsError || !strings.Contains(r.Output, "resolved by Claude") {
		t.Fatal(r.Output)
	}
	// A viewer's comment through the page's endpoint.
	resp, err := http.Post(url+"_comments", "application/json", strings.NewReader(`{"text":"from the page","send_to_claude":true}`))
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("POST _comments: %v %v", err, resp)
	}
	resp.Body.Close()
}

// ART-09: the database: set, update with delete markers, query, batch
// all or nothing, and the page's HTTP access.
func TestDatabase(t *testing.T) {
	f := newFixture(t)
	f.write("d.html", "<title>D</title>x")
	url := f.call(map[string]any{"file_path": "d.html"}).Data["url"].(string)
	if r := f.call(map[string]any{"action": "write_db", "url": url, "db_op": "set", "collection": "tasks", "doc_id": "t1", "data": map[string]any{"n": 1, "tag": "a", "x": map[string]any{"y": 1}}}); r.IsError {
		t.Fatal(r.Output)
	}
	if r := f.call(map[string]any{"action": "write_db", "url": url, "db_op": "update", "collection": "tasks", "doc_id": "t1", "data": map[string]any{"tag": map[string]any{"__delete__": true}, "x": map[string]any{"z": 2}}}); r.IsError {
		t.Fatal(r.Output)
	}
	g := f.call(map[string]any{"action": "read_db", "url": url, "db_op": "get", "collection": "tasks", "doc_id": "t1"})
	if strings.Contains(g.Output, `"tag"`) || !strings.Contains(g.Output, `"z": 2`) || !strings.Contains(g.Output, `"y": 1`) {
		t.Fatalf("get: %s", g.Output)
	}
	bad := f.call(map[string]any{"action": "write_db", "url": url, "db_op": "batch", "writes": []map[string]any{
		{"op": "set", "collection": "tasks", "doc_id": "t2", "data": map[string]any{"n": 2}},
		{"op": "set", "collection": "tasks", "doc_id": "t3", "data": map[string]any{"n": map[string]any{"__delete__": true}}},
	}})
	if !bad.IsError {
		t.Fatal("batch with a set delete marker accepted")
	}
	if d, _ := f.tool.Store.DBGet(mustID(url), "tasks", "t2"); d != nil {
		t.Fatal("batch was not all or nothing")
	}
	f.call(map[string]any{"action": "write_db", "url": url, "db_op": "batch", "writes": []map[string]any{
		{"op": "set", "collection": "tasks", "doc_id": "t2", "data": map[string]any{"n": 2}},
		{"op": "set", "collection": "tasks", "doc_id": "t3", "data": map[string]any{"n": 3}},
	}})
	q := f.call(map[string]any{"action": "read_db", "url": url, "db_op": "query", "collection": "tasks",
		"query": map[string]any{"where": [][]any{{"n", ">=", 2}}, "order_by": map[string]any{"field": "n", "direction": "desc"}}})
	if q.Data["count"] != 2 || strings.Index(q.Output, `"t3"`) > strings.Index(q.Output, `"t2"`) {
		t.Fatalf("query: %s", q.Output)
	}
	l := f.call(map[string]any{"action": "read_db", "url": url, "db_op": "list", "collection": "tasks", "query": map[string]any{"limit": 2}})
	if l.Data["next_cursor"] != "2" {
		t.Fatalf("list: %v", l.Data)
	}
	// The page's own access over HTTP, and data/users/me.
	req, _ := http.NewRequest(http.MethodPut, url+"_db/data/users/me/p1", strings.NewReader(`{"theme":"dark"}`))
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("PUT: %v %v", err, resp)
	}
	resp.Body.Close()
	if d, _ := f.tool.Store.DBGet(mustID(url), "data/users/"+LocalUser, "p1"); d == nil || d.Data["theme"] != "dark" {
		t.Fatalf("data/users/me: %+v", d)
	}
	if fx := f.tool.CallEffects(json.RawMessage(`{"action":"write_db"}`)); fx[0] != tools.EffectWrite {
		t.Fatal("write_db must ask")
	}
}

func mustID(u string) string { id, _ := IDOf(u); return id }

func TestMarkdownAndMirror(t *testing.T) {
	f := newFixture(t)
	mirror := t.TempDir()
	f.tool.MirrorDir = mirror
	f.write("notes.md", "# Notes\n\n```mermaid\ngraph TD; A-->B\n```\n")
	r := f.call(map[string]any{"file_path": "notes.md"})
	if r.IsError || r.Data["title"] != "notes.md" {
		t.Fatalf("md: %s %v", r.Output, r.Data)
	}
	b, err := os.ReadFile(filepath.Join(mirror, mustID(r.Data["url"].(string)), "index.html"))
	if err != nil || !strings.Contains(string(b), `<pre class="mermaid">`) || !strings.Contains(string(b), "mermaid.esm.min.mjs") {
		t.Fatalf("mirror: %v %.300s", err, b)
	}
}

func TestNotAvailableActions(t *testing.T) {
	f := newFixture(t)
	for _, a := range []string{"list_types", "status"} {
		if r := f.call(map[string]any{"action": a}); r.IsError {
			t.Fatalf("%s: %s", a, r.Output)
		}
	}
	if r := f.call(map[string]any{"action": "resume_replies"}); !r.IsError || !strings.Contains(r.Output, "isn't available") {
		t.Fatal(r.Output)
	}
}

// D347-08: `search` lists the artifacts whose title has every word
// (Claude Code 2.1.347's title search), with (mine) labels as scope
// 'all'; an empty search and a page_token are refused.
func TestListSearchByTitle(t *testing.T) {
	f := newFixture(t)
	f.write("a.html", "<title>Launch Plan Q3</title><p>a</p>")
	f.write("b.html", "<title>Budget review</title><p>b</p>")
	f.call(map[string]any{"file_path": "a.html"})
	f.call(map[string]any{"file_path": "b.html"})
	r := f.call(map[string]any{"action": "list", "search": "plan launch"})
	if r.IsError || !strings.Contains(r.Output, "Launch Plan Q3 (mine)") || strings.Contains(r.Output, "Budget") {
		t.Fatalf("search: %s", r.Output)
	}
	if r := f.call(map[string]any{"action": "list", "search": "nothing here"}); r.IsError || r.Output != `No artifacts match "nothing here".` {
		t.Fatalf("no match: %s", r.Output)
	}
	if r := f.call(map[string]any{"action": "list", "search": "  "}); !r.IsError || r.Output != "`search` is empty — pass the words to look for." {
		t.Fatalf("empty: %s", r.Output)
	}
	if r := f.call(map[string]any{"action": "list", "search": "plan", "page_token": "1"}); !r.IsError || r.Output != "A search has one page — remove `page_token`." {
		t.Fatalf("page_token: %s", r.Output)
	}
	if !strings.Contains(string(Schema()), "list only: words to look for.") {
		t.Fatal("schema lacks search")
	}
}

// Claude Code 2.1.352 (changelog: "Changed the Artifact tool to publish
// pages and files of up to 32 MiB, up from 23 MiB"): a page or a file
// of 32 MiB is published, text or not; one byte more is refused.
func TestPublishLimit32MiB(t *testing.T) {
	s, err := Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const limit = 32 << 20
	big := make([]byte, limit)
	for i := range big {
		big[i] = 'a'
	}
	pg, err := s.Publish(PublishRequest{Title: "t", Page: big[:24<<20], Files: map[string][]byte{"data.bin": big}})
	if err != nil {
		t.Fatalf("a 24 MiB page with a 32 MiB binary file: %v", err)
	}
	over := append(big, 'a')
	if _, err := s.Publish(PublishRequest{ID: pg.ID, BaseVersion: pg.Version, Files: map[string][]byte{"data.bin": over}}); err == nil || !strings.Contains(err.Error(), "the limit is 32MB") {
		t.Fatalf("a binary file over 32 MiB: %v", err)
	}
	if _, err := s.Publish(PublishRequest{Title: "u", Page: over}); err == nil || !strings.Contains(err.Error(), "the limit is 32MB") {
		t.Fatalf("a page over 32 MiB: %v", err)
	}
	if d := (&Tool{}).Definition().Description; !strings.Contains(d, "Limits: 32MB for the page and each file, and standard web media types only;") || !strings.Contains(d, "the rendered page must be 32MB or smaller") {
		t.Error("the tool's description names another limit")
	}
}
