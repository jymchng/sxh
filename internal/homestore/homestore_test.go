package homestore_test

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/homestore"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/teams"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

type env struct {
	d   *daemontest.Daemon
	c   *client.Client
	m   *homestore.Module
	ws  string
	sid string
}

func ctx(t *testing.T) context.Context {
	c, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	t.Cleanup(cancel)
	return c
}

func setup(t *testing.T, configure func(*config.Config)) *env {
	t.Helper()
	// Writes run without approval here (the shipped default asks).
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "ask"}}
		c.Tools.OptIn = []string{"TodoWrite"} // the todo tests
		if configure != nil {
			configure(c)
		}
	}})
	ws := filepath.Join(d.Dir, "ws")
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	e := &env{d: d, ws: ws, c: d.Client(t), m: homestore.FromServices(d.App)}
	if e.m == nil {
		t.Fatal("homestore module not loaded")
	}
	created, err := e.c.SessionCreate(ctx(t), "store", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	e.sid = created["id"].(string)
	if _, err := e.c.SessionAttach(ctx(t), e.sid, "admin"); err != nil {
		t.Fatal(err)
	}
	return e
}

// turn submits a prompt and waits for the turn to end.
func (e *env) turn(t *testing.T, input string) {
	t.Helper()
	tr, err := e.c.TurnSubmitWith(ctx(t), e.sid, input, client.SubmitOptions{})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		got, err := e.d.App.TurnGet(context.Background(), e.sid, tr.ID)
		if err == nil && got.Status.Terminal() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("turn %s did not finish", tr.ID)
}

// status asks storage.status for the session (which brings its files
// up to date).
func (e *env) status(t *testing.T) homestore.Status {
	t.Helper()
	var st homestore.Status
	if err := e.c.Do(ctx(t), "storage.status", map[string]any{"session_id": e.sid}, &st); err != nil {
		t.Fatalf("storage.status: %v", err)
	}
	return st
}

func readRows(t *testing.T, path string) []map[string]any {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatalf("transcript: %v", err)
	}
	defer f.Close()
	var rows []map[string]any
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for sc.Scan() {
		var r map[string]any
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatalf("transcript line %q: %v", sc.Text(), err)
		}
		rows = append(rows, r)
	}
	return rows
}

// eventually polls cond (the files are written by an event listener,
// after the fact).
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("never: %s", what)
}

func exists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// STORE-05: a session's conversation is written to
// projects/<slug>/<session>.jsonl in Claude Code's row shape, and the
// features are advertised.
func TestTranscriptFileHasClaudeCodeRows(t *testing.T) {
	e := setup(t, nil)
	var caps struct {
		Features []string `json:"features"`
	}
	if err := e.c.Do(ctx(t), "runtime.capabilities", nil, &caps); err != nil {
		t.Fatal(err)
	}
	for _, f := range homestore.Features {
		found := false
		for _, g := range caps.Features {
			found = found || g == f
		}
		if !found {
			t.Errorf("feature %s not advertised", f)
		}
	}
	if err := os.WriteFile(filepath.Join(e.ws, "a.txt"), []byte("one\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "rd1", Tool: "Read", Args: json.RawMessage(`{"file_path":"a.txt"}`)},
		fake.TextStep{Chunks: []string{"it says one"}},
	)
	e.turn(t, "what does a.txt say?")

	st := e.status(t)
	want := filepath.Join(e.d.Dir, "projects", sxhhome.ProjectSlug(e.ws), e.sid+".jsonl")
	if st.Session == nil || st.Session.TranscriptPath != want {
		t.Fatalf("transcript_path = %+v, want %s", st.Session, want)
	}
	if st.Dir != e.d.Dir || !st.Session.Exists["transcript_path"] {
		t.Fatalf("status = %+v", st)
	}
	if fi, err := os.Stat(want); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("transcript mode: %v %v", fi, err)
	}
	// The facts follow the end of the turn (an event listener writes them).
	eventually(t, "the facts after the turn", func() bool { return strings.HasPrefix(factTail(t, want), "last-prompt,") })
	rows := readRows(t, want)
	var types []string
	var prev string
	for _, r := range rows {
		typ, _ := r["type"].(string)
		types = append(types, typ)
		uuid, _ := r["uuid"].(string)
		if uuid == "" {
			continue // a session fact
		}
		for _, k := range []string{"timestamp", "sessionId", "cwd", "version", "userType", "entrypoint", "sxh"} {
			if _, ok := r[k]; !ok {
				t.Errorf("row %s lacks %s", uuid, k)
			}
		}
		if r["sessionId"] != e.sid || r["cwd"] != e.ws || r["isSidechain"] != false {
			t.Errorf("row %s: %v", uuid, r)
		}
		if prev == "" {
			if r["parentUuid"] != nil {
				t.Errorf("first row has parent %v", r["parentUuid"])
			}
		} else if r["parentUuid"] != prev {
			t.Errorf("row %s parent = %v, want %s", uuid, r["parentUuid"], prev)
		}
		prev = uuid
	}
	joined := strings.Join(types, ",")
	for _, w := range []string{"user", "assistant", "last-prompt"} {
		if !strings.Contains(joined, w) {
			t.Errorf("row types %s lack %s", joined, w)
		}
	}
	// The prompt, the tool call, its result and the answer, in Claude
	// Code's message shapes.
	var sawPrompt, sawUse, sawResult, sawText, sawLast bool
	for _, r := range rows {
		msg, _ := r["message"].(map[string]any)
		switch r["type"] {
		case "user":
			if s, ok := msg["content"].(string); ok && s == "what does a.txt say?" {
				sawPrompt = msg["role"] == "user"
			}
			if blocks, ok := msg["content"].([]any); ok {
				b := blocks[0].(map[string]any)
				if b["type"] == "tool_result" && b["tool_use_id"] == "rd1" {
					sawResult = strings.Contains(b["content"].(string), "one")
				}
			}
		case "assistant":
			b := msg["content"].([]any)[0].(map[string]any)
			if b["type"] == "tool_use" && b["id"] == "rd1" && b["name"] == "Read" {
				in, _ := b["input"].(map[string]any)
				sawUse = in["file_path"] == "a.txt"
			}
			if b["type"] == "text" && b["text"] == "it says one" {
				sawText = true
			}
		case "last-prompt":
			sawLast = r["lastPrompt"] == "what does a.txt say?" && r["sessionId"] == e.sid
		}
	}
	if !sawPrompt || !sawUse || !sawResult || !sawText || !sawLast {
		t.Fatalf("prompt=%v use=%v result=%v text=%v last=%v in %s", sawPrompt, sawUse, sawResult, sawText, sawLast, joined)
	}

	// A second turn appends; nothing is written twice.
	n := len(rows)
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"again"}})
	e.turn(t, "and again")
	e.status(t)
	rows = readRows(t, want)
	if len(rows) <= n {
		t.Fatalf("rows %d -> %d", n, len(rows))
	}
	seen := map[string]bool{}
	for _, r := range rows {
		if u, _ := r["uuid"].(string); u != "" {
			if seen[u] {
				t.Fatalf("row %s written twice", u)
			}
			seen[u] = true
		}
	}

	// A removed file is written again from the start (the database is
	// the source of truth).
	if err := os.Remove(want); err != nil {
		t.Fatal(err)
	}
	e.status(t)
	again := readRows(t, want)
	if len(again) < len(seen) {
		t.Fatalf("rewritten transcript has %d rows, want at least %d", len(again), len(seen))
	}
}

// STORE-06: the task list is tasks/<session>/<n>.json (TaskCreate,
// Claude Code's files, written by the task store).
func TestTaskFiles(t *testing.T) {
	e := setup(t, nil)
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "tc1", Tool: "TaskCreate", Args: json.RawMessage(`{"subject":"Run the tests","description":"Run them."}`)},
		fake.ToolCallStep{CallID: "tc2", Tool: "TaskCreate", Args: json.RawMessage(`{"subject":"Ship","description":"Ship it."}`)},
		fake.TextStep{Chunks: []string{"planned"}},
	)
	e.turn(t, "plan it")
	task := filepath.Join(e.m.Layout().Tasks(e.sid), "2.json")
	eventually(t, "task file", func() bool { return exists(task) })
	b, _ := os.ReadFile(task)
	var tk map[string]any
	if err := json.Unmarshal(b, &tk); err != nil || tk["id"] != "2" || tk["subject"] != "Ship" || tk["status"] != "pending" {
		t.Fatalf("task = %s (%v)", b, err)
	}
}

// STORE-05: a rename is a custom-title row and custom-title.json;
// STORE-06: the TodoWrite list (CLAUDE_CODE_ENABLE_TASKS=false) is
// todos/<session>-agent-<session>.json; STORE-08: jobs/<short>/state.json.
func TestTitleTodosAndJobState(t *testing.T) {
	t.Setenv("CLAUDE_CODE_ENABLE_TASKS", "false")
	e := setup(t, nil)
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "td1", Tool: "TodoWrite", Args: json.RawMessage(
			`{"todos":[{"content":"Run the tests","activeForm":"Running the tests","status":"in_progress"},{"content":"Ship","activeForm":"Shipping","status":"pending"}]}`)},
		fake.TextStep{Chunks: []string{"planned"}},
	)
	e.turn(t, "plan it")
	l := e.m.Layout()
	todos := l.Todos(e.sid)
	eventually(t, "todo file", func() bool { return exists(todos) })
	b, _ := os.ReadFile(todos)
	var list []map[string]any
	if err := json.Unmarshal(b, &list); err != nil || len(list) != 2 {
		t.Fatalf("todos = %s (%v)", b, err)
	}
	if list[0]["content"] != "Run the tests" || list[0]["activeForm"] != "Running the tests" || list[0]["status"] != "in_progress" {
		t.Fatalf("todo[0] = %v", list[0])
	}
	if filepath.Base(todos) != e.sid+"-agent-"+e.sid+".json" {
		t.Fatalf("todo file name %s", todos)
	}

	if _, err := e.d.App.SessionUpdate(ctx(t), e.sid, "Release work", nil); err != nil {
		t.Fatal(err)
	}
	st := e.status(t)
	title := filepath.Join(st.Session.SessionDir, "custom-title.json")
	b, err := os.ReadFile(title)
	if err != nil {
		t.Fatal(err)
	}
	var ct map[string]string
	if json.Unmarshal(b, &ct) != nil || ct["customTitle"] != "Release work" || ct["by"] != "user" || ct["at"] == "" {
		t.Fatalf("custom-title.json = %s", b)
	}
	found := false
	for _, r := range readRows(t, st.Session.TranscriptPath) {
		if r["type"] == "custom-title" && r["customTitle"] == "Release work" {
			found = true
		}
	}
	if !found {
		t.Fatal("no custom-title row")
	}

	job := filepath.Join(l.Job(runtimedir.SessionShort(e.sid)), "state.json")
	eventually(t, "job state with the new name", func() bool {
		b, err := os.ReadFile(job)
		return err == nil && bytes.Contains(b, []byte(`"Release work"`))
	})
	b, _ = os.ReadFile(job)
	var js map[string]any
	if err := json.Unmarshal(b, &js); err != nil {
		t.Fatal(err)
	}
	if js["sessionId"] != e.sid || js["cwd"] != e.ws || js["nameSource"] != "user" || js["intent"] != "plan it" || js["state"] == "" {
		t.Fatalf("job state = %s", b)
	}
	// Claude Code's other keys: tokens, children null, output.result once
	// idle, inFlight {tasks, kinds} while a schedule is live.
	if _, ok := js["tokens"]; !ok {
		t.Fatalf("no tokens: %s", b)
	}
	if c, ok := js["children"]; !ok || c != nil {
		t.Fatalf("children: %s", b)
	}
	if _, err := e.c.ScheduleCreate(ctx(t), e.sid, "check the build", client.ScheduleCreateOptions{Cron: "*/30 * * * *"}); err != nil {
		t.Fatal(err)
	}
	eventually(t, "inFlight with the schedule", func() bool {
		b, err := os.ReadFile(job)
		return err == nil && bytes.Contains(b, []byte(`"session_cron"`)) && bytes.Contains(b, []byte(`"tasks": 1`))
	})
	b, _ = os.ReadFile(job)
	js = nil
	_ = json.Unmarshal(b, &js)
	if out, _ := js["output"].(map[string]any); js["state"] != "working" && (out == nil || out["result"] == "") {
		t.Fatalf("no output.result: %s", b)
	}
}

// STORE-07: every version of a file kept for rewind has a file under
// file-history/<session>/<hash>@v<n>.
func TestFileHistoryFiles(t *testing.T) {
	e := setup(t, nil)
	if err := os.WriteFile(filepath.Join(e.ws, "f.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "r1", Tool: "Read", Args: json.RawMessage(`{"file_path":"f.txt"}`)},
		fake.ToolCallStep{CallID: "w1", Tool: "Write", Args: json.RawMessage(`{"file_path":"f.txt","content":"v2\n"}`)},
		fake.TextStep{Chunks: []string{"written"}},
	)
	e.turn(t, "rewrite f.txt")
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "w2", Tool: "Write", Args: json.RawMessage(`{"file_path":"f.txt","content":"v3\n"}`)},
		fake.TextStep{Chunks: []string{"written"}},
	)
	e.turn(t, "rewrite it again")
	if b, _ := os.ReadFile(filepath.Join(e.ws, "f.txt")); string(b) != "v3\n" {
		t.Fatalf("f.txt = %q", b)
	}
	st := e.status(t)
	dir := st.Session.FileHistory
	ents, err := os.ReadDir(dir)
	if err != nil || len(ents) != 2 {
		t.Fatalf("file-history: %v %v", ents, err)
	}
	got := map[string]string{}
	var stem string
	for _, en := range ents {
		name := en.Name()
		at := strings.Index(name, "@v")
		if at != 16 {
			t.Fatalf("backup name %s", name)
		}
		if stem != "" && stem != name[:at] {
			t.Fatalf("two stems for one path: %s %s", stem, name)
		}
		stem = name[:at]
		b, _ := os.ReadFile(filepath.Join(dir, name))
		got[name[at+1:]] = string(b)
	}
	if got["v1"] != "v1\n" || got["v2"] != "v2\n" {
		t.Fatalf("versions = %v", got)
	}
}

// STORE-09: the project's entry of the global file carries the last
// session's figures with Claude Code's keys.
func TestGlobalFileProjectState(t *testing.T) {
	e := setup(t, nil)
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"hello"}})
	e.turn(t, "first prompt of the session")
	l := e.m.Layout()
	eventually(t, "project state", func() bool {
		g, err := l.ReadGlobal()
		if err != nil {
			return false
		}
		p, ok := g.Projects[e.ws]
		return ok && p.LastSessionID == e.sid
	})
	g, err := l.ReadGlobal()
	if err != nil {
		t.Fatal(err)
	}
	p := g.Projects[e.ws]
	if p.LastSessionFirstPrompt != "first prompt of the session" || p.LastStartTime == 0 || p.LastGracefulShutdown == nil || !*p.LastGracefulShutdown {
		t.Fatalf("project state = %+v", p)
	}
	if fi, err := os.Stat(l.GlobalFile()); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("global file mode: %v %v", fi, err)
	}
	b, _ := os.ReadFile(l.GlobalFile())
	for _, k := range []string{`"lastSessionId"`, `"lastCost"`, `"lastModelUsage"`, `"lastTotalInputTokens"`, `"lastLinesAdded"`} {
		if !bytes.Contains(b, []byte(k)) {
			t.Errorf("global file lacks %s", k)
		}
	}
}

// STORE-10: deleting a session removes every file kept for it.
func TestDeleteRemovesSessionFiles(t *testing.T) {
	e := setup(t, nil)
	if err := os.WriteFile(filepath.Join(e.ws, "f.txt"), []byte("v1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "td1", Tool: "TaskCreate", Args: json.RawMessage(`{"subject":"One","description":"One."}`)},
		fake.ToolCallStep{CallID: "r1", Tool: "Read", Args: json.RawMessage(`{"file_path":"f.txt"}`)},
		fake.ToolCallStep{CallID: "w1", Tool: "Write", Args: json.RawMessage(`{"file_path":"f.txt","content":"v2\n"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	e.turn(t, "do it")
	st := e.status(t)
	f := st.Session
	l := e.m.Layout()
	job := l.Job(runtimedir.SessionShort(e.sid))
	eventually(t, "files of the session", func() bool {
		return exists(f.TranscriptPath) && exists(f.Tasks) && exists(f.FileHistory) && exists(job)
	})
	if _, err := e.c.SessionArchive(ctx(t), e.sid, ""); err != nil {
		t.Fatal(err)
	}
	// Let the listener finish with the archive before the delete.
	eventually(t, "job state after archive", func() bool {
		b, err := os.ReadFile(filepath.Join(job, "state.json"))
		return err == nil && bytes.Contains(b, []byte(`"stopped"`))
	})
	if _, err := e.c.SessionDelete(ctx(t), e.sid); err != nil {
		t.Fatal(err)
	}
	var left []string
	removed := func() bool {
		left = nil
		for _, p := range []string{f.TranscriptPath, f.SessionDir, f.Todos, f.Tasks, f.FileHistory, job} {
			if exists(p) {
				left = append(left, p+" "+listing(p))
			}
		}
		return len(left) == 0
	}
	deadline := time.Now().Add(20 * time.Second)
	for !removed() {
		if time.Now().After(deadline) {
			t.Fatalf("files still there after the delete:\n%s", strings.Join(left, "\n"))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// listing names what a directory holds (empty for a file), for a
// failure message.
func listing(p string) string {
	ents, err := os.ReadDir(p)
	if err != nil {
		return ""
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	return "[" + strings.Join(names, " ") + "]"
}

// STORE-11: cleanupPeriodDays. Without the setting nothing is deleted;
// with it, sessions idle for longer go with their files, .last-cleanup
// is written, and sessions with recent activity stay.
func TestRetentionSweep(t *testing.T) {
	t.Setenv("SXH_SETTINGS_USER_FILE", filepath.Join(t.TempDir(), "settings.json"))
	e := setup(t, nil)
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"old answer"}})
	e.turn(t, "old prompt")
	old := e.status(t).Session

	// Not configured: Claude Code's default of 30 days applies. A
	// session of today stays, and the sweep is recorded.
	var res homestore.CleanupResult
	if err := e.c.Do(ctx(t), "storage.cleanup", nil, &res); err != nil {
		t.Fatal(err)
	}
	if homestore.DefaultCleanupPeriodDays != 30 || res.PeriodDays != 30 || res.Configured || res.Paused != "" ||
		res.Sessions != 0 || !exists(old.TranscriptPath) {
		t.Fatalf("unconfigured sweep = %+v", res)
	}
	if e.m.LastCleanup().IsZero() || !exists(e.m.Layout().LastCleanup()) {
		t.Fatal(".last-cleanup not written")
	}

	// Age the session by 40 days, then keep 30.
	past := time.Now().Add(-40 * 24 * time.Hour)
	db := e.d.App.DB().SQL()
	age := func() {
		for _, q := range []string{
			`UPDATE sessions SET updated_at=? WHERE id=?`,
			`UPDATE conversation_items SET created_at=? WHERE session_id=?`,
			`UPDATE turns SET created_at=? WHERE session_id=?`,
		} {
			if _, err := db.Exec(q, past.UnixNano(), e.sid); err != nil {
				t.Fatalf("%s: %v", q, err)
			}
		}
	}
	stale := filepath.Join(e.m.Layout().PasteCache(), "0123456789abcdef.txt")
	fresh := filepath.Join(e.m.Layout().PasteCache(), "fedcba9876543210.txt")
	for _, p := range []string{stale, fresh} {
		if err := sxhhome.WriteFileAtomic(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(stale, past, past); err != nil {
		t.Fatal(err)
	}
	// A second, recent session stays.
	created, err := e.c.SessionCreate(ctx(t), "recent", e.ws, "")
	if err != nil {
		t.Fatal(err)
	}
	recent := created["id"].(string)

	if _, err := e.c.SettingsUpdate(ctx(t), e.sid, "user", "cleanupPeriodDays", "set", 30); err != nil {
		t.Fatalf("settings.update: %v", err)
	}
	// An attached session is never swept.
	age()
	if err := e.c.Do(ctx(t), "storage.cleanup", nil, &res); err != nil {
		t.Fatal(err)
	}
	if res.PeriodDays != 30 || res.Sessions != 0 {
		t.Fatalf("sweep with a client attached = %+v", res)
	}
	if err := e.c.Detach(ctx(t), e.sid); err != nil {
		t.Fatal(err)
	}
	age()
	if err := e.c.Do(ctx(t), "storage.cleanup", nil, &res); err != nil {
		t.Fatal(err)
	}
	if res.PeriodDays != 30 || res.Sessions != 1 {
		t.Fatalf("sweep = %+v", res)
	}
	if _, err := e.d.App.SessionGet(ctx(t), e.sid); err == nil {
		t.Fatal("old session still there")
	}
	if _, err := e.d.App.SessionGet(ctx(t), recent); err != nil {
		t.Fatalf("recent session gone: %v", err)
	}
	if exists(old.TranscriptPath) || exists(stale) || !exists(fresh) {
		t.Fatalf("transcript=%v stale=%v fresh=%v", exists(old.TranscriptPath), exists(stale), exists(fresh))
	}
	var st homestore.Status
	if err := e.c.Do(ctx(t), "storage.status", nil, &st); err != nil {
		t.Fatal(err)
	}
	if st.Retention.PeriodDays != 30 || !st.Retention.Configured || st.Retention.LastCleanup == "" ||
		st.Retention.DefaultDays != 30 || st.Retention.Paused != "" {
		t.Fatalf("retention = %+v", st.Retention)
	}
}

// The retention sweep keeps the folder and the task list of a live
// session's agent team (named teams.Name: "session-" and the first eight
// characters after "ses_"), however old; leftovers of teams whose
// session is gone, and the folders the removed team mirror named
// "session-ses_XXXX", go.
func TestRetentionSweepKeepsLiveTeams(t *testing.T) {
	t.Setenv("SXH_SETTINGS_USER_FILE", filepath.Join(t.TempDir(), "settings.json"))
	e := setup(t, nil)
	root := e.m.Layout().Root
	team := teams.Name(e.sid)
	if !strings.HasPrefix(e.sid, "ses_") || team != "session-"+e.sid[4:12] {
		t.Fatalf("team of %s = %q", e.sid, team)
	}
	legacy := "session-" + e.sid[:8] // the removed mirror's name
	past := time.Now().Add(-40 * 24 * time.Hour)
	paths := map[string]string{
		"live team":       filepath.Join(root, "teams", team),
		"live task list":  filepath.Join(root, "tasks", team),
		"own task list":   filepath.Join(root, "tasks", e.sid),
		"mirror folder":   filepath.Join(root, "teams", legacy),
		"ended team":      filepath.Join(root, "teams", "session-0f3a9c1e"),
		"ended task list": filepath.Join(root, "tasks", "session-0f3a9c1e"),
		"gone session":    filepath.Join(root, "tasks", "ses_0000000000000000000000ff"),
	}
	for _, p := range paths {
		if err := os.MkdirAll(filepath.Join(p, "inboxes"), 0o700); err != nil {
			t.Fatal(err)
		}
		for _, f := range []string{filepath.Join(p, "config.json"), filepath.Join(p, "inboxes"), p} {
			if filepath.Base(f) == "config.json" {
				if err := os.WriteFile(f, []byte("{\"name\":\"kept\"}\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chtimes(f, past, past); err != nil {
				t.Fatal(err)
			}
		}
	}
	var res homestore.CleanupResult
	if err := e.c.Do(ctx(t), "storage.cleanup", nil, &res); err != nil {
		t.Fatal(err)
	}
	for what, want := range map[string]bool{
		"live team": true, "live task list": true, "own task list": true,
		"mirror folder": false, "ended team": false, "ended task list": false, "gone session": false,
	} {
		if got := exists(paths[what]); got != want {
			t.Errorf("%s after the sweep: exists=%v, want %v (%s)", what, got, want, paths[what])
		}
	}
	if b, _ := os.ReadFile(filepath.Join(paths["live team"], "config.json")); string(b) != "{\"name\":\"kept\"}\n" {
		t.Fatalf("the live team's config changed: %q", b)
	}
}

// STORE-11: without cleanupPeriodDays the default is Claude Code's 30
// days; a configured longer period keeps what the default would delete;
// and the sweep is paused, and not recorded, while a settings file has
// errors.
func TestRetentionDefaultAndPause(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	t.Setenv("SXH_SETTINGS_USER_FILE", file)
	e := setup(t, nil)
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"old answer"}})
	e.turn(t, "old prompt")
	path := e.status(t).Session.TranscriptPath
	if err := e.c.Detach(ctx(t), e.sid); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-40 * 24 * time.Hour)
	db := e.d.App.DB().SQL()
	for _, q := range []string{
		`UPDATE sessions SET updated_at=? WHERE id=?`,
		`UPDATE conversation_items SET created_at=? WHERE session_id=?`,
		`UPDATE turns SET created_at=? WHERE session_id=?`,
	} {
		if _, err := db.Exec(q, past.UnixNano(), e.sid); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	sweep := func() homestore.CleanupResult {
		t.Helper()
		var res homestore.CleanupResult
		if err := e.c.Do(ctx(t), "storage.cleanup", nil, &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	status := func() homestore.Retention {
		t.Helper()
		var st homestore.Status
		if err := e.c.Do(ctx(t), "storage.status", nil, &st); err != nil {
			t.Fatal(err)
		}
		return st.Retention
	}
	// The sweep the daemon runs at start (in the background, after the
	// backfill) records itself; it is waited for, else it could write
	// .last-cleanup after the removal below (seen under -cover).
	for deadline := time.Now().Add(10 * time.Second); !exists(e.m.Layout().LastCleanup()); {
		if time.Now().After(deadline) {
			t.Fatal("the sweep at start was not recorded")
		}
		time.Sleep(10 * time.Millisecond)
	}
	_ = os.Remove(e.m.Layout().LastCleanup())

	// A settings file that does not parse: nothing is deleted, the
	// sweep is not recorded, and the status says why.
	if err := os.WriteFile(file, []byte(`{"cleanupPeriodDays": 3650,`), 0o600); err != nil {
		t.Fatal(err)
	}
	res := sweep()
	if res.Paused == "" || res.PeriodDays != 0 || res.Sessions != 0 || res.Files != 0 {
		t.Fatalf("sweep with a broken settings file = %+v", res)
	}
	if _, err := e.d.App.SessionGet(ctx(t), e.sid); err != nil || !exists(path) {
		t.Fatalf("deleted while paused: %v", err)
	}
	if exists(e.m.Layout().LastCleanup()) {
		t.Fatal("a paused sweep was recorded")
	}
	if r := status(); r.Paused == "" || r.PeriodDays != 0 || r.DefaultDays != 30 {
		t.Fatalf("status while paused = %+v", r)
	}

	// A longer period keeps the session the default would delete.
	if err := os.WriteFile(file, []byte(`{"cleanupPeriodDays": 3650}`), 0o600); err != nil {
		t.Fatal(err)
	}
	res = sweep()
	if res.Paused != "" || res.PeriodDays != 3650 || !res.Configured || res.Sessions != 0 {
		t.Fatalf("sweep with 3650 days = %+v", res)
	}
	if _, err := e.d.App.SessionGet(ctx(t), e.sid); err != nil {
		t.Fatalf("deleted with 3650 days: %v", err)
	}

	// Not set: 30 days, and the session of 40 days ago goes.
	if err := os.WriteFile(file, []byte(`{}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if r := status(); r.Paused != "" || r.PeriodDays != 30 || r.Configured {
		t.Fatalf("status with the default = %+v", r)
	}
	res = sweep()
	if res.Paused != "" || res.PeriodDays != 30 || res.Configured || res.Sessions != 1 {
		t.Fatalf("sweep with the default = %+v", res)
	}
	if _, err := e.d.App.SessionGet(ctx(t), e.sid); err == nil || exists(path) {
		t.Fatal("the old session is still there")
	}
	if !exists(e.m.Layout().LastCleanup()) {
		t.Fatal(".last-cleanup not written")
	}
}

// STORE-05: after a restart the transcripts of sessions that fell
// behind are completed.
func TestBackfillAtStart(t *testing.T) {
	e := setup(t, nil)
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"answer"}})
	e.turn(t, "question")
	path := e.status(t).Session.TranscriptPath
	e.d.Stop()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	e.d.Restart(t)
	eventually(t, "transcript rewritten at start", func() bool {
		b, err := os.ReadFile(path)
		return err == nil && bytes.Contains(b, []byte(`"question"`)) && bytes.Contains(b, []byte(`"answer"`))
	})
}

// STORE-12: a SessionStart hook receives transcript_path and an
// environment file (SXH_ENV_FILE / CLAUDE_ENV_FILE) under
// session-env/<session>/; what it exports there reaches the session's
// shell commands.
func TestHookTranscriptPathAndEnvFile(t *testing.T) {
	payload := filepath.Join(t.TempDir(), "payload.json")
	e := setup(t, func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "allow"}}
		c.Hooks.SessionStart = config.HookList{{Command: `cat > ` + payload + `; test "$SXH_ENV_FILE" = "$CLAUDE_ENV_FILE" && echo 'export STORE_GREETING="hello from the hook"' >> "$CLAUDE_ENV_FILE"`}}
	})
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "sh1", Tool: "Bash", Args: json.RawMessage(`{"command":"printf '%s' \"$STORE_GREETING\" > greeting.txt","timeout":30000,"description":"Write the greeting"}`)},
		fake.TextStep{Chunks: []string{"done"}},
	)
	e.turn(t, "greet")
	b, err := os.ReadFile(payload)
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	if err := json.Unmarshal(b, &p); err != nil {
		t.Fatalf("payload %s: %v", b, err)
	}
	want := filepath.Join(e.d.Dir, "projects", sxhhome.ProjectSlug(e.ws), e.sid+".jsonl")
	if p["transcript_path"] != want || p["session_id"] != e.sid || p["hook_event_name"] != "SessionStart" {
		t.Fatalf("payload = %s, want transcript_path %s", b, want)
	}
	envFile := filepath.Join(e.m.Layout().SessionEnv(e.sid), "sessionstart-hook-0.sh")
	if data, err := os.ReadFile(envFile); err != nil || !bytes.Contains(data, []byte("STORE_GREETING")) {
		t.Fatalf("env file %s: %q %v", envFile, data, err)
	}
	if fi, _ := os.Stat(envFile); fi.Mode().Perm() != 0o600 {
		t.Fatalf("env file mode %v", fi.Mode())
	}
	got, err := os.ReadFile(filepath.Join(e.ws, "greeting.txt"))
	if err != nil || string(got) != "hello from the hook" {
		t.Fatalf("greeting.txt = %q (%v)", got, err)
	}
}

// STORE-05: a subagent's conversation is a sidechain file in the
// subagents/ folder of the session it works for, with a .meta.json
// beside it (Claude Code's agent-<id>.jsonl and agent-<id>.meta.json).
func TestSubagentTranscriptAndMeta(t *testing.T) {
	e := setup(t, func(c *config.Config) { c.Agents.DisableBackgroundTasks = true })
	args, _ := json.Marshal(map[string]any{"description": "look around", "prompt": "STORECHILD look"})
	e.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{
		{Name: "parent", Match: "^delegate$", Steps: []fake.ScriptStep{
			{ToolCalls: []fake.ToolCall{{ID: "t1", Name: "Agent", Args: args}}},
			{Text: []string{"delegated"}},
		}},
		{Name: "child", Match: "^STORECHILD", Steps: []fake.ScriptStep{{Text: []string{"child report"}}}},
	}})
	e.turn(t, "delegate")
	parent := e.status(t).Session
	dir := filepath.Join(parent.SessionDir, "subagents")
	var transcript string
	eventually(t, "subagent transcript", func() bool {
		matches, _ := filepath.Glob(filepath.Join(dir, "agent-*.jsonl"))
		if len(matches) != 1 {
			return false
		}
		b, _ := os.ReadFile(matches[0])
		transcript = matches[0]
		return bytes.Contains(b, []byte("child report"))
	})
	child := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(transcript), "agent-"), ".jsonl")
	for _, r := range readRows(t, transcript) {
		if u, _ := r["uuid"].(string); u == "" {
			continue
		}
		if r["isSidechain"] != true || r["sessionId"] != e.sid || r["agentId"] != child {
			t.Fatalf("subagent row = %v", r)
		}
	}
	meta := strings.TrimSuffix(transcript, ".jsonl") + ".meta.json"
	var m map[string]any
	eventually(t, "subagent meta", func() bool {
		b, err := os.ReadFile(meta)
		if err != nil || json.Unmarshal(b, &m) != nil {
			return false
		}
		return m["finished"] == true
	})
	if m["description"] != "look around" || m["toolUseId"] != "t1" || m["spawnDepth"] != float64(1) || m["agentType"] == "" {
		t.Fatalf("meta = %v", m)
	}
	// The child has no file of its own among the project's sessions.
	if matches, _ := filepath.Glob(filepath.Join(filepath.Dir(parent.TranscriptPath), child+".jsonl")); len(matches) != 0 {
		t.Fatalf("subagent has a top-level transcript: %v", matches)
	}

	// A plain subagent makes no team: Claude Code 2.1.337 writes a team
	// config only for agent teams, and teams/ is the agents module's.
	if ents, _ := os.ReadDir(filepath.Join(e.m.Layout().Root, "teams")); len(ents) != 0 {
		t.Fatalf("a session with a plain subagent has a team folder: %v", ents)
	}
}

// STORE-15: what sxh keeps in its database is also written in the files
// Claude Code keeps for it: the timeline of a job, the scheduled tasks,
// the per-session figures, pasted images, the statistics cache, and the
// directories Claude Code has from its first start.
func TestClaudeCodeShapedFiles(t *testing.T) {
	t.Setenv("SXH_SETTINGS_USER_FILE", filepath.Join(t.TempDir(), "settings.json"))
	e := setup(t, nil)
	root := e.m.Layout().Root
	readJSON := func(path string, v any) bool {
		b, err := os.ReadFile(path)
		return err == nil && json.Unmarshal(b, v) == nil
	}

	// From the first start: ide/, cache/ with the changelog, the empty
	// directories of features sxh does not have.
	eventually(t, "static entries", func() bool {
		for _, p := range []string{"ide", "cache/model-catalog", "usage-data/facets", "cache/changelog.md"} {
			if !exists(filepath.Join(root, filepath.FromSlash(p))) {
				return false
			}
		}
		return true
	})
	if b, _ := os.ReadFile(filepath.Join(root, "cache", "changelog.md")); !bytes.HasPrefix(b, []byte("# Changelog")) {
		t.Fatalf("changelog cache starts with %q", b[:min(len(b), 40)])
	}
	if ents, _ := os.ReadDir(filepath.Join(root, "ide")); len(ents) != 0 {
		t.Fatalf("ide/ is not empty: %v", ents)
	}

	// A pasted image is an artifact of the session.
	blob := []byte("\x89PNG fake image")
	sum := sha256.Sum256(blob)
	sha := hex.EncodeToString(sum[:])
	artifacts := e.d.Config.Artifacts.Dir
	if err := sxhhome.WriteFileAtomic(filepath.Join(artifacts, sha[:2], sha), blob, 0o600); err != nil {
		t.Fatal(err)
	}
	db := e.d.App.DB().SQL()
	if _, err := db.Exec(`INSERT INTO artifacts (id, session_id, sha256, size, content_type, path, created_at) VALUES (?,?,?,?,?,?,?)`,
		"art-1", e.sid, sha, len(blob), "image/png", "pasted.png", time.Now().UnixNano()); err != nil {
		t.Fatal(err)
	}

	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"the answer"}})
	e.turn(t, "the question")
	st := e.status(t)

	// jobs/<short>/timeline.jsonl: {at, state, detail, text}.
	timeline := filepath.Join(filepath.Dir(st.Session.JobState), "timeline.jsonl")
	var rows []map[string]any
	eventually(t, "job timeline", func() bool {
		if !exists(timeline) {
			return false
		}
		rows = readRows(t, timeline)
		return len(rows) >= 2 && rows[len(rows)-1]["state"] == "done"
	})
	sawWorking := false
	for _, r := range rows {
		if len(r) != 4 || r["at"] == "" || r["detail"] == nil || r["text"] == nil {
			t.Fatalf("timeline row = %v", r)
		}
		if _, err := time.Parse(time.RFC3339, r["at"].(string)); err != nil {
			t.Fatalf("timeline time: %v", err)
		}
		sawWorking = sawWorking || r["state"] == "working"
	}
	if !sawWorking || rows[len(rows)-1]["text"] != "the answer" {
		t.Fatalf("timeline = %v", rows)
	}

	// usage-data/session-meta/<session>.json.
	var meta map[string]any
	eventually(t, "session meta", func() bool {
		return readJSON(filepath.Join(root, "usage-data", "session-meta", e.sid+".json"), &meta) && meta["assistant_message_count"] == float64(1)
	})
	if meta["session_id"] != e.sid || meta["project_path"] != e.ws || meta["user_message_count"] != float64(1) ||
		meta["first_prompt"] != "the question" || meta["start_time"] == "" || meta["tool_counts"] == nil ||
		len(meta["user_message_timestamps"].([]any)) != 1 || len(meta["message_hours"].([]any)) != 1 {
		t.Fatalf("session meta = %v", meta)
	}
	for _, key := range []string{"duration_minutes", "git_commits", "git_pushes", "input_tokens", "output_tokens", "languages",
		"lines_added", "lines_removed", "files_modified", "tool_errors", "uses_task_agent", "uses_mcp"} {
		if _, ok := meta[key]; !ok {
			t.Errorf("session meta has no %s", key)
		}
	}

	// image-cache/<session>/1.png is the artifact's content.
	image := filepath.Join(root, "image-cache", e.sid, "1.png")
	eventually(t, "image cache", func() bool { return exists(image) })
	if b, _ := os.ReadFile(image); !bytes.Equal(b, blob) {
		t.Fatalf("image = %q", b)
	}

	// scheduled_tasks.json: {"tasks": [{id, cron, prompt, createdAt, ...}]}.
	sched, err := e.c.ScheduleCreate(ctx(t), e.sid, "check the build", client.ScheduleCreateOptions{Cron: "*/30 * * * *"})
	if err != nil {
		t.Fatal(err)
	}
	var tasks struct {
		Tasks []map[string]any `json:"tasks"`
	}
	tasksFile := filepath.Join(root, "scheduled_tasks.json")
	eventually(t, "scheduled task", func() bool { return readJSON(tasksFile, &tasks) && len(tasks.Tasks) == 1 })
	task := tasks.Tasks[0]
	if task["id"] != sched.ID || task["cron"] != "*/30 * * * *" || task["prompt"] != "check the build" || task["recurring"] != true ||
		task["createdBySessionId"] != e.sid || task["createdInProject"] != e.ws || task["createdAt"].(float64) < 1e12 {
		t.Fatalf("task = %v", task)
	}
	if _, err := e.c.ScheduleDelete(ctx(t), sched.ID); err != nil {
		t.Fatal(err)
	}
	eventually(t, "scheduled task removed", func() bool { return readJSON(tasksFile, &tasks) && len(tasks.Tasks) == 0 })

	// stats-cache.json holds whole days: nothing of today.
	var stats map[string]any
	statsFile := filepath.Join(root, "stats-cache.json")
	eventually(t, "stats cache", func() bool { return readJSON(statsFile, &stats) })
	if stats["version"] != float64(5) || stats["totalSessions"] != float64(0) || stats["lastComputedDate"] != nil {
		t.Fatalf("stats of a first day = %v", stats)
	}
	// Two days later the session is in it.
	past := time.Now().Add(-48 * time.Hour)
	for _, q := range []string{
		`UPDATE conversation_items SET created_at=? WHERE session_id=?`,
		`UPDATE usage_records SET created_at=? WHERE session_id=?`,
	} {
		if _, err := db.Exec(q, past.UnixNano(), e.sid); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	if _, err := db.Exec(`INSERT INTO usage_records (id, session_id, provider, model, input_tokens, output_tokens, cache_read_tokens, cache_write_tokens, cost_micro_usd, created_at)
		VALUES ('u-1', ?, 'fake', 'model-x', 100, 20, 7, 3, 2500000, ?)`, e.sid, past.UnixNano()); err != nil {
		t.Fatal(err)
	}
	var res homestore.CleanupResult
	if err := e.c.Do(ctx(t), "storage.cleanup", nil, &res); err != nil {
		t.Fatal(err)
	}
	if !readJSON(statsFile, &stats) {
		t.Fatal("stats cache unreadable")
	}
	yesterday := time.Now().AddDate(0, 0, -1).Format("2006-01-02")
	day := past.Local().Format("2006-01-02")
	activity, _ := stats["dailyActivity"].([]any)
	tokens, _ := stats["dailyModelTokens"].([]any)
	if stats["totalSessions"] != float64(1) || stats["totalMessages"] != float64(2) || stats["lastComputedDate"] != yesterday ||
		len(activity) != 1 || len(tokens) != 1 || stats["firstSessionDate"] == nil {
		t.Fatalf("stats = %v", stats)
	}
	if a := activity[0].(map[string]any); a["date"] != day || a["messageCount"] != float64(2) || a["sessionCount"] != float64(1) || a["toolCallCount"] != float64(0) {
		t.Fatalf("daily activity = %v", a)
	}
	usage := stats["modelUsage"].(map[string]any)["model-x"].(map[string]any)
	if usage["inputTokens"] != float64(100) || usage["outputTokens"] != float64(20) || usage["cacheReadInputTokens"] != float64(7) ||
		usage["cacheCreationInputTokens"] != float64(3) || usage["costUSD"] != 2.5 {
		t.Fatalf("model usage = %v", usage)
	}
	if by := tokens[0].(map[string]any)["tokensByModel"].(map[string]any); by["model-x"] != float64(120) {
		t.Fatalf("daily tokens = %v", tokens[0])
	}
	longest := stats["longestSession"].(map[string]any)
	if longest["sessionId"] != e.sid || longest["messageCount"] != float64(2) || len(stats["hourCounts"].(map[string]any)) != 1 {
		t.Fatalf("longest = %v, hours = %v", longest, stats["hourCounts"])
	}

	// Deleting the session removes its files.
	if err := e.c.Detach(ctx(t), e.sid); err != nil {
		t.Fatal(err)
	}
	if _, err := e.d.App.SessionArchiveFor(ctx(t), e.sid, "other"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.d.App.SessionDeleteTree(ctx(t), e.sid, ""); err != nil {
		t.Fatal(err)
	}
	eventually(t, "files of the deleted session removed", func() bool {
		return !exists(image) && !exists(timeline) && !exists(filepath.Join(root, "usage-data", "session-meta", e.sid+".json"))
	})
}

// TOOL-87: a tool_result row holds the text the model reads, as Claude
// Code's transcript does: "(<tool> completed with no output)" for a quiet
// success, "Exit code N" first for a failed command, and the
// toolUseResult of an error is "Error: <text>".
func TestTranscriptToolResultTexts(t *testing.T) {
	e := setup(t, func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{{Tools: []string{"Bash"}, Effect: "allow"}}
	})
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "sh1", Tool: "Bash", Args: json.RawMessage(`{"command":"true"}`)},
		fake.TextStep{Chunks: []string{"quiet"}},
	)
	e.turn(t, "run true")
	e.status(t) // the quiet call is written in an earlier pass than the next result
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "sh2", Tool: "Bash", Args: json.RawMessage(`{"command":"echo out-text; echo err-text >&2; exit 4"}`)},
		fake.TextStep{Chunks: []string{"failed"}},
	)
	e.turn(t, "run a failing command")
	e.status(t)
	rows := readRows(t, filepath.Join(e.d.Dir, "projects", sxhhome.ProjectSlug(e.ws), e.sid+".jsonl"))
	got := map[string]map[string]any{}
	results := map[string]any{}
	for _, r := range rows {
		if r["uuid"] == nil {
			continue // a request record
		}
		msg, _ := r["message"].(map[string]any)
		blocks, _ := msg["content"].([]any)
		for _, b := range blocks {
			if bm, _ := b.(map[string]any); bm["type"] == "tool_result" {
				id, _ := bm["tool_use_id"].(string)
				got[id], results[id] = bm, r["toolUseResult"]
			}
		}
	}
	if b := got["sh1"]; b == nil || b["content"] != "(Bash completed with no output)" || b["is_error"] != nil {
		t.Fatalf("quiet success: %v", b)
	}
	if b := got["sh2"]; b == nil || b["content"] != "Exit code 4\nout-text\nerr-text" || b["is_error"] != true {
		t.Fatalf("failure: %v", b)
	}
	if results["sh2"] != "Error: Exit code 4\nout-text\nerr-text" {
		t.Fatalf("failure toolUseResult: %#v", results["sh2"])
	}
}

// Claude Code 2.1.339's permission fields of tool_result rows: a call the
// rules allowed is {"decision":"accept","source":"config"}; an approval
// is source "user_temporary" with grantScope "once" (or "session"); a
// rejection has toolUseResult "User rejected tool use", toolDenialKind
// "user-rejected", toolDenialBeforeRun true and is followed by the
// harness row "[Request interrupted by user for tool use]", under which
// the next rows hang.
func TestTranscriptPermissionFields(t *testing.T) {
	e := setup(t, func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{
			{Tools: []string{"Bash"}, Effect: "ask"},
			{Tools: []string{"Bash"}, Resources: []string{"true"}, Effect: "allow"},
		}
	})
	submit := func(input string) string {
		tr, err := e.c.TurnSubmitWith(ctx(t), e.sid, input, client.SubmitOptions{})
		if err != nil {
			t.Fatal(err)
		}
		return tr.ID
	}
	pending := func() client.Approval {
		var a client.Approval
		eventually(t, "a pending approval", func() bool {
			list, err := e.c.PermissionList(ctx(t), client.ApprovalListOptions{SessionID: e.sid, State: "PENDING"})
			if err != nil || len(list) == 0 {
				return false
			}
			a = list[0]
			return true
		})
		return a
	}
	done := func(id string) {
		eventually(t, "the turn to end", func() bool {
			got, err := e.d.App.TurnGet(context.Background(), e.sid, id)
			return err == nil && got.Status.Terminal()
		})
	}
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "ok1", Tool: "Bash", Args: json.RawMessage(`{"command":"true"}`)},
		fake.ToolCallStep{CallID: "ask1", Tool: "Bash", Args: json.RawMessage(`{"command":"make zz"}`)},
		fake.TextStep{Chunks: []string{"ran"}},
	)
	tr := submit("run")
	if _, err := e.c.PermissionApprove(ctx(t), pending().ID, client.ApproveOptions{}); err != nil {
		t.Fatal(err)
	}
	done(tr)
	e.status(t)
	e.d.Fake().SetSteps(
		fake.ToolCallStep{CallID: "no1", Tool: "Bash", Args: json.RawMessage(`{"command":"make yy"}`)},
		fake.TextStep{Chunks: []string{"unreached"}},
	)
	tr = submit("run more")
	if _, err := e.c.PermissionDeny(ctx(t), pending().ID, ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.c.TurnCancel(ctx(t), e.sid, tr); err != nil {
		t.Logf("cancel: %v", err)
	}
	done(tr)
	e.status(t)
	e.d.Fake().SetSteps(fake.TextStep{Chunks: []string{"after"}})
	e.turn(t, "next")
	e.status(t)

	rows := readRows(t, filepath.Join(e.d.Dir, "projects", sxhhome.ProjectSlug(e.ws), e.sid+".jsonl"))
	byCall := map[string]map[string]any{}
	var harness map[string]any
	var afterHarness string
	for i, r := range rows {
		if r["uuid"] == nil {
			continue // a request record
		}
		msg, _ := r["message"].(map[string]any)
		blocks, _ := msg["content"].([]any)
		for _, b := range blocks {
			if bm, _ := b.(map[string]any); bm["type"] == "tool_result" {
				byCall[bm["tool_use_id"].(string)] = r
			}
		}
		if r["rowSource"] == "harness" {
			harness = r
			for _, next := range rows[i+1:] {
				if next["uuid"] != nil {
					afterHarness, _ = next["parentUuid"].(string)
					break
				}
			}
		}
	}
	dec := func(id string) string {
		b, _ := json.Marshal(byCall[id]["permissionDecision"])
		return string(b)
	}
	if got := dec("ok1"); got != `{"decision":"accept","source":"config"}` {
		t.Fatalf("allowed call: %s", got)
	}
	if got := dec("ask1"); got != `{"decision":"accept","grantScope":"once","reasonCode":"unknown","source":"user_temporary"}` {
		t.Fatalf("approved call: %s", got)
	}
	no := byCall["no1"]
	if no == nil || no["toolUseResult"] != "User rejected tool use" || no["toolDenialKind"] != "user-rejected" ||
		no["toolDenialBeforeRun"] != true || no["permissionDecision"] != nil {
		t.Fatalf("rejected call: %v", no)
	}
	if harness == nil || harness["parentUuid"] != no["uuid"] || harness["type"] != "user" {
		t.Fatalf("harness row: %v", harness)
	}
	hm, _ := harness["message"].(map[string]any)
	if b, _ := json.Marshal(hm["content"]); string(b) != `[{"text":"[Request interrupted by user for tool use]","type":"text"}]` {
		t.Fatalf("harness content: %s", b)
	}
	if afterHarness != harness["uuid"] {
		t.Fatalf("the row after the harness row hangs under %q, want %q", afterHarness, harness["uuid"])
	}
}
