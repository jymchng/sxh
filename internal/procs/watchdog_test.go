package procs

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func (h *harness) waitInput(kind string) delivered {
	h.t.Helper()
	var out delivered
	eventually(h.t, "a "+kind+" notice", func() bool {
		for _, d := range h.delivered() {
			if d.meta[MetaKind] == kind {
				out = d
				return true
			}
		}
		return false
	})
	return out
}

// TestInteractivePromptWarning: a background command silent on a prompt
// is reported once with Claude Code's notice (zhn, nJr, kSd).
func TestInteractivePromptWarning(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.PromptPoll, c.PromptQuiet = 20*time.Millisecond, 60*time.Millisecond })
	rec := h.start(`printf 'Installing\nProceed with the change? (y/n) '; sleep 30`, func(s *StartSpec) {
		s.NotifyOnExit, s.Name, s.CallID = true, "install deps", "call_1"
	})
	d := h.waitInput(KindProcessStalled)
	want := "<task-notification>\n<task-id>" + rec.ID + "</task-id>\n<tool-use-id>call_1</tool-use-id>\n<output-file>" + rec.LogPath + "</output-file>\n" +
		"<summary>Background command \"install deps\" appears to be waiting for interactive input</summary>\n</task-notification>\n" +
		"Last output:\nInstalling\nProceed with the change? (y/n)\n\n" +
		"The command is likely blocked on an interactive prompt. Stop this task and re-run with piped input (e.g., `echo y | command`) or a non-interactive flag if one exists."
	if d.input != want {
		t.Fatalf("notice:\n%s\nwant:\n%s", d.input, want)
	}
	time.Sleep(200 * time.Millisecond)
	n := 0
	for _, d := range h.delivered() {
		if d.meta[MetaKind] == KindProcessStalled {
			n++
		}
	}
	if n != 1 {
		t.Fatalf("%d warnings, want one", n)
	}
	if _, err := h.m.Stop(t.Context(), rec.ID, "", ""); err != nil {
		t.Fatal(err)
	}
}

func TestLooksLikePrompt(t *testing.T) {
	for in, want := range map[string]bool{
		"x\nContinue? ":                     true,
		"Overwrite? [y/N]":                  true,
		"Press any key to continue\n":       true,
		"Press ENTER":                       true,
		"Are you sure you want to go on?  ": true,
		"do it (yes/no)":                    true,
		"[Y/n]":                             true,
		"compiling…":                        false,
		"Continue? yes\nbuilding":           false,
		"":                                  false,
	} {
		if got := LooksLikePrompt(in); got != want {
			t.Errorf("%q: %v", in, got)
		}
	}
}

// TestBackgroundDeadline: in a session nobody watches a background
// command is stopped at its time limit and reported with Claude Code's
// notice and note (Lxr, Khn, Aii.deadline, nfo.deadline).
func TestBackgroundDeadline(t *testing.T) {
	h := newHarness(t, nil)
	var asked time.Duration
	h.m.deps.BackgroundDeadline = func(sessionID string, requested time.Duration) (time.Duration, time.Duration) {
		asked = requested
		return 150 * time.Millisecond, 20 * time.Minute
	}
	rec := h.start("sleep 30", func(s *StartSpec) {
		s.NotifyOnExit, s.Name, s.CallID, s.Timeout = true, "long build", "call_2", 7*time.Second
	})
	d := h.waitInput(KindProcessDeadline)
	if asked != 7*time.Second {
		t.Fatalf("requested timeout %s", asked)
	}
	want := "<task-notification>\n<task-id>" + rec.ID + "</task-id>\n<tool-use-id>call_2</tool-use-id>\n<output-file>" + rec.LogPath + "</output-file>\n" +
		"<status>killed</status>\n<summary>Background command \"long build\" was stopped after reaching its background time limit</summary>\n" +
		"<note>If the work in progress still needs it, start it again with `run_in_background` and a longer `timeout`. If it already had the longest `timeout` allowed, do not restart it. Either way, report that it was stopped. The longest `timeout` allowed in this session is 1200000 ms (20 minutes).</note>\n</task-notification>"
	if d.input != want {
		t.Fatalf("notice:\n%s\nwant:\n%s", d.input, want)
	}
	got := h.waitStatus(rec.ID, StatusKilled)
	if got.Detail != DeadlineDetail {
		t.Fatalf("detail %q", got.Detail)
	}
	for _, d := range h.delivered() {
		if d.meta[MetaKind] == KindProcessExit {
			t.Fatalf("a second notice: %s", d.input)
		}
	}
	// At the two-hour maximum the note names no limit.
	if n := DeadlineNote(2 * time.Hour); strings.Contains(n, "longest `timeout` allowed in this session") {
		t.Fatalf("note: %s", n)
	}
}

// TestNoDeadlineWhenWatched: a session someone watches has no limit.
func TestNoDeadlineWhenWatched(t *testing.T) {
	h := newHarness(t, nil)
	h.m.deps.BackgroundDeadline = func(string, time.Duration) (time.Duration, time.Duration) { return 0, 0 }
	rec := h.start("sleep 0.3", func(s *StartSpec) { s.NotifyOnExit = true })
	h.waitStatus(rec.ID, StatusExited)
	h.waitInput(KindProcessExit)
}

// TestQuietCheckin: with processes.quiet_checkin set, a silent command
// is reported with Claude Code's check-in (Axr); the next one needs
// twice the silence; off by default.
func TestQuietCheckin(t *testing.T) {
	h := newHarness(t, func(c *Config) { c.QuietCheckin, c.quietCheckinExact = time.Hour, true })
	a := h.start("sleep 30", func(s *StartSpec) { s.NotifyOnExit, s.Name, s.CallID = true, "server", "call_a" })
	b := h.start("sleep 30", func(s *StartSpec) { s.NotifyOnExit, s.Name = true, "watcher <x>" })
	now := time.Now()
	if n := h.m.QuietCheckins(now.Add(30 * time.Minute)); n != 0 {
		t.Fatalf("a check-in before the interval: %d", n)
	}
	if n := h.m.QuietCheckins(now.Add(90 * time.Minute)); n != 1 {
		t.Fatalf("check-ins: %d", n)
	}
	d := h.waitInput(KindProcessCheckin)
	first, other := a, b
	if d.meta[MetaProcessID] == b.ID {
		first, other = b, a
	}
	name := map[string]string{a.ID: "server", b.ID: "watcher &lt;x&gt;"}
	wantHead := "<summary>Background command \"" + name[first.ID] + "\" is still running after 1h 30m, with no new output for 1h 30m</summary>\n</task-notification>\n" +
		"This is a check-in, not a completion. The command may be working quietly, or it may be hung: waiting on a lock, on input, or on a process that will never exit. Find out which before you wait any longer: read its output file and look at its processes. If it is stuck, stop this task and get the work done another way. If it is making progress, or is meant to keep running (a server, a watcher), leave it and end your turn. The next check-in comes after another 2h of silence.\n" +
		"It speaks for your other background commands too, which get none of their own. Look at any that has been silent for longer than it should:\n" +
		"- " + other.ID + " \"" + name[other.ID] + "\": no new output for 1h 30m, output file " + other.LogPath
	if !strings.HasSuffix(d.input, wantHead) || strings.Contains(d.input, "<status>") {
		t.Fatalf("check-in:\n%s\nwant suffix:\n%s", d.input, wantHead)
	}
	// The next check-in waits for twice the interval since this one.
	if n := h.m.QuietCheckins(now.Add(90*time.Minute + 119*time.Minute)); n != 0 {
		t.Fatalf("a check-in before the doubled interval: %d", n)
	}
	if n := h.m.QuietCheckins(now.Add(90*time.Minute + 121*time.Minute)); n != 1 {
		t.Fatalf("second check-in: %d", n)
	}
	// A busy session is left alone; a user message ends the watch of
	// the commands started before it.
	h.m.deps.SessionBusy = func(string) bool { return true }
	if n := h.m.QuietCheckins(now.Add(24 * time.Hour)); n != 0 {
		t.Fatalf("a check-in into a busy session: %d", n)
	}
	h.m.deps.SessionBusy = nil
	h.m.deps.LastUserInput = func(string) time.Time { return time.Now().Add(time.Minute) }
	if n := h.m.QuietCheckins(now.Add(48 * time.Hour)); n != 0 {
		t.Fatalf("a check-in for commands the user wrote after: %d", n)
	}
	off := newHarness(t, nil)
	if off.m.cfg.QuietCheckin != 0 {
		t.Fatal("quiet check-ins must be off by default")
	}
	if c := (Config{QuietCheckin: time.Second}).withDefaults(); c.QuietCheckin != 0 {
		t.Fatal("an interval under 10s is off, as Claude Code's")
	}
}

// Claude Code's test of a command that waits by sleeping (tMe).
func TestSleeping(t *testing.T) {
	for cmd, want := range map[string]bool{
		"sleep 20":                                true,
		"sleep 19":                                false,
		"sleep 1m && make":                        true,
		"make test; sleep -s 30":                  true,
		"while true; do curl x; sleep 2; done":    true,
		"until sleep 1; do :; done":               true,
		"for i in 1 2; do echo $i; done; sleep 3": false,
		"make test":                               false,
		"echo sleeping 30":                        false,
	} {
		if got := Sleeping(cmd); got != want {
			t.Errorf("Sleeping(%q) = %v, want %v", cmd, got, want)
		}
	}
	if Sleeping("sleep 30 #" + strings.Repeat("x", 10000)) {
		t.Error("a command over 10000 characters counts as sleeping")
	}
}

// CLAUDE_CODE_DISABLE_BACKGROUND_TASKS: a request to move a running
// command to the background is answered with Claude Code's text and the
// command keeps running in the foreground.
func TestBackgroundDisabled(t *testing.T) {
	h := newHarness(t, nil)
	h.m.deps.BackgroundDisabled = func(sessionID string) bool { return sessionID == "ses_1" }
	done := make(chan ForegroundResult, 1)
	go func() {
		res, _ := h.m.RunForeground(context.Background(), ForegroundSpec{SessionID: "ses_1", CallID: "call_1", Cwd: h.dir, Command: "sleep 0.6; echo end"})
		done <- res
	}()
	eventually(t, "the foreground run to be registered", func() bool { return len(h.m.ForegroundCalls("ses_1")) == 1 })
	_, err := h.m.Background(context.Background(), "ses_1", "call_1")
	if !errors.Is(err, ErrBackgroundDisabled) || !errors.Is(err, ErrConflict) || !strings.HasSuffix(err.Error(), "Background tasks are disabled in this session.") {
		t.Fatalf("Background: %v", err)
	}
	if res := <-done; res.Backgrounded != nil || !strings.Contains(string(res.Stdout), "end") {
		t.Fatalf("the command did not finish in the foreground: %+v", res)
	}
}

// TestBackgroundDeadlineAtMaximum: a command stopped at a limit that was
// already the session's longest gets Claude Code 2.1.349's note (Claude
// may keep waiting for a job still making progress, or resume it), not
// the "start it again with a longer timeout" one (D349-41).
func TestBackgroundDeadlineAtMaximum(t *testing.T) {
	h := newHarness(t, nil)
	h.m.deps.BackgroundDeadline = func(string, time.Duration) (time.Duration, time.Duration) {
		return 150 * time.Millisecond, 150 * time.Millisecond
	}
	h.start("sleep 30", func(s *StartSpec) { s.NotifyOnExit, s.Name = true, "long job" })
	d := h.waitInput(KindProcessDeadline)
	if !strings.Contains(d.input, "<note>"+DeadlineAtMaxNote+"</note>") {
		t.Fatalf("notice:\n%s", d.input)
	}
	if got := DeadlineNoteFor(time.Hour, 2*time.Hour); got != DeadlineNote(2*time.Hour) {
		t.Errorf("under the maximum: %q", got)
	}
	if got := DeadlineNoteFor(2*time.Hour, 2*time.Hour); got != DeadlineAtMaxNote {
		t.Errorf("at the maximum: %q", got)
	}
}
