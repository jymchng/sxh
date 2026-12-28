package server_test

// L3 protocol tests of the workspace area (docs/protocol/workspace.md)
// over a real Unix socket with internal/testutil/daemontest.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/testutil/daemontest"
	"github.com/sxh-io/sxh/pkg/client"
)

// ---- helpers ----

type (
	fakeScript = fake.Script
	fakeStep   = fake.ScriptStep
	fakeCall   = fake.ToolCall
	configT    = config.Config
)

// toolResult finds the result of a tool call in a request's history.
func toolResult(t *testing.T, req providers.Request, callID string) providers.ToolResultBlock {
	t.Helper()
	for _, m := range req.Messages {
		for _, b := range m.Blocks {
			if tr, ok := b.(providers.ToolResultBlock); ok && tr.CallID == callID {
				return tr
			}
		}
	}
	t.Fatalf("no tool result for %s", callID)
	return providers.ToolResultBlock{}
}

// startWS starts a daemon whose user configuration directory (user
// AGENTS.md, user output styles) is a private temporary directory, so the
// tests never read the real ~/.config/sxh.
func startWS(t *testing.T, mutate ...func(*config.Config)) (*daemontest.Daemon, string) {
	t.Helper()
	userDir := t.TempDir()
	d := daemontest.Start(t, daemontest.Options{Configure: func(c *config.Config) {
		c.Instructions.UserDir = userDir
		for _, m := range mutate {
			m(c)
		}
	}})
	return d, userDir
}

// newSession creates a session on ws and attaches c with role ("" = no
// attachment).
func newSession(t *testing.T, c *client.Client, ws, role string) string {
	t.Helper()
	ctx := context.Background()
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	created, err := c.SessionCreate(ctx, "l3", ws, "")
	if err != nil {
		t.Fatal(err)
	}
	sid := created["id"].(string)
	if role != "" {
		attach(t, c, sid, role)
	}
	return sid
}

func attach(t *testing.T, c *client.Client, sid, role string) {
	t.Helper()
	if _, err := c.SessionAttach(context.Background(), sid, role); err != nil {
		t.Fatalf("attach %s: %v", role, err)
	}
}

func rpcCode(err error) int {
	var re *client.RPCError
	if errors.As(err, &re) {
		return re.Code
	}
	return 0
}

func wantCode(t *testing.T, err error, code int, what string) {
	t.Helper()
	if rpcCode(err) != code {
		t.Fatalf("%s: want rpc %d, got %v", what, code, err)
	}
}

func writeFile(t *testing.T, root, rel, content string) {
	t.Helper()
	full := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = []string{
		"PATH=/usr/bin:/bin:/usr/local/bin", "HOME=" + dir,
		"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com",
		"GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
	}
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v: %s", args, err, out)
	}
	return string(out)
}

func needGit(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
}

// gitRepo creates a repository with one commit on branch main.
func gitRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	needGit(t)
	dir := t.TempDir()
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	git(t, dir, "init", "-q", "-b", "main")
	for rel, content := range files {
		writeFile(t, dir, rel, content)
	}
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "init")
	return dir
}

func submitAndWait(t *testing.T, d *daemontest.Daemon, c *client.Client, sid, input, want string) string {
	t.Helper()
	tr, err := c.TurnSubmitWith(context.Background(), sid, input, client.SubmitOptions{})
	if err != nil {
		t.Fatalf("submit: %v", err)
	}
	waitTurn(t, d, sid, tr.ID, want)
	return tr.ID
}

func waitTurn(t *testing.T, d *daemontest.Daemon, sid, turnID, want string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	last := ""
	for time.Now().Before(deadline) {
		tr, err := d.App.TurnGet(context.Background(), sid, turnID)
		if err == nil {
			last = tr.Status.String()
			if last == want {
				return
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("turn %s is %s, want %s", turnID, last, want)
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

type item struct {
	ID      string          `json:"id"`
	TurnID  string          `json:"turn_id"`
	Type    string          `json:"type"`
	Content json.RawMessage `json:"content"`
	Seq     int64           `json:"seq"`
}

func listItems(t *testing.T, c *client.Client, sid string) []item {
	t.Helper()
	var out struct {
		Items []item `json:"items"`
	}
	if err := c.Do(context.Background(), "conversation.list", map[string]any{"session_id": sid}, &out); err != nil {
		t.Fatal(err)
	}
	return out.Items
}

func itemsOfType(list []item, typ string) []item {
	var out []item
	for _, it := range list {
		if it.Type == typ {
			out = append(out, it)
		}
	}
	return out
}

type envelope struct {
	Type     string         `json:"type"`
	Sequence int64          `json:"sequence"`
	Payload  map[string]any `json:"payload"`
}

func replay(t *testing.T, c *client.Client, sid string, types ...string) []envelope {
	t.Helper()
	var out struct {
		Events []envelope `json:"events"`
	}
	if err := c.Do(context.Background(), "events.replay", map[string]any{"session_id": sid, "types": types, "limit": 1000}, &out); err != nil {
		t.Fatal(err)
	}
	return out.Events
}

// collector gathers every event of a live subscription.
type collector struct {
	mu   sync.Mutex
	envs []events.Envelope
}

func collect(t *testing.T, c *client.Client, sid string) *collector {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	st, err := c.Subscribe(ctx, sid, 0, 1024)
	if err != nil {
		t.Fatal(err)
	}
	col := &collector{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			env, ok := st.Next(ctx)
			if !ok {
				return
			}
			col.mu.Lock()
			col.envs = append(col.envs, env)
			col.mu.Unlock()
		}
	}()
	t.Cleanup(func() { cancel(); st.Unsubscribe(); <-done })
	return col
}

func (col *collector) of(typ string) []map[string]any {
	col.mu.Lock()
	defer col.mu.Unlock()
	var out []map[string]any
	for _, e := range col.envs {
		if e.Type == typ {
			var p map[string]any
			_ = json.Unmarshal(e.Payload, &p)
			out = append(out, p)
		}
	}
	return out
}

// userTexts returns the text blocks of the user messages of a request.
func userTexts(req providers.Request) []string {
	var out []string
	for _, m := range req.Messages {
		if m.Role != providers.RoleUser {
			continue
		}
		for _, b := range m.Blocks {
			if tb, ok := b.(providers.TextBlock); ok {
				out = append(out, tb.Text)
			}
		}
	}
	return out
}

func lastRequest(t *testing.T, d *daemontest.Daemon) providers.Request {
	t.Helper()
	reqs := d.Fake().Requests()
	if len(reqs) == 0 {
		t.Fatal("the provider saw no request")
	}
	return reqs[len(reqs)-1]
}

func filePaths(p *client.FilesPage) []string {
	out := make([]string, 0, len(p.Files))
	for _, f := range p.Files {
		out = append(out, f.Path)
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// ---- capabilities ----

func TestWorkspaceCapabilitiesAdvertised(t *testing.T) {
	d, _ := startWS(t)
	c := d.Client(t)
	var caps struct {
		Methods  []string `json:"methods"`
		Features []string `json:"features"`
	}
	if err := c.Do(context.Background(), "runtime.capabilities", nil, &caps); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"workspace_files", "workspace_files_ignored", "workspace_git", "workspace_roots", "worktree_sessions", "add_dir_check", "add_dir_extensions",
		"user_shell", "todos", "instructions", "memory", "output_styles"} {
		if !contains(caps.Features, f) {
			t.Errorf("feature %s not advertised", f)
		}
	}
	for _, m := range []string{"workspace.files", "workspace.git_status", "workspace.git_diff", "workspace.roots",
		"session.add_dir", "session.remove_dir", "session.create_worktree", "session.shell", "session.todos",
		"instructions.list", "instructions.init_prompt", "output_style.list",
		"memory.list", "memory.get", "memory.put", "memory.delete", "memory.remember"} {
		if !contains(caps.Methods, m) {
			t.Errorf("method %s not listed", m)
		}
	}
}

// ---- files ----

func TestWorkspaceFilesGitRankingPagingConfinement(t *testing.T) {
	repo := gitRepo(t, map[string]string{
		".gitignore":           "build/\n*.log\n",
		"README.md":            "readme",
		"src/main.go":          "package main",
		"src/util/helper.go":   "package util",
		"docs/helper-notes.md": "notes",
	})
	writeFile(t, repo, "untracked.txt", "new")     // untracked, not ignored
	writeFile(t, repo, "build/out.bin", "ignored") // ignored directory
	writeFile(t, repo, "debug.log", "ignored")     // ignored pattern
	outside := t.TempDir()
	writeFile(t, outside, "secret.txt", "outside")
	if err := os.Symlink(outside, filepath.Join(repo, "escape")); err != nil {
		t.Fatal(err)
	}

	d, _ := startWS(t)
	c := d.Client(t)
	ctx := context.Background()
	sid := newSession(t, c, repo, "") // reads need no attachment

	all, err := c.WorkspaceFiles(ctx, sid, client.FilesOptions{})
	if err != nil {
		t.Fatal(err)
	}
	got := filePaths(all)
	for _, want := range []string{"README.md", "src/main.go", "src/util/helper.go", "untracked.txt", ".gitignore"} {
		if !contains(got, want) {
			t.Errorf("missing %s in %v", want, got)
		}
	}
	for _, bad := range []string{"build/out.bin", "debug.log", "escape/secret.txt"} {
		if contains(got, bad) {
			t.Errorf("%s must not be listed: %v", bad, got)
		}
	}
	if len(all.Roots) != 1 || all.Roots[0] != repo {
		t.Fatalf("roots = %v", all.Roots)
	}

	ranked, err := c.WorkspaceFiles(ctx, sid, client.FilesOptions{Query: "helper.go"})
	if err != nil {
		t.Fatal(err)
	}
	if len(ranked.Files) == 0 || ranked.Files[0].Path != "src/util/helper.go" || ranked.Files[0].Score <= 0 {
		t.Fatalf("ranking: %+v", ranked.Files)
	}

	// Paging: pages of 2 cover the whole listing exactly once.
	seen := map[string]bool{}
	cursor := ""
	for pages := 0; ; pages++ {
		if pages > 10 {
			t.Fatal("paging does not end")
		}
		p, err := c.WorkspaceFiles(ctx, sid, client.FilesOptions{Limit: 2, Cursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		if len(p.Files) > 2 || p.Total != all.Total {
			t.Fatalf("page: %+v", p)
		}
		for _, f := range p.Files {
			if seen[f.Path] {
				t.Fatalf("%s listed twice", f.Path)
			}
			seen[f.Path] = true
		}
		if p.NextCursor == "" {
			break
		}
		cursor = p.NextCursor
	}
	if len(seen) != all.Total {
		t.Fatalf("paged %d files, total %d", len(seen), all.Total)
	}

	_, err = c.WorkspaceFiles(ctx, sid, client.FilesOptions{Cursor: "not-a-cursor"})
	wantCode(t, err, -32602, "invalid cursor")
	_, err = c.WorkspaceFiles(ctx, "ses_missing", client.FilesOptions{})
	wantCode(t, err, -32001, "unknown session")
}

func TestWorkspaceFilesNonGitWalk(t *testing.T) {
	ws := t.TempDir()
	writeFile(t, ws, "a.txt", "a")
	writeFile(t, ws, "sub/b.txt", "b")
	writeFile(t, ws, "node_modules/x/index.js", "skipped")
	d, _ := startWS(t)
	c := d.Client(t)
	sid := newSession(t, c, ws, "")
	p, err := c.WorkspaceFiles(context.Background(), sid, client.FilesOptions{IncludeDirs: true})
	if err != nil {
		t.Fatal(err)
	}
	got := filePaths(p)
	if !contains(got, "a.txt") || !contains(got, "sub/b.txt") || !contains(got, "sub") {
		t.Fatalf("walk listing: %v", got)
	}
	if contains(got, "node_modules/x/index.js") {
		t.Fatalf("node_modules must be skipped: %v", got)
	}
}

// ---- git ----

func TestWorkspaceGitStatusAndDiff(t *testing.T) {
	repo := gitRepo(t, map[string]string{"a.txt": "one\ntwo\n"})
	writeFile(t, repo, "a.txt", "one\nTWO\nthree\n")
	writeFile(t, repo, "new.txt", "fresh\nlines\n")
	if err := os.WriteFile(filepath.Join(repo, "logo.png"), []byte{0x89, 'P', 'N', 'G', 0, 0, 1, 2}, 0o644); err != nil {
		t.Fatal(err)
	}
	d, _ := startWS(t)
	c := d.Client(t)
	ctx := context.Background()
	sid := newSession(t, c, repo, "")

	st, err := c.WorkspaceGitStatus(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	if !st.IsRepo || st.Branch != "main" || st.Head == "" || st.Ahead != nil || st.Upstream != "" {
		t.Fatalf("status header: %+v", st)
	}
	byPath := map[string]client.GitStatusEntry{}
	for _, e := range st.Entries {
		byPath[e.Path] = e
	}
	if byPath["a.txt"].Worktree != "M" || !byPath["new.txt"].Untracked || !byPath["logo.png"].Untracked {
		t.Fatalf("entries: %+v", st.Entries)
	}

	diff, err := c.WorkspaceGitDiff(ctx, sid, client.DiffOptions{})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]client.GitDiffFile{}
	for _, f := range diff.Files {
		files[f.Path] = f
	}
	if f := files["a.txt"]; f.Added != 2 || f.Removed != 1 || f.Untracked {
		t.Fatalf("a.txt: %+v", f)
	}
	if f := files["new.txt"]; !f.Untracked || f.Added != 2 {
		t.Fatalf("untracked new.txt must be an addition: %+v", f)
	}
	if f := files["logo.png"]; !f.Binary || !f.Untracked {
		t.Fatalf("binary logo.png: %+v", f)
	}
	if !strings.Contains(diff.Diff, "+fresh") || !strings.Contains(diff.Diff, "new file") || diff.Base != "HEAD" {
		t.Fatalf("diff text: %q", diff.Diff)
	}

	staged, err := c.WorkspaceGitDiff(ctx, sid, client.DiffOptions{Staged: true})
	if err != nil || len(staged.Files) != 0 {
		t.Fatalf("nothing staged: %v %+v", err, staged)
	}
	stat, err := c.WorkspaceGitDiff(ctx, sid, client.DiffOptions{StatOnly: true})
	if err != nil || stat.Diff != "" || len(stat.Files) != 3 {
		t.Fatalf("stat only: %v %+v", err, stat)
	}
	small, err := c.WorkspaceGitDiff(ctx, sid, client.DiffOptions{MaxBytes: 40})
	if err != nil || !small.Truncated || len(small.Diff) > 40 {
		t.Fatalf("max_bytes: %v %+v", err, small)
	}
	_, err = c.WorkspaceGitDiff(ctx, sid, client.DiffOptions{Path: "../elsewhere"})
	wantCode(t, err, -32602, "path outside the workspace")

	// A non-git workspace is a normal result with a reason.
	plain := newSession(t, c, t.TempDir(), "")
	ns, err := c.WorkspaceGitStatus(ctx, plain)
	if err != nil || ns.IsRepo || ns.Reason == "" {
		t.Fatalf("non-git status: %v %+v", err, ns)
	}
	nd, err := c.WorkspaceGitDiff(ctx, plain, client.DiffOptions{})
	if err != nil || nd.IsRepo || nd.Reason == "" || len(nd.Files) != 0 {
		t.Fatalf("non-git diff: %v %+v", err, nd)
	}
}

// ---- roots ----

func TestSessionAddDirRootsToolsAuthorizationRestart(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	sid := newSession(t, c, ws, "controller")
	extra := t.TempDir()
	if real, err := filepath.EvalSymlinks(extra); err == nil {
		extra = real
	}
	writeFile(t, extra, "lib.txt", "shared library text")

	// Authorization: an observer and an unattached client cannot add.
	obs := d.Client(t)
	attach(t, obs, sid, "observer")
	_, err := obs.SessionAddDir(ctx, sid, extra)
	wantCode(t, err, -32004, "observer add_dir")
	_, err = d.Client(t).SessionAddDir(ctx, sid, extra)
	wantCode(t, err, -32000, "unattached add_dir")

	_, err = c.SessionAddDir(ctx, sid, "relative/dir")
	wantCode(t, err, -32602, "relative path")
	_, err = c.SessionAddDir(ctx, sid, filepath.Join(extra, "missing"))
	wantCode(t, err, -32602, "missing directory")
	if want := "Path " + filepath.Join(extra, "missing") + " was not found."; err == nil || !strings.Contains(err.Error(), want) {
		t.Fatalf("missing directory: %v, want Claude Code's %q", err, want)
	}

	r, err := c.SessionAddDir(ctx, sid, extra)
	if err != nil || r.Added != extra || len(r.Roots) != 1 || r.Roots[0] != extra {
		t.Fatalf("add_dir: %v %+v", err, r)
	}
	again, err := c.SessionAddDir(ctx, sid, filepath.Join(extra, "."))
	if err != nil || again.Added != "" || len(again.Roots) != 1 {
		t.Fatalf("re-adding is a no-op: %v %+v", err, again)
	}
	if ev := replay(t, c, sid, "workspace.roots_changed"); len(ev) != 1 || ev[0].Payload["added"] != extra {
		t.Fatalf("roots_changed: %+v", ev)
	}

	// workspace.files lists the extra root with absolute paths.
	files, err := obs.WorkspaceFiles(ctx, sid, client.FilesOptions{Query: "lib"})
	if err != nil || !contains(filePaths(files), filepath.Join(extra, "lib.txt")) {
		t.Fatalf("files in the extra root: %v %+v", err, files)
	}

	// The file tools accept a path inside the extra root.
	args, _ := json.Marshal(map[string]any{"path": filepath.Join(extra, "lib.txt")})
	d.Fake().SetScript(&fakeScript{Steps: []fakeStep{
		{ToolCalls: []fakeCall{{ID: "r1", Name: "Read", Args: args}}},
		{Text: []string{"read it"}},
	}})
	submitAndWait(t, d, c, sid, "read the lib", "COMPLETED")
	res := toolResult(t, lastRequest(t, d), "r1")
	if res.IsError || !strings.Contains(res.Content, "shared library text") {
		t.Fatalf("Read in the extra root: %+v", res)
	}

	// Durable across a restart.
	d.Restart(t)
	c = d.Client(t)
	attach(t, c, sid, "controller")
	roots, err := c.WorkspaceRoots(ctx, sid)
	if err != nil || len(roots.Roots) != 1 || roots.Roots[0] != extra || roots.Primary == "" {
		t.Fatalf("roots after restart: %v %+v", err, roots)
	}
	rm, err := c.SessionRemoveDir(ctx, sid, extra)
	if err != nil || rm.Removed != extra || len(rm.Roots) != 0 {
		t.Fatalf("remove_dir: %v %+v", err, rm)
	}
	_, err = c.SessionRemoveDir(ctx, sid, extra)
	wantCode(t, err, -32001, "removing a root twice")
}

// ---- worktree sessions ----

func TestSessionCreateWorktree(t *testing.T) {
	repo := gitRepo(t, map[string]string{"main.go": "package main", "sub/x.txt": "x"})
	d, _ := startWS(t)
	c := d.Client(t)
	ctx := context.Background()

	ws, err := c.SessionCreateWorktree(ctx, "wt", filepath.Join(repo, "sub"), client.WorktreeOptions{Name: "feat", IdempotencyKey: "k1"})
	if err != nil {
		t.Fatal(err)
	}
	if ws.Worktree.Branch != "sxh/feat" || !ws.Worktree.CreatedBranch || ws.Worktree.RepoRoot != repo {
		t.Fatalf("worktree: %+v", ws.Worktree)
	}
	if ws.WorkspacePath != filepath.Join(ws.Worktree.Path, "sub") || ws.Metadata["worktree_path"] != ws.Worktree.Path {
		t.Fatalf("session: %+v", ws.Session)
	}
	if _, err := os.Stat(filepath.Join(ws.Worktree.Path, "main.go")); err != nil {
		t.Fatalf("worktree checkout: %v", err)
	}
	if out := git(t, repo, "branch", "--list", "sxh/feat"); !strings.Contains(out, "sxh/feat") {
		t.Fatalf("branch not created: %q", out)
	}

	retry, err := c.SessionCreateWorktree(ctx, "wt", filepath.Join(repo, "sub"), client.WorktreeOptions{Name: "feat", IdempotencyKey: "k1"})
	if err != nil || retry.ID != ws.ID || retry.Worktree.Path != ws.Worktree.Path {
		t.Fatalf("idempotent retry: %v %+v", err, retry)
	}

	_, err = c.SessionCreateWorktree(ctx, "wt2", t.TempDir(), client.WorktreeOptions{})
	wantCode(t, err, -32602, "not a repository")
	_, err = c.SessionCreateWorktree(ctx, "", repo, client.WorktreeOptions{})
	wantCode(t, err, -32602, "missing name")
}

// OWN-122, Claude Code 2.1.358 (live): a second `-w feat` runs in the
// worktree of the first; sxh answered "invalid params". A new session is
// made in the same worktree, whose earlier commits count as its work;
// a worktree made with an explicit path or branch is not taken over.
func TestSessionCreateWorktreeAgain(t *testing.T) {
	repo := gitRepo(t, map[string]string{"main.go": "package main"})
	d, _ := startWS(t)
	c := d.Client(t)
	ctx := context.Background()
	first, err := c.SessionCreateWorktree(ctx, "one", repo, client.WorktreeOptions{Name: "feat", IdempotencyKey: "a1"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(first.Worktree.Path, "new.txt"), []byte("n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git(t, first.Worktree.Path, "add", "-A")
	git(t, first.Worktree.Path, "-c", "user.email=t@sxh.local", "-c", "user.name=t", "commit", "-q", "-m", "work")
	second, err := c.SessionCreateWorktree(ctx, "two", repo, client.WorktreeOptions{Name: "feat", IdempotencyKey: "a2"})
	if err != nil {
		t.Fatalf("second session in the worktree: %v", err)
	}
	if second.ID == first.ID || second.Worktree.Path != first.Worktree.Path || second.Worktree.Branch != "sxh/feat" || second.Worktree.CreatedBranch {
		t.Fatalf("second: %+v", second)
	}
	if second.WorkspacePath != first.Worktree.Path || second.Metadata["worktree_path"] != first.Worktree.Path {
		t.Fatalf("second session: %+v", second.Session)
	}
	if want := strings.TrimSpace(git(t, repo, "rev-parse", "HEAD")); second.Metadata["worktree_base"] != want || first.Metadata["worktree_base"] != want {
		t.Fatalf("bases %q and %q, want %q", first.Metadata["worktree_base"], second.Metadata["worktree_base"], want)
	}
	if _, err := os.Stat(filepath.Join(first.Worktree.Path, "new.txt")); err != nil {
		t.Fatalf("the worktree's work: %v", err)
	}
	// An explicit branch or path asks for a new worktree: refused as before.
	_, err = c.SessionCreateWorktree(ctx, "three", repo, client.WorktreeOptions{Name: "feat", Path: first.Worktree.Path})
	wantCode(t, err, -32602, "explicit path on an existing worktree")
	if _, err := os.Stat(filepath.Join(first.Worktree.Path, "new.txt")); err != nil {
		t.Fatalf("the refused call removed the worktree: %v", err)
	}
}

// ---- user shell ----

func TestSessionShellItemHistoryAndAuthorization(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	ws := filepath.Join(d.Dir, "ws")
	sid := newSession(t, c, ws, "controller")
	col := collect(t, c, sid)

	res, err := c.SessionShell(ctx, sid, "echo out; echo err 1>&2; pwd >&2; exit 3", client.ShellOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// stdout and stderr are one stream, in write order (Claude Code).
	if res.ExitCode != 3 || !strings.HasPrefix(res.Stdout, "out\nerr\n") || res.Stderr != "" || res.Deferred || res.ItemID == "" {
		t.Fatalf("shell result: %+v", res)
	}
	if !strings.Contains(res.Stdout, "ws") {
		t.Fatalf("the command must run in the workspace: %q", res.Stdout)
	}

	// Live output streams as ephemeral process.output with the shell id.
	waitFor(t, "process.output", func() bool {
		for _, p := range col.of("process.output") {
			if p["shell_id"] == res.ShellID && p["stream"] == "stdout" && strings.HasPrefix(p["chunk"].(string), "out\n") {
				return true
			}
		}
		return false
	})
	waitFor(t, "message.created", func() bool {
		for _, p := range col.of("message.created") {
			if p["item_id"] == res.ItemID && p["type"] == "user_shell" {
				return true
			}
		}
		return false
	})

	shells := itemsOfType(listItems(t, c, sid), "user_shell")
	if len(shells) != 1 || shells[0].ID != res.ItemID || shells[0].TurnID != "" {
		t.Fatalf("user_shell items: %+v", shells)
	}
	var content struct {
		Command  string `json:"command"`
		Stdout   string `json:"stdout"`
		ExitCode int    `json:"exit_code"`
	}
	_ = json.Unmarshal(shells[0].Content, &content)
	if !strings.HasPrefix(content.Command, "echo out") || !strings.HasPrefix(content.Stdout, "out\nerr\n") || content.ExitCode != 3 {
		t.Fatalf("item content: %s", shells[0].Content)
	}

	// The next turn sees the command as a user message.
	submitAndWait(t, d, c, sid, "what happened?", "COMPLETED")
	texts := strings.Join(userTexts(lastRequest(t, d)), "\n")
	// A failed command's output is its stderr; no exit code (Claude Code).
	for _, want := range []string{"<bash-input>echo out; echo err 1>&2; pwd >&2; exit 3</bash-input>",
		"<bash-stdout></bash-stdout><bash-stderr>out\nerr\n"} {
		if !strings.Contains(texts, want) {
			t.Fatalf("history lacks %q:\n%s", want, texts)
		}
	}
	if strings.Contains(texts, "bash-exit-code") {
		t.Fatalf("exit code sent:\n%s", texts)
	}

	// Idempotency: the same key runs the command once.
	marker := filepath.Join(ws, "count.txt")
	r1, err := c.SessionShell(ctx, sid, "echo x >> count.txt", client.ShellOptions{IdempotencyKey: "once"})
	if err != nil {
		t.Fatal(err)
	}
	r2, err := c.SessionShell(ctx, sid, "echo x >> count.txt", client.ShellOptions{IdempotencyKey: "once"})
	if err != nil || r2.ShellID != r1.ShellID {
		t.Fatalf("idempotent retry: %v %+v %+v", err, r1, r2)
	}
	if data, _ := os.ReadFile(marker); string(data) != "x\n" {
		t.Fatalf("command ran %q", data)
	}

	// Validation and timeout.
	_, err = c.SessionShell(ctx, sid, "   ", client.ShellOptions{})
	wantCode(t, err, -32602, "empty command")
	// At its timeout a command moves to the background instead of being
	// killed (Claude Code 2.1.336; shell_background_l3_test.go).
	to, err := c.SessionShell(ctx, sid, "sleep 5", client.ShellOptions{Timeout: 200 * time.Millisecond})
	if err != nil || to.Background != "timeout" || to.ProcessID == "" ||
		!strings.HasPrefix(to.Stdout, "Command did not complete within its 0.2s timeout and was moved to the background (ID: "+to.ProcessID+")") {
		t.Fatalf("timeout: %v %+v", err, to)
	}
	if _, err := c.ProcessStop(ctx, to.ProcessID, ""); err != nil {
		t.Fatal(err)
	}

	// Authorization: observers and unattached clients cannot run commands.
	obs := d.Client(t)
	attach(t, obs, sid, "observer")
	_, err = obs.SessionShell(ctx, sid, "touch pwned", client.ShellOptions{})
	wantCode(t, err, -32004, "observer shell")
	_, err = d.Client(t).SessionShell(ctx, sid, "touch pwned", client.ShellOptions{})
	wantCode(t, err, -32000, "unattached shell")
	if _, err := os.Stat(filepath.Join(ws, "pwned")); err == nil {
		t.Fatal("a denied command ran")
	}
}

// heldTurn starts a turn whose model call parks on gate "g".
func heldTurn(t *testing.T, d *daemontest.Daemon, c *client.Client, sid string) string {
	t.Helper()
	d.Fake().SetScript(&fakeScript{Steps: []fakeStep{{Text: []string{"turn done"}, Hold: "g"}}})
	tr, err := c.TurnSubmitWith(context.Background(), sid, "long task", client.SubmitOptions{})
	if err != nil {
		t.Fatal(err)
	}
	wctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := d.Fake().WaitHeld(wctx, "g"); err != nil {
		t.Fatalf("turn never reached the model: %v", err)
	}
	return tr.ID
}

func TestSessionShellWhileTurnActiveIsDeferredToTurnEnd(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	turnID := heldTurn(t, d, c, sid)

	res, err := c.SessionShell(ctx, sid, "echo during", client.ShellOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !res.Deferred || res.Stdout != "during\n" {
		t.Fatalf("shell during a turn: %+v", res)
	}
	if n := len(itemsOfType(listItems(t, c, sid), "user_shell")); n != 0 {
		t.Fatalf("the item must not land mid-turn (%d items)", n)
	}
	if ev := replay(t, c, sid, "user_shell.deferred"); len(ev) != 1 || ev[0].Payload["turn_id"] != turnID || ev[0].Payload["item_id"] != res.ItemID {
		t.Fatalf("user_shell.deferred: %+v", ev)
	}

	d.Fake().Release("g")
	waitTurn(t, d, sid, turnID, "COMPLETED")
	waitFor(t, "the deferred item", func() bool { return len(itemsOfType(listItems(t, c, sid), "user_shell")) == 1 })
	items := listItems(t, c, sid)
	var shell item
	var lastTurnSeq int64
	for _, it := range items {
		if it.Type == "user_shell" {
			shell = it
		} else if it.TurnID == turnID && it.Seq > lastTurnSeq {
			lastTurnSeq = it.Seq
		}
	}
	if shell.ID != res.ItemID || shell.Seq < lastTurnSeq {
		t.Fatalf("the item must follow the turn's items: shell %+v, last turn seq %d", shell, lastTurnSeq)
	}

	// The next turn sees it once.
	d.Fake().SetScript(nil)
	submitAndWait(t, d, c, sid, "next", "COMPLETED")
	texts := strings.Join(userTexts(lastRequest(t, d)), "\n")
	if strings.Count(texts, "<bash-input>echo during</bash-input>") != 1 {
		t.Fatalf("history: %s", texts)
	}
}

func TestSessionShellDeferredItemSurvivesRestart(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	heldTurn(t, d, c, sid)

	res, err := c.SessionShell(ctx, sid, "echo kept", client.ShellOptions{})
	if err != nil || !res.Deferred {
		t.Fatalf("deferred shell: %v %+v", err, res)
	}
	d.Restart(t) // the turn is interrupted; recovery appends the held item
	c = d.Client(t)
	shells := itemsOfType(listItems(t, c, sid), "user_shell")
	if len(shells) != 1 || shells[0].ID != res.ItemID {
		t.Fatalf("user_shell after restart: %+v", shells)
	}
	created := 0
	for _, ev := range replay(t, c, sid, "message.created") {
		if ev.Payload["item_id"] == res.ItemID {
			created++
		}
	}
	if created != 1 {
		t.Fatalf("message.created for the item: %d", created)
	}
	// A second restart does not append it again.
	d.Restart(t)
	c = d.Client(t)
	if n := len(itemsOfType(listItems(t, c, sid), "user_shell")); n != 1 {
		t.Fatalf("items after a second restart: %d", n)
	}
}

// TOOL-75: session.add_dir {check: true} validates and changes nothing.
func TestSessionAddDirCheck(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "controller")
	extra := t.TempDir()
	if real, err := filepath.EvalSymlinks(extra); err == nil {
		extra = real
	}
	var r struct {
		Roots []string `json:"roots"`
		Added string   `json:"added"`
	}
	if err := c.Do(ctx, "session.add_dir", map[string]any{"session_id": sid, "path": extra, "check": true}, &r); err != nil || r.Added != extra || len(r.Roots) != 0 {
		t.Fatalf("check: %v %+v", err, r)
	}
	err := c.Do(ctx, "session.add_dir", map[string]any{"session_id": sid, "path": filepath.Join(extra, "missing"), "check": true}, &r)
	wantCode(t, err, -32602, "check of a missing directory")
	if ev := replay(t, c, sid, "workspace.roots_changed"); len(ev) != 0 {
		t.Fatalf("check changed the roots: %+v", ev)
	}
	roots, err := c.WorkspaceRoots(ctx, sid)
	if err != nil || len(roots.Roots) != 0 {
		t.Fatalf("roots after check: %v %+v", err, roots)
	}
}

// TOOL-77: session.move moves the whole session, with Claude Code's /cd
// refusals; check moves nothing.
func TestSessionMove(t *testing.T) {
	d, _ := startWS(t)
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "approver")
	dest := t.TempDir()
	if real, err := filepath.EvalSymlinks(dest); err == nil {
		dest = real
	}
	writeFile(t, dest, "f.txt", "x")
	type res struct {
		Primary, Previous string
		Changed           bool
	}
	var r res
	err := c.Do(ctx, "session.move", map[string]any{"session_id": sid, "path": filepath.Join(dest, "missing")}, &r)
	if err == nil || !strings.Contains(err.Error(), "Couldn't find a directory at "+filepath.Join(dest, "missing")+".") {
		t.Fatalf("missing: %v", err)
	}
	err = c.Do(ctx, "session.move", map[string]any{"session_id": sid, "path": filepath.Join(dest, "f.txt")}, &r)
	if err == nil || !strings.Contains(err.Error(), "isn't a directory. Did you mean "+dest+"?") {
		t.Fatalf("file: %v", err)
	}
	if err := c.Do(ctx, "session.move", map[string]any{"session_id": sid, "path": dest, "check": true}, &r); err != nil || !r.Changed || r.Primary != dest {
		t.Fatalf("check: %v %+v", err, r)
	}
	if ev := replay(t, c, sid, "workspace.moved"); len(ev) != 0 {
		t.Fatalf("check moved: %+v", ev)
	}
	if err := c.Do(ctx, "session.move", map[string]any{"session_id": sid, "path": dest}, &r); err != nil || !r.Changed || r.Primary != dest {
		t.Fatalf("move: %v %+v", err, r)
	}
	ev := replay(t, c, sid, "workspace.moved")
	if len(ev) != 1 || ev[0].Payload["action"] != "cd" || ev[0].Payload["workspace_path"] != dest {
		t.Fatalf("workspace.moved: %+v", ev)
	}
	roots, err := c.WorkspaceRoots(ctx, sid)
	if err != nil || roots.Primary != dest {
		t.Fatalf("roots: %v %+v", err, roots)
	}
	if err := c.Do(ctx, "session.move", map[string]any{"session_id": sid, "path": dest}, &r); err != nil || r.Changed {
		t.Fatalf("again: %v %+v", err, r)
	}
	obs := d.Client(t)
	attach(t, obs, sid, "controller")
	err = obs.Do(ctx, "session.move", map[string]any{"session_id": sid, "path": dest}, &r)
	wantCode(t, err, -32004, "controller move")
}

// CMD-41: session.move obeys the Cd rules as Claude Code's /cd does: a
// deny rule excludes directories, allow rules make an allowlist, and the
// refusals are Claude Code's texts. check refuses the same way.
func TestSessionMoveCdRules(t *testing.T) {
	base := t.TempDir()
	if real, err := filepath.EvalSymlinks(base); err == nil {
		base = real
	}
	for _, sub := range []string{"ok", "no/x"} {
		if err := os.MkdirAll(filepath.Join(base, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	outside := t.TempDir()
	if real, err := filepath.EvalSymlinks(outside); err == nil {
		outside = real
	}
	pat := "/" + base // "//abs": rooted at the filesystem root
	d, _ := startWS(t, func(c *config.Config) {
		c.Permissions.Rules = []config.RuleConfig{
			{Tools: []string{"Cd"}, Resources: []string{pat + "/no/**"}, Effect: "deny"},
			{Tools: []string{"Cd"}, Resources: []string{pat + "/**"}, Effect: "allow"},
		}
	})
	ctx := context.Background()
	c := d.Client(t)
	sid := newSession(t, c, filepath.Join(d.Dir, "ws"), "approver")
	var r struct {
		Primary string
		Changed bool
	}
	// The refusal shows a directory under the home folder as ~/… (as
	// session.move does), so the test passes wherever the temp folder is.
	home, _ := os.UserHomeDir()
	shown := func(p string) string {
		if home != "" && (p == home || strings.HasPrefix(p, home+string(filepath.Separator))) {
			return "~" + strings.TrimPrefix(p, home)
		}
		return p
	}
	for _, check := range []bool{true, false} {
		err := c.Do(ctx, "session.move", map[string]any{"session_id": sid, "path": filepath.Join(base, "no", "x"), "check": check}, &r)
		want := "Can't move to " + shown(filepath.Join(base, "no", "x")) + " — it's excluded by the Cd(" + pat + "/no/**) rule in daemon configuration. Pick a directory outside that rule, or update it in /permissions."
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("denied (check %v): %v", check, err)
		}
		wantCode(t, err, -32602, "denied move")
		err = c.Do(ctx, "session.move", map[string]any{"session_id": sid, "path": outside, "check": check}, &r)
		want = "Can't move to " + shown(outside) + " — /cd is limited to directories matching " + pat + "/**. Pick a matching directory, or add a Cd rule in /permissions."
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("outside the allowlist (check %v): %v", check, err)
		}
	}
	if ev := replay(t, c, sid, "workspace.moved"); len(ev) != 0 {
		t.Fatalf("a refused move moved: %+v", ev)
	}
	if err := c.Do(ctx, "session.move", map[string]any{"session_id": sid, "path": filepath.Join(base, "ok")}, &r); err != nil || !r.Changed || r.Primary != filepath.Join(base, "ok") {
		t.Fatalf("allowed move: %v %+v", err, r)
	}
}
