package application

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/settings"
	"github.com/sxh-io/sxh/internal/tools"
)

// Bash edit diff (setting bashEditDiffEnabled, Claude Code 2.1.337):
// around a foreground shell command (the Bash tool)
// in a git repository the daemon snapshots the working tree (a tree
// object written through a temporary index, so ignored files are left
// out and the repository's index is not touched) before and after the
// command and records the difference in the tool result's data as
// "bashEditDiff": for clients to render and for PostToolUse Bash hooks
// (tool_response). It is not shown to the model.
//
// Three more answers, as Claude Code's Bash tool gives them (2.1.337
// @88642526, with hostDrawsBashEditDiff off as in the terminal):
//
//   - skipped: the whole command is one plain git command that moves the
//     working tree (editDiffPlainGit); no snapshot is taken and the
//     result says {"files":[],"moreFiles":0,"skipped":true}. A command
//     that failed says nothing.
//   - shared: another diffed foreground command ran in the same
//     repository while this one did (editDiffEnter); a change made by
//     either may show under either, so both results carry
//     "shared":true, also when this one saw no change.
//   - unavailable: a snapshot or the diff failed.
//
// A command moved to the background, and one that was interrupted, get
// no bashEditDiff.
//
// Enablement, as Claude Code's: the environment variable
// CLAUDE_CODE_BASH_EDIT_DIFF wins; a false from a trusted source (user,
// flag, profile, managed settings) or from the merged settings turns it
// off; a true from a trusted source turns it on; otherwise it is on in
// the auto and bypassPermissions modes only. A true from project or
// local settings alone does not turn it on.

// BashEditDiffKey is the tool result data key.
const BashEditDiffKey = "bashEditDiff"

// Limits, as Claude Code's: at most 200 changed files listed, diffs of at
// most 5 files shown, within 400 lines and 64000 characters; repositories
// tracking more than 300000 files are not diffed.
const (
	editDiffMaxChanged = 200
	editDiffMaxShown   = 5
	editDiffMaxLines   = 400
	editDiffMaxChars   = 64000
	editDiffMaxTracked = 300000
	editDiffTimeout    = 20 * time.Second
)

// EditDiffHunk is one hunk of a file diff.
type EditDiffHunk struct {
	OldStart int      `json:"oldStart"`
	OldLines int      `json:"oldLines"`
	NewStart int      `json:"newStart"`
	NewLines int      `json:"newLines"`
	Lines    []string `json:"lines"`
}

// EditDiffFile is one shown file.
type EditDiffFile struct {
	FilePath string         `json:"filePath"`
	Hunks    []EditDiffHunk `json:"hunks"`
	Created  bool           `json:"created,omitempty"`
	Deleted  bool           `json:"deleted,omitempty"`
}

// EditDiffLines counts a changed file's lines (nil: not counted, as for a
// binary file).
type EditDiffLines struct {
	Added   int `json:"added"`
	Removed int `json:"removed"`
}

// EditDiff is the bashEditDiff of a result.
type EditDiff struct {
	Files        []EditDiffFile   `json:"files"`
	MoreFiles    int              `json:"moreFiles"`
	ChangedFiles []string         `json:"changedFiles,omitempty"`
	ChangedLines []*EditDiffLines `json:"changedLines,omitempty"`
	CreatedFiles []string         `json:"createdFiles,omitempty"`
	DeletedFiles []string         `json:"deletedFiles,omitempty"`
	Unavailable  bool             `json:"unavailable,omitempty"`
	// Shared: another diffed command ran in the repository at the same
	// time.
	Shared bool `json:"shared,omitempty"`
	// Skipped: the command is a plain git command that moves the
	// working tree; no diff was taken.
	Skipped bool `json:"skipped,omitempty"`
}

type editDiffSnap struct {
	top, tree string
	at        time.Time
	// skipped: no snapshot was taken (editDiffPlainGit).
	skipped bool
	// run is the call's entry among the repository's running commands.
	run *editDiffRun
}

// editDiffTreeMoving are the git subcommands that move the working tree
// (Claude Code's Oyn).
const editDiffTreeMoving = "checkout|switch|stash|pull|merge|rebase|reset|restore|clean|cherry-pick|revert"

// editDiffPlainGit matches a command that is nothing but one such git
// command with up to 16 plain arguments (Claude Code's sOr): its diff
// is skipped.
var editDiffPlainGit = regexp.MustCompile(`^[ \t]*(?:sudo[ \t]+)?git[ \t]+(?:` + editDiffTreeMoving + `)(?:[ \t]+[A-Za-z0-9._/@~^][A-Za-z0-9._/@~^-]*){0,16}\s*$`)

// editDiffRun is one running diffed command; shared is set when another
// ran in the same repository at the same time.
type editDiffRun struct{ shared bool }

// editDiffRuns are the running diffed commands by repository root
// (Claude Code's nDe and Vyn).
var editDiffRuns = struct {
	sync.Mutex
	byRepo map[string]map[*editDiffRun]struct{}
}{byRepo: map[string]map[*editDiffRun]struct{}{}}

// editDiffEnter records a command that starts in the repository at top.
// When another is running there, all of them are marked shared.
func editDiffEnter(top string) *editDiffRun {
	editDiffRuns.Lock()
	defer editDiffRuns.Unlock()
	set := editDiffRuns.byRepo[top]
	if set == nil {
		set = map[*editDiffRun]struct{}{}
		editDiffRuns.byRepo[top] = set
	}
	run := &editDiffRun{}
	set[run] = struct{}{}
	if len(set) > 1 {
		for r := range set {
			r.shared = true
		}
	}
	return run
}

// editDiffLeave removes a command that ended and reports whether it
// shared the repository.
func editDiffLeave(top string, run *editDiffRun) bool {
	if run == nil {
		return false
	}
	editDiffRuns.Lock()
	defer editDiffRuns.Unlock()
	if set := editDiffRuns.byRepo[top]; set != nil {
		delete(set, run)
		if len(set) == 0 {
			delete(editDiffRuns.byRepo, top)
		}
	}
	return run.shared
}

// editDiffs holds the before-snapshots of running calls by call id.
var editDiffs sync.Map

// bashEditDiffEnabled reports whether the session's shell commands are
// diffed.
func (s *Services) bashEditDiffEnabled(ctx context.Context, sessionID, workspacePath string) bool {
	if v, ok := envx.Lookup("CLAUDE_CODE_BASH_EDIT_DIFF"); ok {
		switch strings.ToLower(strings.TrimSpace(v)) {
		case "1", "true", "yes", "on":
			return true
		case "0", "false", "no", "off":
			return false
		}
	}
	snap := s.sessionSettings(ctx, sessionID, workspacePath)
	var trusted *bool
	if e := snap.Entry("bashEditDiffEnabled"); e != nil && e.Set {
		for _, sc := range []settings.Scope{settings.ScopeManaged, settings.ScopeFlag, settings.ScopeProfile, settings.ScopeUser} {
			if b, ok := e.ByScope[sc].(bool); ok {
				trusted = &b
				break
			}
		}
	}
	if merged, set := snap.Bool("bashEditDiffEnabled"); (trusted != nil && !*trusted) || (set && !merged) {
		return false
	}
	if trusted != nil && *trusted {
		return true
	}
	mode, _, err := s.PermissionMode(ctx, sessionID)
	return err == nil && (mode == permissions.ModeAuto || mode == permissions.ModeBypass)
}

// shellForeground returns the command of a foreground Bash call.
func shellForeground(c *agent.ToolCallInfo) (command string, ok bool) {
	if c == nil || c.Name != "Bash" {
		return "", false
	}
	var in struct {
		Command         string `json:"command"`
		RunInBackground bool   `json:"run_in_background"`
	}
	_ = json.Unmarshal(c.Input, &in)
	return in.Command, !in.RunInBackground
}

// editDiffBefore is a BeforeToolCall hook: it snapshots the working tree.
func (s *Services) editDiffBefore(ctx context.Context, c *agent.ToolCallInfo) (*tools.Result, error) {
	command, ok := shellForeground(c)
	if !ok || c.WorkspacePath == "" || !s.bashEditDiffEnabled(ctx, c.SessionID, c.WorkspacePath) {
		return nil, nil
	}
	dir := c.WorkspacePath
	if sess, err := s.SessionGet(ctx, c.SessionID); err == nil {
		dir = SessionCwd(sess)
	}
	editDiffStart(ctx, c.CallID, dir, command)
	return nil, nil
}

// editDiffStart records the state of the repository of dir before the
// command of a call runs.
func editDiffStart(ctx context.Context, callID, dir, command string) {
	now := time.Now()
	editDiffs.Range(func(k, v any) bool { // calls that never finished
		if snap := v.(editDiffSnap); now.Sub(snap.at) > time.Hour {
			editDiffs.Delete(k)
			editDiffLeave(snap.top, snap.run)
		}
		return true
	})
	top, err := gitOut(ctx, dir, nil, "rev-parse", "--show-toplevel")
	if err != nil {
		return // not a repository: nothing to diff
	}
	snap := editDiffSnap{top: top, at: now, skipped: editDiffPlainGit.MatchString(command)}
	if !snap.skipped && !tooManyTracked(ctx, top) {
		snap.tree, _ = worktreeTree(ctx, top)
	}
	snap.run = editDiffEnter(top)
	editDiffs.Store(callID, snap)
}

// editDiffAfter is an AfterToolCall hook: it records the diff.
func (s *Services) editDiffAfter(ctx context.Context, c *agent.ToolCallInfo, res *tools.Result) {
	if c == nil {
		return
	}
	editDiffFinish(ctx, c.CallID, res)
}

// editDiffFinish puts the bashEditDiff of a finished call in its result.
func editDiffFinish(ctx context.Context, callID string, res *tools.Result) {
	v, ok := editDiffs.LoadAndDelete(callID)
	if !ok {
		return
	}
	snap := v.(editDiffSnap)
	shared := editDiffLeave(snap.top, snap.run)
	if res == nil || ctx.Err() != nil {
		return // interrupted
	}
	if b, _ := res.Data["backgrounded"].(bool); b {
		return // the command still runs
	}
	set := func(d EditDiff) {
		if d.Files == nil {
			d.Files = []EditDiffFile{}
		}
		if res.Data == nil {
			res.Data = map[string]any{}
		}
		res.Data[BashEditDiffKey] = d
	}
	if snap.skipped {
		if !res.IsError {
			set(EditDiff{Skipped: true})
		}
		return
	}
	after := ""
	if snap.tree != "" {
		after, _ = worktreeTree(ctx, snap.top)
	}
	if ctx.Err() != nil {
		return
	}
	var d EditDiff
	switch {
	case snap.tree == "" || after == "":
		d = EditDiff{Unavailable: true}
	case snap.tree != after:
		var err error
		if d, err = treeDiff(ctx, snap.top, snap.tree, after); err != nil {
			d = EditDiff{Unavailable: true}
		}
	}
	if len(d.ChangedFiles) == 0 && !d.Unavailable && !shared {
		return // nothing changed
	}
	d.Shared = shared
	set(d)
}

func gitOut(ctx context.Context, dir string, env []string, args ...string) (string, error) {
	tctx, cancel := context.WithTimeout(ctx, editDiffTimeout)
	defer cancel()
	cmd := exec.CommandContext(tctx, "git", append([]string{"-c", "core.quotepath=off"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(gitBaseEnv(), env...)
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("git %s: %w", strings.Join(args, " "), err)
	}
	return strings.TrimRight(string(out), "\n"), nil
}

func gitBaseEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "GIT_") {
			out = append(out, kv)
		}
	}
	return append(out, "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
}

// tooManyTracked reports whether the repository's index lists more
// files than a diff is taken for.
func tooManyTracked(ctx context.Context, top string) bool {
	p, err := gitOut(ctx, top, nil, "rev-parse", "--path-format=absolute", "--git-path", "index")
	if err != nil {
		return false
	}
	f, err := os.Open(p)
	if err != nil {
		return false
	}
	defer f.Close()
	var hdr [12]byte
	if _, err := io.ReadFull(f, hdr[:]); err != nil {
		return false
	}
	n := int(hdr[8])<<24 | int(hdr[9])<<16 | int(hdr[10])<<8 | int(hdr[11])
	return n > editDiffMaxTracked
}

// worktreeTree writes the working tree (tracked and untracked files,
// ignored ones left out) as a tree object through a temporary index.
func worktreeTree(ctx context.Context, top string) (string, error) {
	tmp, err := os.CreateTemp("", "sxh-editdiff-*.index")
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(name)
	if p, err := gitOut(ctx, top, nil, "rev-parse", "--path-format=absolute", "--git-path", "index"); err == nil {
		if data, err := os.ReadFile(p); err == nil {
			_ = os.WriteFile(name, data, 0o600)
		} else {
			_ = os.Remove(name)
		}
	}
	env := []string{"GIT_INDEX_FILE=" + name}
	if _, err := gitOut(ctx, top, env, "add", "-A", "--ignore-errors", "--", "."); err != nil {
		return "", err
	}
	return gitOut(ctx, top, env, "write-tree")
}

// treeDiff compares two tree objects of the repository at top.
func treeDiff(ctx context.Context, top, a, b string) (EditDiff, error) {
	d := EditDiff{Files: []EditDiffFile{}}
	status, err := gitOut(ctx, top, nil, "diff-tree", "-r", "--no-renames", "--name-status", "-z", a, b)
	if err != nil {
		return d, err
	}
	numstat, err := gitOut(ctx, top, nil, "diff-tree", "-r", "--no-renames", "--numstat", "-z", a, b)
	if err != nil {
		return d, err
	}
	counts := map[string]*EditDiffLines{}
	for _, rec := range strings.Split(numstat, "\x00") {
		f := strings.SplitN(rec, "\t", 3)
		if len(f) != 3 {
			continue
		}
		add, e1 := strconv.Atoi(f[0])
		del, e2 := strconv.Atoi(f[1])
		if e1 == nil && e2 == nil {
			counts[f[2]] = &EditDiffLines{Added: add, Removed: del}
		}
	}
	fields := strings.Split(status, "\x00")
	type change struct {
		path, kind string
	}
	var changes []change
	for i := 0; i+1 < len(fields); i += 2 {
		changes = append(changes, change{kind: fields[i], path: fields[i+1]})
	}
	total := len(changes)
	shownLines, shownChars := 0, 0
	for i, ch := range changes {
		abs := filepath.Join(top, filepath.FromSlash(ch.path))
		if i < editDiffMaxChanged {
			d.ChangedFiles = append(d.ChangedFiles, abs)
			d.ChangedLines = append(d.ChangedLines, counts[ch.path])
			switch ch.kind {
			case "A":
				d.CreatedFiles = append(d.CreatedFiles, abs)
			case "D":
				d.DeletedFiles = append(d.DeletedFiles, abs)
			}
		}
		if len(d.Files) >= editDiffMaxShown || counts[ch.path] == nil {
			continue
		}
		patch, err := gitOut(ctx, top, nil, "diff-tree", "-p", "-U3", "--no-renames", a, b, "--", ch.path)
		if err != nil {
			continue
		}
		hunks := parseHunks(patch)
		n, c := 0, 0
		for _, h := range hunks {
			n += len(h.Lines)
			for _, l := range h.Lines {
				c += len(l)
			}
		}
		if shownLines+n > editDiffMaxLines || shownChars+c > editDiffMaxChars {
			continue
		}
		shownLines, shownChars = shownLines+n, shownChars+c
		d.Files = append(d.Files, EditDiffFile{FilePath: abs, Hunks: hunks, Created: ch.kind == "A", Deleted: ch.kind == "D"})
	}
	d.MoreFiles = total - len(d.Files)
	return d, nil
}

// parseHunks reads the hunks of a unified diff.
func parseHunks(patch string) []EditDiffHunk {
	var out []EditDiffHunk
	sc := bufio.NewScanner(strings.NewReader(patch))
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	var cur *EditDiffHunk
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "@@ ") {
			var h EditDiffHunk
			h.OldLines, h.NewLines = 1, 1
			spec := strings.TrimPrefix(line, "@@ ")
			if i := strings.Index(spec, " @@"); i >= 0 {
				spec = spec[:i]
			}
			for _, part := range strings.Fields(spec) {
				start, count, hasCount := strings.Cut(part[1:], ",")
				st, _ := strconv.Atoi(start)
				cnt := 1
				if hasCount {
					cnt, _ = strconv.Atoi(count)
				}
				if part[0] == '-' {
					h.OldStart, h.OldLines = st, cnt
				} else {
					h.NewStart, h.NewLines = st, cnt
				}
			}
			h.Lines = []string{}
			out = append(out, h)
			cur = &out[len(out)-1]
			continue
		}
		if cur != nil && line != "" && strings.ContainsRune(" +-\\", rune(line[0])) {
			cur.Lines = append(cur.Lines, line)
		}
	}
	return out
}
