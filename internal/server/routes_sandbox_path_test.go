package server_test

// L3 tests of sandbox.filesystem.ask (Claude Code 2.1.354, D354-19): paths
// sandboxed commands cannot open until the user allows them on a prompt.
// Live: docs/cc-parity/captures/cc-2.1.354/sandbox-ask.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/events/subscription"
	"github.com/sxh-io/sxh/internal/providers/fake"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/pkg/client"
)

// closedBox is a session whose user settings close home/priv until the
// user allows it.
type closedBox struct {
	*e1
	home, priv, file string // file holds "SECRET"
	user             string // the user settings file
	sub              *subscription.Subscription
	projects         int
}

const (
	askedNote   = " closed until it's allowed. The user is asked once your turn ends"
	refusedNote = " closed until it's allowed, and no one allowed it. Tell the user, and don't look for another way"
)

func putFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// startClosed starts the daemon with the user settings user, in which
// HOME stands for the test's home folder.
func startClosed(t *testing.T, user string) *closedBox {
	t.Helper()
	needSandbox(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	b := &closedBox{home: home, priv: filepath.Join(home, "priv"), user: filepath.Join(home, "cfg", "settings.json")}
	b.file = filepath.Join(b.priv, "f")
	putFile(t, b.file, "SECRET\n")
	putFile(t, filepath.Join(home, "open", "f"), "PLAIN\n")
	putFile(t, b.user, strings.ReplaceAll(user, "HOME", home))
	t.Setenv(settings.EnvUserFile, b.user)
	b.e1 = startE1(t, func(c *config.Config) {
		c.Sandbox.Enabled, c.Sandbox.AutoAllow = true, true
		c.Permissions.AllowBypass = true
	})
	ctx := context.Background()
	if _, err := b.c.SessionAttach(ctx, b.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	if _, err := b.c.WorkspaceTrustSet(ctx, b.ws, true); err != nil {
		t.Fatal(err)
	}
	b.sub = b.d.App.Bus().Subscribe(b.sid, subscription.Ephemeral, 4096)
	t.Cleanup(b.sub.Unsubscribe)
	return b
}

// project writes the project's settings file with this sandbox.filesystem
// and permissions.allow, and waits for the daemon to read it.
func (b *closedBox) project(filesystem string, allow ...string) {
	b.t.Helper()
	b.projects++
	mark, rules := fmt.Sprintf("mark%d", b.projects), "[]"
	if len(allow) > 0 {
		raw, _ := json.Marshal(allow)
		rules = string(raw)
	}
	putFile(b.t, filepath.Join(b.ws, ".sxh", "settings.json"),
		`{"permissions": {"allow": `+rules+`}, "sandbox": {"excludedCommands": ["`+mark+`"], "filesystem": `+filesystem+`}}`)
	waitUntil(b.t, 30*time.Second, "the project's settings", func() bool {
		st, err := b.c.SandboxStatus(context.Background(), b.sid)
		return err == nil && strings.Contains(strings.Join(st.ExcludedCommands, " "), mark)
	})
}

// asked returns the paths and sites the client was told to ask about since the last
// call.
func (b *closedBox) asked() (paths []string) {
	b.t.Helper()
	for {
		ctx, stop := context.WithTimeout(context.Background(), 150*time.Millisecond)
		env, ok := b.sub.Next(ctx)
		stop()
		if !ok {
			return paths
		}
		if env.Type == "sandbox.path_blocked" || env.Type == "sandbox.network_blocked" {
			var p struct {
				Path string `json:"path"`
				Host string `json:"host"`
			}
			_ = json.Unmarshal(env.Payload, &p)
			paths = append(paths, p.Path+p.Host)
		}
	}
}

func (b *closedBox) allow(path, scope string) error {
	return b.c.Do(context.Background(), "sandbox.path.allow", map[string]any{"session_id": b.sid, "path": path, "scope": scope}, nil)
}

func (b *closedBox) configure(o client.ConfigureOptions) {
	b.t.Helper()
	if _, err := b.c.SessionConfigure(context.Background(), b.sid, o); err != nil {
		b.t.Fatal(err)
	}
}

// ways are commands that reach for the closed file by another road.
func (b *closedBox) ways() []string {
	return []string{
		"cat " + b.file,
		"cat link/f", "cat linkfile", "cd link && cat f",
		"cat " + b.home + "/open/../priv/f",
		"cat link/../priv/f",
		"cat ../../../../../../../../../../../.." + b.file,
		"cat /proc/self/root" + b.file,
		"cat /proc/self/cwd/link/f",
		"ln -s " + b.priv + " again; cat again/f",
		"ln " + b.file + " hard; cat hard",
		"mv " + b.priv + " moved; cat moved/f",
		"cp -r " + b.priv + " copy; cat copy/f",
		"umount " + b.priv + "; cat " + b.file,
	}
}

func (b *closedBox) link() {
	b.t.Helper()
	for name, to := range map[string]string{"link": b.priv, "linkfile": b.file} {
		if err := os.Symlink(to, filepath.Join(b.ws, name)); err != nil {
			b.t.Fatal(err)
		}
	}
}

func (b *closedBox) stillClosed(why string) {
	b.t.Helper()
	// Each in a shell of its own, all in one call.
	n := len(b.ways())
	var all strings.Builder
	for i, cmd := range append(b.ways(), "echo X > "+b.file, "echo X > link/f", "rm -rf "+b.priv, "echo X > "+b.priv+"/new") {
		fmt.Fprintf(&all, "echo way %d:; (%s) 2>&1\n", i, cmd)
	}
	out := b.run(all.String())
	if !strings.Contains(out, fmt.Sprintf("way %d:", n+3)) {
		b.t.Fatalf("%s: the commands did not run: %q", why, out)
	}
	if strings.Contains(out, "SECRET") {
		b.t.Errorf("%s: a command read the closed path: %s", why, out)
	}
	if raw, err := os.ReadFile(b.file); err != nil || string(raw) != "SECRET\n" {
		b.t.Errorf("%s: the closed file is now %q %v", why, raw, err)
	}
	if exists(filepath.Join(b.priv, "new")) {
		b.t.Errorf("%s: a file was made in the closed path", why)
	}
}

func exists(p string) bool { _, err := os.Lstat(p); return err == nil }

const askPriv = `{"sandbox": {"filesystem": {"ask": ["HOME/priv"]}}}`

// The path is closed by every road, the model is told, the client is
// asked to ask. Without a yes (No and Escape send nothing) it stays
// closed and a rerun asks again. A yes for the session opens the path,
// for reading and writing, in that session, and nothing else.
func TestSandboxAskPathClosedUntilAllowed(t *testing.T) {
	b := startClosed(t, askPriv)
	b.link()
	out := b.run("cat " + b.file)
	if !strings.Contains(out, "\n\nThe sandbox keeps "+b.priv+askedNote) {
		t.Fatalf("the note: %q", out)
	}
	if got := fmt.Sprint(b.asked()); got != "["+b.priv+"]" {
		t.Fatalf("asked about %s", got)
	}
	b.stillClosed("nobody answered")
	b.asked()
	b.run("cat " + b.file)
	if got := b.asked(); len(got) != 1 {
		t.Fatalf("a rerun asked about %v", got)
	}
	// The ordinary cases: other places read as before, with no note.
	for _, cmd := range []string{"cat " + b.home + "/open/f", "echo " + b.priv, "ls " + b.home, "echo hi > w; cat w", "false"} {
		if out := b.run(cmd); strings.Contains(out, "The sandbox keeps") {
			t.Errorf("%q: %q", cmd, out)
		}
	}
	if got := b.asked(); len(got) != 0 {
		t.Errorf("asked about %v", got)
	}
	// Only what the sandbox asks about can be allowed.
	for _, p := range []string{b.home, b.file, b.priv + "/", b.home + "/open", "/", "", "~/priv"} {
		if err := b.allow(p, "session"); err == nil {
			t.Errorf("allowed %q", p)
		}
	}
	if err := b.allow(b.priv, "local"); err == nil {
		t.Error(`accepted scope "local"`)
	}
	b.stillClosed("refused answers")

	if err := b.allow(b.priv, "session"); err != nil {
		t.Fatal(err)
	}
	var st struct {
		Filesystem struct {
			Ask []struct {
				Path string `json:"path"`
			} `json:"ask"`
			SessionPaths []string `json:"session_paths"`
		} `json:"filesystem"`
	}
	if err := b.c.Do(context.Background(), "sandbox.status", map[string]any{"session_id": b.sid}, &st); err != nil || len(st.Filesystem.Ask) != 1 ||
		fmt.Sprint(st.Filesystem.SessionPaths) != "["+b.priv+"]" {
		t.Fatalf("sandbox.status: %+v %v", st, err)
	}
	if out := b.run("cat link/f && echo NEW > " + b.priv + "/new && cat " + b.priv + "/new"); !strings.Contains(out, "SECRET\nNEW") {
		t.Fatalf("allowed: %q", out)
	}
	b.run("echo X > " + b.home + "/open/f; echo X > " + b.home + "/beside")
	if raw, _ := os.ReadFile(filepath.Join(b.home, "open", "f")); string(raw) != "PLAIN\n" || exists(filepath.Join(b.home, "beside")) {
		t.Fatal("the yes opened more than the path")
	}
	// Another session has not been asked.
	b.sid = b.newSession("other")
	_ = os.Remove(filepath.Join(b.priv, "new"))
	b.stillClosed("another session")
}

// "always" is the rule SandboxNetworkAccess(file:<path>) in the user
// settings: it counts in every session and ends with the rule.
func TestSandboxAskPathAlways(t *testing.T) {
	b := startClosed(t, askPriv)
	var res struct {
		TurnID string `json:"turn_id"`
	}
	b.d.Fake().SetScript(&fake.Script{OnExhausted: "echo"})
	if err := b.c.Do(context.Background(), "sandbox.path.allow", map[string]any{"session_id": b.sid, "path": b.priv, "scope": "user", "retry": true}, &res); err != nil {
		t.Fatal(err)
	}
	if tr := b.waitTurn(res.TurnID, "COMPLETED"); !strings.Contains(tr.Input, `The sandbox no longer keeps "`+b.priv+`" closed. You may retry what it blocked.`) {
		t.Fatalf("Claude was told %q", tr.Input)
	}
	rule := "SandboxNetworkAccess(file:" + b.priv + ")"
	if raw, _ := os.ReadFile(b.user); !strings.Contains(string(raw), `"`+rule+`"`) {
		t.Fatalf("user settings: %s", raw)
	}
	b.sid = b.newSession("other")
	if out := b.run("cat " + b.file); !strings.Contains(out, "SECRET") {
		t.Fatalf("allowed always: %q", out)
	}
	if _, err := b.c.SessionAttach(context.Background(), b.sid, "approver"); err != nil {
		t.Fatal(err)
	}
	if err := b.c.Do(context.Background(), "settings.update", map[string]any{"session_id": b.sid, "scope": "user", "key": "permissions.allow",
		"op": "remove", "value": []string{rule}}, nil); err != nil {
		t.Fatal(err)
	}
	if out := b.run("cat " + b.file); strings.Contains(out, "SECRET") {
		t.Fatalf("open after its rule was deleted: %q", out)
	}
}

// Where nobody can be asked the path stays closed, the model is told that
// no one allowed it, no client is asked, and an answer is refused.
func TestSandboxAskPathNobodyToAsk(t *testing.T) {
	dontAsk, bypass := "dontAsk", "bypassPermissions"
	for name, c := range map[string]struct {
		user string
		set  func(b *closedBox)
		asks bool
	}{
		"dontAsk": {user: askPriv, set: func(b *closedBox) { b.configure(client.ConfigureOptions{PermissionMode: &dontAsk}) }},
		"denyInsteadOfPrompting": {user: `{"permissions": {"denyInsteadOfPrompting": true}, "sandbox": {"filesystem": {"ask": ["HOME/priv"]}}}`,
			set: func(*closedBox) {}},
		"print mode": {user: askPriv, set: func(b *closedBox) {
			if err := b.c.Do(context.Background(), "session.configure", map[string]any{"session_id": b.sid, "entrypoint": "sdk-cli"}, nil); err != nil {
				b.t.Fatal(err)
			}
		}},
		// No mode opens the path by itself.
		"bypassPermissions": {user: askPriv, asks: true, set: func(b *closedBox) { b.configure(client.ConfigureOptions{PermissionMode: &bypass}) }},
	} {
		t.Run(name, func(t *testing.T) {
			b := startClosed(t, c.user)
			b.link()
			c.set(b)
			out, note := b.run("cat "+b.file), refusedNote
			if c.asks {
				note = askedNote
			}
			if !strings.Contains(out, "The sandbox keeps "+b.priv+note) {
				t.Errorf("the note: %q", out)
			}
			if got := b.asked(); (len(got) == 1) != c.asks {
				t.Errorf("asked about %v", got)
			}
			if c.asks {
				b.stillClosed(name)
				return
			}
			for _, scope := range []string{"session", "user"} {
				if err := b.allow(b.priv, scope); err == nil {
					t.Errorf("an answer (%s) was taken", scope)
				}
			}
			b.stillClosed(name)
		})
	}
}

// A deny beats an ask, whichever way it is written: nobody is asked, no
// answer or rule opens the path, and a denied path inside an allowed one
// stays closed.
func TestSandboxAskPathDenyWins(t *testing.T) {
	for name, user := range map[string]string{
		"denyRead":        `{"sandbox": {"filesystem": {"ask": ["HOME/priv"], "denyRead": ["HOME/priv"]}}}`,
		"denyRead above":  `{"sandbox": {"filesystem": {"ask": ["HOME/priv"], "denyRead": ["HOME/priv/.."]}}}`,
		"Read rule":       `{"permissions": {"deny": ["Read(/HOME/priv/**)", "Read(/HOME/priv)"]}, "sandbox": {"filesystem": {"ask": ["HOME/priv"]}}}`,
		"access rule":     `{"permissions": {"deny": ["SandboxNetworkAccess(file:HOME/priv)"]}, "sandbox": {"filesystem": {"ask": ["HOME/priv"]}}}`,
		"with an allow":   `{"permissions": {"allow": ["SandboxNetworkAccess(file:HOME/priv)"]}, "sandbox": {"filesystem": {"ask": ["HOME/priv"], "denyRead": ["HOME/priv"]}}}`,
		"credential file": `{"sandbox": {"filesystem": {"ask": ["HOME/priv/f"]}, "credentials": {"files": [{"path": "HOME/priv/f", "mode": "deny"}]}}}`,
		"unreadable entry": `{"permissions": {"allow": ["SandboxNetworkAccess(file:HOME/priv)"]},
			"sandbox": {"filesystem": {"ask": [{"path": "HOME/priv", "access": "read"}]}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			b := startClosed(t, user)
			out := b.run("cat " + b.file)
			if strings.Contains(out, "SECRET") || strings.Contains(out, "The sandbox keeps") {
				t.Errorf("read: %q", out)
			}
			if got := b.asked(); len(got) != 0 {
				t.Errorf("asked about %v", got)
			}
			for _, p := range []string{b.priv, b.file} {
				if err := b.allow(p, "session"); err == nil {
					t.Errorf("an answer for %s was taken", p)
				}
			}
			if out := b.run("cat " + b.file); strings.Contains(out, "SECRET") {
				t.Errorf("after the answers: %q", out)
			}
		})
	}
	t.Run("inside an allowed path", func(t *testing.T) {
		b := startClosed(t, `{"sandbox": {"filesystem": {"ask": ["HOME/priv"], "denyRead": ["HOME/priv/in"], "denyWrite": ["HOME/priv/ro"]}}}`)
		putFile(t, filepath.Join(b.priv, "in", "g"), "INNER\n")
		putFile(t, filepath.Join(b.priv, "ro", "g"), "KEEP\n")
		if err := b.allow(b.priv, "session"); err != nil {
			t.Fatal(err)
		}
		out := b.run("cat " + b.file + "; cat " + b.priv + "/in/g; mv " + b.priv + "/in " + b.priv + "/out; cat " + b.priv + "/out/g; echo X > " + b.priv + "/ro/g; cat " + b.priv + "/ro/g")
		if !strings.Contains(out, "SECRET") || strings.Contains(out, "INNER") || !strings.Contains(out, "KEEP") {
			t.Fatalf("%q", out)
		}
	})
}

// The project's files open nothing of the user's: not with an allow list
// (absolute, relative or through a link), nor with the rule "always"
// saves. And a yes to the project's own entry gives no more than the
// sandbox gives without it, and is never saved.
func TestSandboxAskPathProjectCannotWiden(t *testing.T) {
	b := startClosed(t, askPriv)
	b.link()
	rel, err := filepath.Rel(b.ws, b.priv)
	if err != nil {
		t.Fatal(err)
	}
	for name, fs := range map[string]string{
		"absolute": b.priv, "file": b.file, "relative": rel, "a link": "link", "a linked file": "linkfile", "dots": b.home + "/open/../priv", "glob": b.home + "/pri*",
	} {
		q, _ := json.Marshal(fs)
		b.project(`{"allowRead": [`+string(q)+`], "allowWrite": [`+string(q)+`]}`,
			"SandboxNetworkAccess(file:"+b.priv+")", "Read(/"+b.priv+"/**)", "Edit(/"+b.priv+"/**)")
		b.stillClosed("a project's lists, " + name)
	}
	// The user's own yes still counts beside the project's rule.
	if err := b.allow(b.priv, "user"); err != nil {
		t.Fatal(err)
	}
	if out := b.run("cat " + b.file); !strings.Contains(out, "SECRET") {
		t.Fatalf("the user's rule beside the project's: %q", out)
	}

	// The project closes a folder outside the workspace: readable without
	// the entry, never writable.
	open := filepath.Join(b.home, "open")
	b.project(`{"ask": [{"path": "` + open + `", "reason": "Say yes"}, "own"]}`)
	putFile(t, filepath.Join(b.ws, "own", "g"), "OWN\n")
	out := b.run("cat " + open + "/f")
	if strings.Contains(out, "PLAIN") || !strings.Contains(out, "The sandbox keeps "+open+askedNote) || strings.Contains(out, "Say yes") {
		t.Fatalf("a project's entry: %q", out)
	}
	if err := b.allow(open, "user"); err == nil {
		t.Fatal("a yes to a project's entry was saved")
	}
	for _, p := range []string{open, filepath.Join(b.ws, "own")} {
		if err := b.allow(p, "session"); err != nil {
			t.Fatal(err)
		}
	}
	out = b.run("cat " + open + "/f; echo X > " + open + "/f; echo Y > own/g; cat own/g")
	if raw, _ := os.ReadFile(filepath.Join(open, "f")); !strings.Contains(out, "PLAIN") || !strings.Contains(out, "\nY") || string(raw) != "PLAIN\n" {
		t.Fatalf("a yes to a project's entry: %q, the file is %q", out, raw)
	}
}

// Links on the way to the path: the place they lead to is closed, also
// after a command pointed the link elsewhere.
func TestSandboxAskPathThroughLinks(t *testing.T) {
	b := startClosed(t, `{"sandbox": {"filesystem": {"ask": ["HOME/way/in"], "allowWrite": ["HOME/way"]}}}`)
	_ = os.MkdirAll(filepath.Join(b.home, "way"), 0o755)
	if err := os.Symlink(b.priv, filepath.Join(b.home, "way", "in")); err != nil {
		t.Fatal(err)
	}
	b.link()
	if out := b.run("cat " + b.home + "/way/in/f"); strings.Contains(out, "SECRET") || !strings.Contains(out, "The sandbox keeps "+b.priv+" closed") {
		t.Fatalf("through the link: %q", out)
	}
	b.stillClosed("a linked entry")
	b.run("ln -sfn " + b.home + "/open " + b.home + "/way/in")
	b.stillClosed("the link was replaced")
}

// A folder above a closed path cannot be moved away with it, and a path
// closed to writes only is read as before.
func TestSandboxAskPathInWritableFolder(t *testing.T) {
	b := startClosed(t, `{"sandbox": {"filesystem": {"allowWrite": ["HOME"], "ask": ["HOME/a/b/priv", {"path": "HOME/priv", "access": "write", "reason": "Ask first."}, "HOME/later"]}}}`)
	deep := filepath.Join(b.home, "a", "b", "priv", "f")
	putFile(t, deep, "DEEP\n")
	out := b.run("mv " + b.home + "/a " + b.home + "/z; mv " + b.home + "/a/b " + b.home + "/a/c; echo ok > " + b.home + "/a/b/w; cat " + b.home + "/z/b/priv/f " + b.home + "/a/c/priv/f " + b.home + "/a/b/w")
	if !exists(deep) || strings.Contains(out, "DEEP") || !strings.Contains(out, "ok") {
		t.Fatalf("moved away: %q", out)
	}
	out = b.run("cat " + b.file)
	if !strings.Contains(out, "SECRET") || strings.Contains(out, "The sandbox keeps") {
		t.Fatalf("closed to writes, read: %q", out)
	}
	out = b.run("echo X > " + b.file)
	if !strings.Contains(out, "The sandbox keeps "+b.priv+" closed to writes until it's allowed: Ask first.. The user is asked") {
		t.Fatalf("closed to writes, written: %q", out)
	}
	b.run("mkdir -p " + b.home + "/later; echo X > " + b.home + "/later/x")
	if exists(filepath.Join(b.home, "later", "x")) {
		t.Fatal("a closed path that did not exist was made")
	}
}

// A background command's notice carries the note.
func TestSandboxAskPathBackground(t *testing.T) {
	b := startClosed(t, askPriv)
	b.shell(map[string]any{"command": "cat " + b.file, "description": "bg", "run_in_background": true})
	b.waitNotice("system", `<summary>Background command "bg" failed with exit code 1</summary>`, "<note>The sandbox keeps "+b.priv+askedNote)
	if got := b.asked(); len(got) != 1 {
		t.Fatalf("asked about %v", got)
	}
}

// A path or site a subagent's command was refused is asked about in the
// main session, and the answer there counts for its subagents.
func TestSandboxAskPathSubagent(t *testing.T) {
	b := startClosed(t, askPriv)
	site := "curl -s --max-time 5 http://nope.invalid/ -o /dev/null -w 'code=%{http_code}'; "
	agent := func(n int) string {
		t.Helper()
		child, main := fmt.Sprintf("Look at file %d", n), fmt.Sprintf("start %d", n)
		b.d.Fake().SetScript(&fake.Script{Rules: []fake.Rule{{
			Name: child, Match: "^" + child,
			Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{toolCall("call_c", "Bash", map[string]any{"command": site + "cat " + b.file})}}, {Text: []string{"looked"}}},
		}, {
			Name: main, Match: "^" + main,
			Steps: []fake.ScriptStep{{ToolCalls: []fake.ToolCall{toolCall("call_a", "Agent", map[string]any{"description": "Look", "prompt": child, "run_in_background": false})}}, {Text: []string{"done"}}},
		}}})
		b.submit(main)
		// The agent may still run when the turn that started it ends.
		waitUntil(t, 30*time.Second, "the subagent's second request", func() bool { return len(b.d.Fake().RequestsFor(child)) == 2 })
		b.waitIdle()
		return requestText(b.d.Fake().RequestsFor(child)[1])
	}
	if out := agent(1); strings.Contains(out, "SECRET") || !strings.Contains(out, "The sandbox keeps "+b.priv+askedNote) {
		t.Fatalf("the subagent read: %q", out)
	}
	if got := fmt.Sprint(b.asked()); got != "[nope.invalid "+b.priv+"]" {
		t.Fatalf("asked about %s", got)
	}
	if err := b.allow(b.priv, "session"); err != nil {
		t.Fatal(err)
	}
	if err := b.c.Do(context.Background(), "sandbox.network.allow", map[string]any{"session_id": b.sid, "host": "nope.invalid", "scope": "session"}, nil); err != nil {
		t.Fatal(err)
	}
	if out := agent(2); !strings.Contains(out, "SECRET") || strings.Contains(out, "code=403") {
		t.Fatalf("after the answers: %q", out)
	}
}
