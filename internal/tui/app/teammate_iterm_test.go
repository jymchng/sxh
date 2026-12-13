package app

import (
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeIt2 replaces the helper processes of the iTerm2 panes: the login
// shell lookup and it2 itself. It records every call as one line.
type fakeIt2 struct {
	mu      sync.Mutex
	calls   []string
	found   string          // what `command -v it2` prints ("" = not found)
	listErr bool            // `it2 session list` fails
	dead    map[string]bool // sessions a split cannot target any more
	n       int
}

func (f *fakeIt2) run(_ time.Duration, name string, args ...string) procResult {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, strings.ReplaceAll(name+" "+strings.Join(args, " "), "\x15", "^U"))
	if len(args) == 2 && args[0] == "-lc" {
		if f.found == "" {
			return procResult{code: 1}
		}
		return procResult{stdout: "motd line\n" + f.found + "\n"}
	}
	switch strings.Join(args[:2], " ") {
	case "session list":
		if f.listErr {
			return procResult{code: 1, stderr: "Python API not enabled"}
		}
		var alive []string
		for i := 1; i <= f.n; i++ {
			if id := "S" + string(rune('0'+i)); !f.dead[id] {
				alive = append(alive, id)
			}
		}
		return procResult{stdout: strings.Join(alive, "\n")}
	case "session split":
		if target := args[len(args)-1]; f.dead[target] {
			return procResult{code: 1, stderr: "no such session"}
		}
		f.n++
		return procResult{stdout: "Created new pane: S" + string(rune('0'+f.n)) + "\n"}
	}
	return procResult{}
}

func (f *fakeIt2) take() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := strings.Join(f.calls, "\n")
	f.calls = nil
	return out
}

func withFakeIt2(t *testing.T, f *fakeIt2) {
	t.Helper()
	oldRun, oldBackend, oldExe := procRun, itermBackend, selfExe
	procRun, itermBackend = f.run, &itermPanes{}
	selfExe = func() string { return "/Applications/My Apps/sxh" }
	t.Cleanup(func() { procRun, itermBackend, selfExe = oldRun, oldBackend, oldExe })
	t.Setenv("TMUX", "")
	t.Setenv("TMUX_PANE", "")
	t.Setenv("SHELL", "/bin/zsh")
	t.Setenv("TERM_PROGRAM", "iTerm.app")
	t.Setenv("ITERM_SESSION_ID", "w0t0p0:LEAD-UUID")
}

// OWN-035: inside iTerm2, teammateMode "auto" and "iterm2" give each
// teammate an iTerm2 pane with Claude Code 2.1.337's it2 command
// sequence: the lookup through the login shell and `session list`, the
// first split with -v from the lead's session, the next ones from the
// last teammate's, Ctrl+U and `session run` for the command, and
// `session close -f` when the teammate leaves.
func TestTeammateITermPanes(t *testing.T) {
	for _, mode := range []string{"auto", "iterm2"} {
		t.Run(mode, func(t *testing.T) {
			it2 := &fakeIt2{found: "/opt/homebrew/bin/it2"}
			withFakeIt2(t, it2)
			f := cfgFixture(t, map[string]string{"settings.json": `{"teammateMode": "` + mode + `"}`}, nil)
			f.emit(teamEvent(f, map[string]any{"name": "researcher", "color": "blue", "session_id": "ses-t1"}))
			f.emit(teamEvent(f, map[string]any{"name": "researcher", "color": "blue", "session_id": "ses-t1"},
				map[string]any{"name": "tester", "color": "green", "session_id": "ses-t2"}))
			want := strings.Join([]string{
				"/bin/zsh -lc command -v it2",
				"/opt/homebrew/bin/it2 session list",
				"/opt/homebrew/bin/it2 session split -v -s LEAD-UUID",
				"/opt/homebrew/bin/it2 session send -s S1 ^U",
				"/opt/homebrew/bin/it2 session run -s S1 '/Applications/My Apps/sxh' attach ses-t1",
				"/opt/homebrew/bin/it2 session split -s S1",
				"/opt/homebrew/bin/it2 session send -s S2 ^U",
				"/opt/homebrew/bin/it2 session run -s S2 '/Applications/My Apps/sxh' attach ses-t2",
			}, "\n")
			if got := it2.take(); got != want {
				t.Fatalf("it2 calls:\n%s\nwant:\n%s", got, want)
			}
			if f.toastText() != "" {
				t.Fatalf("toast %q", f.toastText())
			}
			// The second teammate leaves: its pane closes.
			f.emit(teamEvent(f, map[string]any{"name": "researcher", "color": "blue", "session_id": "ses-t1"}))
			if got := it2.take(); got != "/opt/homebrew/bin/it2 session close -f -s S2" {
				t.Fatalf("leaving teammate: %q", got)
			}
			// All leave: the next teammate splits from the lead again.
			f.emit(teamEvent(f))
			f.emit(teamEvent(f, map[string]any{"name": "third", "session_id": "ses-t3"}))
			if got := it2.take(); !strings.Contains(got, "session close -f -s S1") || !strings.Contains(got, "session split -v -s LEAD-UUID") {
				t.Fatalf("after all left:\n%s", got)
			}
		})
	}
}

// A split whose target teammate pane is gone drops that session and
// splits again (from the lead once no teammate pane is left); without a
// session id in ITERM_SESSION_ID the active session is split; a command
// with a control character is refused.
func TestITermBackendRecovery(t *testing.T) {
	it2 := &fakeIt2{dead: map[string]bool{}}
	withFakeIt2(t, it2)
	b := itermBackend
	if !b.available() {
		t.Fatal("it2 on PATH was not found")
	}
	if id, err := b.create(); err != nil || id != "S1" {
		t.Fatalf("first pane = %q, %v", id, err)
	}
	it2.dead["S1"] = true // the user closed the pane
	it2.take()
	id, err := b.create()
	if err != nil || id != "S2" {
		t.Fatalf("pane after a dead target = %q, %v", id, err)
	}
	want := "it2 session split -s S1\nit2 session list\nit2 session split -v -s LEAD-UUID"
	if got := it2.take(); got != want {
		t.Fatalf("recovery calls:\n%s\nwant:\n%s", got, want)
	}
	t.Setenv("ITERM_SESSION_ID", "no-colon")
	b.kill("S2")
	it2.take()
	if _, err := b.create(); err != nil {
		t.Fatal(err)
	}
	if got := it2.take(); got != "it2 session split -v" {
		t.Fatalf("split without a lead session id: %q", got)
	}
	err = b.send("S3", "echo a\x1bb")
	if err == nil || err.Error() != "Refusing to send command containing control character U+001B to terminal pane" {
		t.Fatalf("control character: %v", err)
	}
	if got := it2.take(); got != "" {
		t.Fatalf("a refused command reached it2: %q", got)
	}
}

// Fallbacks, with Claude Code's texts: an explicit "iterm2" outside
// iTerm2 or without a reachable it2 names the reason; "auto" inside
// iTerm2 without it2 runs the teammate in this session and says how to
// force iTerm2 panes.
func TestTeammateITermFallbacks(t *testing.T) {
	t.Run("explicit outside iTerm2", func(t *testing.T) {
		it2 := &fakeIt2{found: "/usr/bin/it2"}
		withFakeIt2(t, it2)
		t.Setenv("TERM_PROGRAM", "Apple_Terminal")
		t.Setenv("ITERM_SESSION_ID", "")
		f := cfgFixture(t, map[string]string{"settings.json": `{"teammateMode": "iterm2"}`}, nil)
		f.emit(teamEvent(f, map[string]any{"name": "researcher", "session_id": "ses-t1"}))
		if got := it2.take(); got != "" {
			t.Fatalf("it2 called outside iTerm2: %q", got)
		}
		if got := f.toastText(); got != itermNotInITerm2 {
			t.Fatalf("toast %q", got)
		}
	})
	t.Run("explicit without it2", func(t *testing.T) {
		it2 := &fakeIt2{found: "/usr/bin/it2", listErr: true}
		withFakeIt2(t, it2)
		f := cfgFixture(t, map[string]string{"settings.json": `{"teammateMode": "iterm2"}`}, nil)
		f.emit(teamEvent(f, map[string]any{"name": "researcher", "session_id": "ses-t1"}))
		if got := it2.take(); got != "/bin/zsh -lc command -v it2\n/usr/bin/it2 session list" {
			t.Fatalf("it2 calls: %q", got)
		}
		if got := f.toastText(); got != itermNoIt2 {
			t.Fatalf("toast %q", got)
		}
	})
	t.Run("auto without it2", func(t *testing.T) {
		it2 := &fakeIt2{listErr: true}
		withFakeIt2(t, it2)
		f := cfgFixture(t, map[string]string{"settings.json": `{"teammateMode": "auto"}`}, nil)
		f.emit(teamEvent(f, map[string]any{"name": "researcher", "session_id": "ses-t1"}))
		if got := f.toastText(); got != teammateFallback+itermForceHint {
			t.Fatalf("toast %q", got)
		}
		// The answer is kept: a second teammate does not probe again.
		it2.take()
		f.emit(teamEvent(f, map[string]any{"name": "researcher", "session_id": "ses-t1"}, map[string]any{"name": "b", "session_id": "ses-t2"}))
		if got := it2.take(); got != "" {
			t.Fatalf("it2 probed again: %q", got)
		}
	})
	t.Run("tmux wins for auto inside tmux", func(t *testing.T) {
		it2 := &fakeIt2{found: "/usr/bin/it2"}
		withFakeIt2(t, it2)
		t.Setenv("TMUX", "/tmp/tmux-1/default,1,0")
		t.Setenv("TMUX_PANE", "%0")
		calls := fakeTmux(t)
		f := cfgFixture(t, map[string]string{"settings.json": `{"teammateMode": "auto"}`}, nil)
		f.emit(teamEvent(f, map[string]any{"name": "researcher", "session_id": "ses-t1"}))
		if it2.take() != "" || len(*calls) == 0 || !strings.HasPrefix((*calls)[0], "split-window") {
			t.Fatalf("it2 %q tmux %q", it2.take(), *calls)
		}
	})
}

// OWN-040: a teammate's pane starts `sxh attach` under the corporate
// launcher; a launcher that cannot be used opens no pane and says why,
// with Claude Code's text.
func TestTeammatePaneUnderProcessWrapper(t *testing.T) {
	launcher := t.TempDir() + "/launch"
	if err := os.WriteFile(launcher, []byte("#!/bin/sh\nexec \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SXH_PROCESS_WRAPPER", launcher+" --zone tm")
	t.Setenv("TMUX", "/tmp/tmux-1/default,1,0")
	t.Setenv("TMUX_PANE", "%0")
	calls := fakeTmux(t)
	f := cfgFixture(t, map[string]string{"settings.json": `{"teammateMode": "tmux"}`}, nil)
	f.emit(teamEvent(f, map[string]any{"name": "researcher", "session_id": "ses-t1"}))
	if want := "split-window -d -t %0 -h -l 70% -P -F #{pane_id} -- " + launcher + " --zone tm /bin/sxh attach ses-t1"; len(*calls) == 0 || (*calls)[0] != want {
		t.Fatalf("tmux calls %q, want first %q", *calls, want)
	}

	t.Setenv("SXH_PROCESS_WRAPPER", "not-absolute")
	*calls = nil
	f = cfgFixture(t, map[string]string{"settings.json": `{"teammateMode": "tmux"}`}, nil)
	f.emit(teamEvent(f, map[string]any{"name": "researcher", "session_id": "ses-t1"}))
	want := "CLAUDE_CODE_PROCESS_WRAPPER: the launcher must be an absolute path, not a bare name resolved via PATH — the teammate is not started unwrapped; fix the launcher setting, then retry"
	if len(*calls) != 0 || f.toastText() != want {
		t.Fatalf("calls %q toast %q", *calls, f.toastText())
	}
}
