// Package autofixpr is sxh's /autofix-pr watcher. Claude Code 2.1.339
// starts a cloud session that GitHub's webhooks wake on CI failures and
// review comments; sxh runs the agent in the user's own daemon and this
// watcher stands for the webhooks: it polls the pull request with gh and
// prints one line per event, which a monitor of the agent's session
// delivers as a notification (docs/protocol/agents.md, Autofix PR).
package autofixpr

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"sort"
	"strings"
	"syscall"
	"time"

	"github.com/sxh-io/sxh/internal/ghproc"
)

// Command is the sxh-daemon subcommand that runs the watcher.
const Command = "autofix-watch"

// State is what one poll of the pull request read.
type State struct {
	State      string // OPEN, MERGED, CLOSED
	HeadOID    string
	Mergeable  string // MERGEABLE, CONFLICTING, UNKNOWN
	Checks     []Check
	Reviews    []Remark
	Comments   []Remark
	ReviewNote []Remark // inline review comments
}

// Check is one CI check of the head commit.
type Check struct {
	Name       string
	Status     string // COMPLETED, IN_PROGRESS, QUEUED, … ("" for a status context)
	Conclusion string // SUCCESS, FAILURE, … (a status context's state)
}

// Remark is a review, a comment or an inline review comment.
type Remark struct {
	ID     string
	Author string
	State  string // a review's state
	Body   string
	Path   string
	Line   int
}

// Tracker remembers what was already reported.
type Tracker struct {
	// Self is the gh user's login: its own comments (the agent posts with
	// the user's identity) do not wake the agent again.
	Self    string
	started bool
	seen    map[string]bool
	ciDone  map[string]bool
	conflct map[string]bool
}

// NewTracker builds a tracker.
func NewTracker(self string) *Tracker {
	return &Tracker{Self: self, seen: map[string]bool{}, ciDone: map[string]bool{}, conflct: map[string]bool{}}
}

// Events are the lines a poll adds. The first poll only records what is
// there (the agent starts by checking the PR's status itself), except a
// finished CI run of the head commit, which it reports. done: the PR is
// merged or closed; the watcher ends.
func (t *Tracker) Events(s State) (lines []string, done bool) {
	first := !t.started
	t.started = true
	switch s.State {
	case "MERGED", "CLOSED":
		return []string{fmt.Sprintf("The PR is %s; autofix stops watching it.", strings.ToLower(s.State))}, true
	}
	if s.HeadOID != "" && !t.ciDone[s.HeadOID] {
		if line, ok := ciLine(s.HeadOID, s.Checks); ok {
			t.ciDone[s.HeadOID] = true
			if !first {
				lines = append(lines, line)
			}
		}
	}
	if s.Mergeable == "CONFLICTING" && s.HeadOID != "" && !t.conflct[s.HeadOID] {
		t.conflct[s.HeadOID] = true
		if !first {
			lines = append(lines, "The PR has merge conflicts with its base branch: update the branch and push.")
		}
	}
	add := func(kind string, list []Remark, text func(Remark) string) {
		for _, r := range list {
			key := kind + ":" + r.ID
			if r.ID == "" || t.seen[key] {
				continue
			}
			t.seen[key] = true
			if first || (t.Self != "" && strings.EqualFold(r.Author, t.Self)) {
				continue
			}
			if l := text(r); l != "" {
				lines = append(lines, l)
			}
		}
	}
	add("review", s.Reviews, func(r Remark) string {
		body := oneLine(r.Body)
		if body == "" && r.State != "CHANGES_REQUESTED" {
			return ""
		}
		l := fmt.Sprintf("Review from @%s (%s)", r.Author, strings.ToLower(strings.ReplaceAll(r.State, "_", " ")))
		if body != "" {
			l += ": " + body
		}
		return l
	})
	add("comment", s.Comments, func(r Remark) string {
		return fmt.Sprintf("Comment from @%s: %s", r.Author, oneLine(r.Body))
	})
	add("inline", s.ReviewNote, func(r Remark) string {
		at := r.Path
		if r.Line > 0 {
			at = fmt.Sprintf("%s:%d", r.Path, r.Line)
		}
		return fmt.Sprintf("Review comment from @%s on %s: %s", r.Author, at, oneLine(r.Body))
	})
	return lines, false
}

// ciLine reports a finished CI run of the head commit: the failed checks,
// or green when all passed. ok is false while a check still runs or when
// there are none.
func ciLine(oid string, checks []Check) (string, bool) {
	if len(checks) == 0 {
		return "", false
	}
	var failed []string
	for _, c := range checks {
		concl := strings.ToUpper(c.Conclusion)
		if c.Status != "" && !strings.EqualFold(c.Status, "COMPLETED") {
			return "", false
		}
		switch concl {
		case "PENDING", "EXPECTED", "":
			return "", false
		case "SUCCESS", "NEUTRAL", "SKIPPED":
		default:
			failed = append(failed, c.Name)
		}
	}
	short := oid
	if len(short) > 7 {
		short = short[:7]
	}
	if len(failed) == 0 {
		return "CI is green on " + short + ": the push passed, nothing to fix.", true
	}
	sort.Strings(failed)
	return fmt.Sprintf("CI failed on %s: %s.", short, strings.Join(failed, ", ")), true
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 500 {
		s = string(r[:499]) + "…"
	}
	return s
}

// Runner runs gh.
type Runner func(ctx context.Context, args ...string) ([]byte, error)

// GH runs the gh CLI in dir.
func GH(dir string) Runner {
	return func(ctx context.Context, args ...string) ([]byte, error) {
		// Not killed when ctx ends: gh may be renewing its token (ghproc).
		cmd := exec.Command("gh", args...)
		cmd.Dir = dir
		out, stderr, err := ghproc.Output(ctx, cmd)
		if _, ok := err.(*exec.ExitError); ok && len(stderr) > 0 {
			err = fmt.Errorf("%s", strings.TrimSpace(string(stderr)))
		}
		return out, err
	}
}

// Poll reads the pull request's state with gh.
func Poll(ctx context.Context, gh Runner, repo string, number int) (State, error) {
	var s State
	out, err := gh(ctx, "pr", "view", fmt.Sprint(number), "-R", repo, "--json", "state,headRefOid,mergeable,statusCheckRollup,reviews,comments")
	if err != nil {
		return s, err
	}
	var v struct {
		State       string `json:"state"`
		HeadRefOid  string `json:"headRefOid"`
		Mergeable   string `json:"mergeable"`
		StatusCheck []struct {
			Name       string `json:"name"`
			Context    string `json:"context"`
			Status     string `json:"status"`
			Conclusion string `json:"conclusion"`
			State      string `json:"state"`
		} `json:"statusCheckRollup"`
		Reviews []struct {
			ID     string `json:"id"`
			Author struct {
				Login string `json:"login"`
			} `json:"author"`
			State string `json:"state"`
			Body  string `json:"body"`
		} `json:"reviews"`
		Comments []struct {
			ID     string `json:"id"`
			Author struct {
				Login string `json:"login"`
			} `json:"author"`
			Body string `json:"body"`
		} `json:"comments"`
	}
	if err := json.Unmarshal(out, &v); err != nil {
		return s, err
	}
	s.State, s.HeadOID, s.Mergeable = v.State, v.HeadRefOid, v.Mergeable
	for _, c := range v.StatusCheck {
		ck := Check{Name: c.Name, Status: c.Status, Conclusion: c.Conclusion}
		if c.Name == "" { // a commit status context
			ck = Check{Name: c.Context, Conclusion: c.State}
		}
		s.Checks = append(s.Checks, ck)
	}
	for _, r := range v.Reviews {
		s.Reviews = append(s.Reviews, Remark{ID: r.ID, Author: r.Author.Login, State: r.State, Body: r.Body})
	}
	for _, c := range v.Comments {
		s.Comments = append(s.Comments, Remark{ID: c.ID, Author: c.Author.Login, Body: c.Body})
	}
	if out, err := gh(ctx, "api", fmt.Sprintf("repos/%s/pulls/%d/comments?per_page=100", repo, number)); err == nil {
		var notes []struct {
			ID   int64 `json:"id"`
			User struct {
				Login string `json:"login"`
			} `json:"user"`
			Body string `json:"body"`
			Path string `json:"path"`
			Line int    `json:"line"`
		}
		if json.Unmarshal(out, &notes) == nil {
			for _, n := range notes {
				s.ReviewNote = append(s.ReviewNote, Remark{ID: fmt.Sprint(n.ID), Author: n.User.Login, Body: n.Body, Path: n.Path, Line: n.Line})
			}
		}
	}
	return s, nil
}

// Watch polls every interval and writes the events to w, one per line,
// until the PR is merged or closed or ctx ends. Five failed polls in a
// row are reported once.
func Watch(ctx context.Context, gh Runner, repo string, number int, interval time.Duration, w io.Writer) error {
	self := ""
	if out, err := gh(ctx, "api", "user", "--jq", ".login"); err == nil {
		self = strings.TrimSpace(string(out))
	}
	t := NewTracker(self)
	fails := 0
	for {
		s, err := Poll(ctx, gh, repo, number)
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case err != nil:
			fails++
			if fails == 5 {
				fmt.Fprintf(w, "gh couldn't read the PR: %s\n", oneLine(err.Error()))
			}
		default:
			fails = 0
			lines, done := t.Events(s)
			for _, l := range lines {
				fmt.Fprintln(w, l)
			}
			if done {
				return nil
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(interval):
		}
	}
}

// Main runs the watcher: `sxh-daemon autofix-watch --repo owner/repo
// --pr N [--interval 60s]` in the PR's checkout, until the PR is merged
// or closed or the process is stopped.
func Main(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet(Command, flag.ContinueOnError)
	fs.SetOutput(stderr)
	repo := fs.String("repo", "", "owner/repo")
	pr := fs.Int("pr", 0, "pull request number")
	interval := fs.Duration("interval", time.Minute, "poll interval")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *repo == "" || *pr <= 0 || *interval < 100*time.Millisecond {
		fmt.Fprintln(stderr, "usage: sxh-daemon autofix-watch --repo owner/repo --pr N [--interval 60s]")
		return 2
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT, syscall.SIGHUP)
	defer stop()
	dir, _ := os.Getwd()
	if err := Watch(ctx, GH(dir), *repo, *pr, *interval, stdout); err != nil && ctx.Err() == nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	return 0
}
