package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/cli/cmdline"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/workspace/wtlock"
	"github.com/sxh-io/sxh/pkg/client"
)

// Claude Code's background-session commands on sxh's sessions (agents
// --json, logs, stop|kill, rm, respawn; attach is in cmd/sxh). In
// Claude Code a background session is a process its daemon keeps; in sxh
// every session lives in sxh-daemon, so these commands work on any
// session: the id is the short id `sxh --bg` prints (the first 8 hex
// digits of the session id), a full id, or part of the session's name.

// MetaBackground is the session metadata key `sxh --bg` sets:
// BackgroundRunning, then BackgroundStopped after `sxh stop`.
const (
	MetaBackground    = "background"
	BackgroundRunning = "1"
	BackgroundStopped = "stopped"
)

// AgentSession is one entry of `sxh agents --json`, Claude Code's
// shape: `id` is the short id, `sessionId` the full one, `kind`
// "background" for a session `sxh --bg` started (attached or not) and
// for one no client is attached to, "interactive" otherwise, `state`
// "working" or "stopped", `status` "busy", "waiting" or "idle", and
// `waitingFor` what a waiting session waits for (jsonStatus).
type AgentSession struct {
	// PID and Status are left out for a session that failed before it
	// started, as Claude Code lists its failed job.
	PID int `json:"pid,omitempty"`
	// ID and State are those of a background job: the entry of an
	// interactive session has neither (Claude Code 2.1.358, live).
	ID        string `json:"id,omitempty"`
	Cwd       string `json:"cwd"`
	Kind      string `json:"kind"`
	StartedAt int64  `json:"startedAt"`
	SessionID string `json:"sessionId"`
	Name      string `json:"name"`
	Status    string `json:"status,omitempty"`
	State     string `json:"state,omitempty"`
	// WaitingFor is left out unless the status is "waiting", as Claude
	// Code leaves out an undefined waitingFor.
	WaitingFor string `json:"waitingFor,omitempty"`
}

// Claude Code 2.1.337's waitingFor values (its table `dxn`:
// "permission prompt", "sandbox request", "worker request", "goal
// proposal", "input needed", "dialog open").
const (
	waitingPermission = "permission prompt"
	waitingWorker     = "worker request"
	waitingInput      = "input needed"
	waitingDialog     = "dialog open"
	waitingSandbox    = "sandbox request"
	// sandboxNetworkTool is permissions.SandboxNetworkTool.
	sandboxNetworkTool = "SandboxNetworkAccess"
)

// jsonStatus maps an overview entry to the `status` and `waitingFor`
// of Claude Code's `claude agents --json`: "busy" while a turn runs or
// is queued, "waiting" while the session needs its user (a permission
// prompt of its own, one of a subagent: Claude Code's worker request,
// or a question, plan or other dialog), else "idle".
func jsonStatus(e client.OverviewEntry) (status, waitingFor string) {
	switch {
	case e.PendingApprovals > 0 && (strings.HasSuffix(e.Activity, ": "+sandboxNetworkTool) ||
		e.Activity == "approve "+sandboxNetworkTool || strings.HasPrefix(e.Activity, "approve "+sandboxNetworkTool+": ") ||
		e.Activity == "allow network" || strings.HasPrefix(e.Activity, "allow network: ")):
		// The sandbox proxy's question about a host.
		return "waiting", waitingSandbox
	case e.PendingApprovals > 0:
		return "waiting", waitingPermission
	case e.PendingInteractions > 0:
		return "waiting", waitingInput
	case e.ChildrenNeedInput > 0:
		return "waiting", waitingWorker
	case e.Status == "needs_input" && e.PendingCommand != "":
		// A command replied from an agents view waits for a client, as
		// Claude Code's session waits with the command's panel open.
		return "waiting", waitingDialog
	case e.Status == "needs_input" || e.NeedsInput:
		return "waiting", waitingInput
	case e.Status == "running" || e.Status == "queued" || e.Busy:
		return "busy", ""
	}
	return "idle", ""
}

// active reports a session the list shows without --all: one that runs,
// waits for input or has a client attached.
func activeEntry(e client.OverviewEntry) bool {
	switch e.Status {
	case "running", "queued", "needs_input":
		return true
	}
	return e.AttachedClients > 0
}

func entryName(e client.OverviewEntry) string {
	if e.Name != "" {
		return e.Name
	}
	return e.Intent
}

// listed are the overview entries the background commands work on:
// primary sessions and forks, without the holders of agent hubs and
// the sessions a /clear replaced (Claude Code keeps one job).
func listed(ctx context.Context, c *client.Client, archived bool) ([]client.OverviewEntry, error) {
	ov, err := c.SessionOverview(ctx, client.OverviewOptions{IncludeArchived: archived})
	if err != nil {
		return nil, err
	}
	var out []client.OverviewEntry
	for _, e := range ov.Sessions {
		if e.Kind == "subagent" || e.HubHolder || ((e.Cleared || e.Removed) && !archived) {
			continue
		}
		out = append(out, e)
	}
	return out, nil
}

// AgentsJSON prints `sxh agents --json`: the active sessions and the
// background ones as a JSON array (with all also the stopped background
// sessions), optionally only those started under cwd. Without a daemon
// the list is empty.
func AgentsJSON(w io.Writer, all bool, cwd string) int {
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	out := []AgentSession{}
	c, err := connect(ctx)
	if err == nil {
		defer c.Close()
		out, err = agentSessions(ctx, c, all, cwd)
		if err != nil {
			return report(os.Stderr, err)
		}
	}
	b, _ := json.MarshalIndent(out, "", "  ")
	fmt.Fprintln(w, string(b))
	return 0
}

func agentSessions(ctx context.Context, c *client.Client, all bool, cwd string) ([]AgentSession, error) {
	entries, err := listed(ctx, c, false)
	if err != nil {
		return nil, err
	}
	// The sessions `sxh --bg` started (metadata background "1", or
	// "stopped" after `sxh stop`) are listed until `sxh rm`, as Claude
	// Code's background sessions are; others while they are active.
	bgState := map[string]string{}
	if all, err := c.SessionList(ctx, client.SessionListOptions{}); err == nil {
		for _, s := range all {
			if v := s.Metadata[MetaBackground]; v != "" {
				bgState[s.ID] = v
			}
		}
	}
	pid := daemonProcess()
	if cwd != "" {
		if abs, err := filepath.Abs(cwd); err == nil {
			cwd = abs
		}
	}
	out := []AgentSession{}
	for _, e := range entries {
		if cwd != "" && e.WorkspacePath != cwd && !strings.HasPrefix(e.WorkspacePath, strings.TrimSuffix(cwd, "/")+"/") {
			continue
		}
		if s, ok := agentSessionOf(e, bgState[e.SessionID], all, pid); ok {
			out = append(out, s)
		}
	}
	return out, nil
}

// lostTurn reports a session whose turn sxh-daemon lost and did not
// resume (a crash loop, a turn of a kind that is not resumed): the
// overview reads "failed" for an INTERRUPTED turn only then (a turn the
// user interrupted leaves the earlier state, one cut by `sxh daemon
// stop` reads "stopped").
func lostTurn(e client.OverviewEntry) bool {
	return e.Status == "failed" && e.TurnStatus == "INTERRUPTED" && e.AttachedClients == 0
}

// agentSessionOf is the `sxh agents --json` entry of an overview entry
// (bg: its `background` metadata); ok is false when the list leaves it
// out.
func agentSessionOf(e client.OverviewEntry, bg string, all bool, pid int) (AgentSession, bool) {
	failed := e.StartError != "" || (lostTurn(e) && bg != "")
	switch {
	case failed:
		// Failed before it started (OWN-050), or its work was lost
		// with the process that ran it: Claude Code lists a failed job
		// with --all only (2.1.358, live: background sessions whose
		// processes were killed read `state: failed`, with no status
		// and no pid).
		if !all {
			return AgentSession{}, false
		}
	case activeEntry(e), bg == BackgroundRunning:
	case all && bg == BackgroundStopped:
	default:
		return AgentSession{}, false
	}
	s := AgentSession{
		PID: pid, ID: runtimedir.SessionShort(e.SessionID), Cwd: e.WorkspacePath, Kind: "background",
		StartedAt: e.CreatedAt.UnixMilli(), SessionID: e.SessionID, Name: entryName(e), State: "working",
	}
	s.Status, s.WaitingFor = jsonStatus(e)
	if e.Status == "stopped" || e.SessionStatus == "COMPLETED" || bg == BackgroundStopped {
		s.State = "stopped"
	}
	if failed {
		s.State, s.Status, s.WaitingFor, s.PID = "failed", "", "", 0
	}
	// A session a terminal started and still shows is no job: no
	// short id and no state. One started with --bg stays a
	// background session while a client is attached to it.
	if e.AttachedClients > 0 && bg == "" && e.StartError == "" {
		s.Kind, s.ID, s.State = "interactive", "", ""
	}
	return s, true
}

// daemonProcess is the pid of the daemon that runs the sessions (0 when
// unknown).
func daemonProcess() int {
	cfg, err := config.LoadRuntime("", nil)
	if err != nil {
		return 0
	}
	runtimedir.ForClient(cfg)
	pid, _ := daemonPID(config.PIDPath(cfg.Socket.Path))
	return pid
}

// noMatch is Claude Code's message for an id that names no session.
func noMatch(arg string, hint bool) error {
	if hint && nameHint {
		return plainf("No session matching '%s'. Run 'sxh agents' to list running sessions.\nA name must be the only argument. Put a name with spaces in quotes.", arg)
	}
	if hint {
		return plainf("No session matching '%s'. Run 'sxh agents' to list running sessions.", arg)
	}
	return plainf("No session matching '%s'", arg)
}

// MatchSession resolves the <id|name> argument of attach, logs, stop, rm
// and respawn: the short id, the full id or a prefix of it, the name,
// or part of the name. hint adds Claude Code's "Run 'sxh agents'"
// sentence to the error.
func MatchSession(ctx context.Context, c *client.Client, arg string, hint bool) (*client.OverviewEntry, error) {
	entries, err := listed(ctx, c, false)
	if err != nil {
		return nil, err
	}
	arg = strings.TrimSpace(arg)
	if arg == "" {
		return nil, noMatch(arg, hint)
	}
	lower := strings.ToLower(arg)
	tests := []func(e client.OverviewEntry) bool{
		func(e client.OverviewEntry) bool {
			return e.SessionID == arg || runtimedir.SessionShort(e.SessionID) == arg
		},
		func(e client.OverviewEntry) bool { return strings.HasPrefix(e.SessionID, arg) },
		func(e client.OverviewEntry) bool { return strings.EqualFold(entryName(e), arg) },
		func(e client.OverviewEntry) bool { return strings.Contains(strings.ToLower(entryName(e)), lower) },
	}
	for _, test := range tests {
		var hits []client.OverviewEntry
		for _, e := range entries {
			if test(e) {
				hits = append(hits, e)
			}
		}
		switch len(hits) {
		case 0:
			continue
		case 1:
			return &hits[0], nil
		}
		ids := make([]string, len(hits))
		for i, h := range hits {
			ids[i] = runtimedir.SessionShort(h.SessionID)
		}
		return nil, plainf("'%s' matches %d sessions (%s). Use the id.", arg, len(hits), strings.Join(ids, ", "))
	}
	return nil, noMatch(arg, hint)
}

// offlineNoMatch answers a background command when no daemon runs:
// then no session does either.
func offlineNoMatch(hint bool) func(p *cmdline.Parsed) error {
	return func(p *cmdline.Parsed) error {
		if len(p.Args) == 0 {
			return plain(strings.SplitN(p.Command.Text, "\n", 2)[0])
		}
		return noMatch(p.Args[0], hint)
	}
}

// IgnoreExtra makes the Run of a command of one operand that ignores
// more, with Claude Code's warning ("warning: extra arguments ignored:
// b"): attach, logs, stop, rm and respawn.
// With a name split over several arguments, attach and logs add a line
// to their "No session matching" error (nameHint).
func IgnoreExtra(run func(*cmdline.Parsed) int) func(*cmdline.Parsed) int {
	return func(p *cmdline.Parsed) int {
		if len(p.Args) > 1 {
			fmt.Fprintf(os.Stderr, "warning: extra arguments ignored: %s\n", strings.Join(p.Args[1:], " "))
			p.Args = p.Args[:1]
			nameHint = true
		}
		return run(p)
	}
}

// nameHint is set when a command got more than its one operand (one
// command runs per process).
var nameHint bool

// handUsage is the usage line a hand-written command prints, with exit
// status 1, when its argument is missing (as Claude Code does).
func handUsage(c *cmdline.Command) error {
	return plain(strings.SplitN(c.Text, "\n", 2)[0])
}

func logsCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "logs", Args: []cmdline.Arg{{Name: "<id|name>"}}, AnyArgs: true,
		Summary: "Print a background session's recent terminal output",
		Text:    "Usage: sxh logs <id|name>\n\n  Print the background session's recent terminal output. Part of the session name works in place of the id. Put a name with spaces in quotes.\n",
		Run:     IgnoreExtra(viaDaemon(logsCmd, offlineNoMatch(true))),
	}
}

// logsLines is how much of a session `sxh logs` prints: about what a
// terminal's scrollback of the session would show.
const logsLines = 200

func logsCmd(ctx context.Context, c *client.Client, w io.Writer, p *cmdline.Parsed) error {
	if len(p.Args) != 1 {
		return handUsage(p.Command)
	}
	e, err := MatchSession(ctx, c, p.Args[0], true)
	if err != nil {
		return err
	}
	if e.StartError != "" {
		// Nothing ran: Claude Code has no process to read the logs of.
		return plainf("Couldn't read logs for %s — session not found — it may have already ended", p.Args[0])
	}
	text, err := c.SessionExport(ctx, e.SessionID, client.ExportOptions{Format: "text"})
	if err != nil {
		return err
	}
	lines := strings.Split(strings.TrimRight(text, "\n"), "\n")
	if len(lines) > logsLines {
		lines = lines[len(lines)-logsLines:]
	}
	if e.Shell != nil && e.Shell.LastLine != "" && e.ShellJob {
		lines = append(lines, e.Shell.LastLine)
	}
	fmt.Fprintln(w, strings.Join(lines, "\n"))
	return nil
}

func stopCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "stop", Aliases: []string{"kill"}, Args: []cmdline.Arg{{Name: "<id>"}}, AnyArgs: true,
		Summary: "Stop a background session. Its conversation is kept: `sxh attach <id>` opens it again, `sxh --resume` works once it is stopped",
		Text:    "Usage: sxh stop <id>\n\n  Stop a background session. Its conversation is kept; resume it later with `sxh attach <id>`.\n",
		Run:     IgnoreExtra(viaDaemon(stopCmd, offlineNoMatch(true))),
	}
}

// stopCmd stops what a session is running: its active and queued turns
// and its shell job. The session and its conversation stay.
func stopCmd(ctx context.Context, c *client.Client, w io.Writer, p *cmdline.Parsed) error {
	if len(p.Args) != 1 {
		return handUsage(p.Command)
	}
	e, err := MatchSession(ctx, c, p.Args[0], true)
	if err != nil {
		return err
	}
	if _, err := c.SessionAttach(ctx, e.SessionID, "controller"); err != nil {
		return err
	}
	if e.TurnID != "" && (e.Status == "running" || e.Status == "needs_input" || e.Status == "queued") {
		// stop: the session reads stopped afterwards (Claude Code's
		// `claude stop`; feature overview_working, ignored before).
		if err := c.Do(ctx, "turn.cancel", map[string]any{"session_id": e.SessionID, "turn_id": e.TurnID, "stop": true}, nil); err != nil {
			return err
		}
	}
	// Turns still queued behind the one cancelled.
	var snap struct {
		QueuedTurns []struct {
			ID string `json:"id"`
		} `json:"queued_turns"`
	}
	if err := c.Do(ctx, "session.snapshot", map[string]any{"session_id": e.SessionID}, &snap); err == nil {
		for _, t := range snap.QueuedTurns {
			_, _ = c.TurnCancel(ctx, e.SessionID, t.ID)
		}
	}
	if e.Shell != nil && e.Shell.State == "running" {
		if _, err := c.SessionShellCancel(ctx, e.SessionID, e.Shell.ShellID, ""); err != nil {
			return err
		}
	}
	var sess struct {
		Metadata map[string]string `json:"metadata"`
	}
	if err := c.Do(ctx, "session.get", map[string]any{"session_id": e.SessionID}, &sess); err == nil && sess.Metadata[MetaBackground] == BackgroundRunning {
		_ = c.Do(ctx, "session.update", map[string]any{"session_id": e.SessionID, "metadata": map[string]string{MetaBackground: BackgroundStopped}}, nil)
	}
	fmt.Fprintf(w, "stopped %s\n", runtimedir.SessionShort(e.SessionID))
	return nil
}

func rmCommand() *cmdline.Command {
	return &cmdline.Command{
		// Raw, as Claude Code parses rm's options itself: its usage term
		// is `rm <id>`, without [options].
		Name: "rm", Args: []cmdline.Arg{{Name: "<id>"}}, Raw: true,
		Summary: "If it's safe, remove a background session from the list and delete its worktree. Its conversation is kept: `sxh --resume` lists it. Works on sessions that have already exited",
		Text: "Usage: sxh rm <id> [--discard-unpushed <commit>@<worktree-id>] [--force-remove-worktree <worktree-id>]\n\n" +
			"  If it's safe, remove a background session from the list and delete its worktree. Its conversation is kept: `sxh --resume` lists it. Unlike `stop`, works on already-exited sessions.\n" +
			"  --discard-unpushed <commit>@<worktree-id>  also discard the worktree's unpushed commits (and any uncommitted changes) while it is still the same worktree at that commit — pass the value a previous 'sxh rm <id>' reported\n" +
			"  --force-remove-worktree <worktree-id>      delete the worktree directory even though git couldn't remove it (its repository must list it as a worktree; no uncommitted changes to tracked files; the branch is kept) — pass the value a previous 'sxh rm <id>' reported\n",
		Run: rmRun,
	}
}

// rmOptions are rm's own options.
var rmOptions = []*cmdline.Option{
	{Flags: "--discard-unpushed <commit>@<worktree-id>"},
	{Flags: "--force-remove-worktree <worktree-id>"},
}

// rmRun parses rm's arguments (Claude Code's hand-written parser: the
// help text, the two options, one id).
func rmRun(raw *cmdline.Parsed) int {
	for _, a := range raw.Args {
		if a == "--" {
			break
		}
		if a == "-h" || a == "--help" {
			fmt.Print(raw.Command.Text)
			return 0
		}
	}
	c := &cmdline.Command{Name: "rm", Args: []cmdline.Arg{{Name: "<id>"}}, AnyArgs: true, Options: rmOptions, Text: raw.Command.Text}
	p, err := c.Parse(raw.Args)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return IgnoreExtra(viaDaemon(rmCmd, offlineNoMatch(false)))(p)
}

// rmCmd archives the session (it leaves every list; its conversation
// stays and `sxh --resume <id>` opens it) and removes its git worktree
// when nothing in it would be lost.
func rmCmd(ctx context.Context, c *client.Client, w io.Writer, p *cmdline.Parsed) error {
	if len(p.Args) != 1 {
		return handUsage(p.Command)
	}
	e, err := MatchSession(ctx, c, p.Args[0], false)
	if err != nil {
		return err
	}
	short := runtimedir.SessionShort(e.SessionID)
	switch e.Status {
	case "running", "queued", "needs_input":
		return plainf("%s is still running. Stop it first: sxh stop %s", short, short)
	}
	var sess struct {
		Metadata map[string]string `json:"metadata"`
	}
	if err := c.Do(ctx, "session.get", map[string]any{"session_id": e.SessionID}, &sess); err != nil {
		return err
	}
	kept := ""
	if path := sess.Metadata["worktree_path"]; path != "" && worktreeInUse(ctx, c, path, e.SessionID) {
		// Claude Code 2.1.346: deleting a background session never
		// deletes a worktree that another session uses.
		kept = path
	} else if path != "" {
		if err := removeWorktree(sess.Metadata["worktree_repo"], path, short, p.String("discard-unpushed"), p.String("force-remove-worktree")); err != nil {
			return err
		}
	}
	if _, err := c.SessionAttach(ctx, e.SessionID, "admin"); err != nil {
		return err
	}
	if _, err := c.SessionArchive(ctx, e.SessionID, ""); err != nil {
		return err
	}
	fmt.Fprintf(w, "removed %s\n", short)
	if kept != "" {
		fmt.Fprintf(w, "The worktree %s stays: another session uses it.\n", kept)
	}
	return nil
}

// worktreeInUse reports whether a session other than own works in the
// worktree at path: it was started in it, or its working directory lies
// in it. When the sessions cannot be listed the worktree counts as used.
func worktreeInUse(ctx context.Context, c *client.Client, path, own string) bool {
	list, err := c.SessionList(ctx, client.SessionListOptions{Limit: 500})
	if err != nil {
		return true
	}
	path = filepath.Clean(path)
	for _, s := range list {
		if s.ID == own || s.Status == "ARCHIVED" {
			continue // a removed session uses nothing
		}
		if wp := s.Metadata["worktree_path"]; wp != "" && filepath.Clean(wp) == path {
			return true
		}
		if s.WorkspacePath == "" {
			continue
		}
		if ws := filepath.Clean(s.WorkspacePath); ws == path || strings.HasPrefix(ws, path+string(filepath.Separator)) {
			return true
		}
	}
	return false
}

// removeWorktree deletes a session's git worktree when that loses
// nothing: no uncommitted change and no commit that is on no remote.
// Otherwise it reports the value to pass to --discard-unpushed (or
// --force-remove-worktree when git itself refuses), as Claude Code does.
func removeWorktree(repo, path, short, discard, force string) error {
	if _, err := os.Stat(path); err != nil {
		return nil // already gone
	}
	git := func(dir string, args ...string) (string, error) {
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}
	head, err := git(path, "rev-parse", "--short", "HEAD")
	if err != nil {
		return nil // not a git worktree any more: nothing to remove
	}
	dirty, _ := git(path, "status", "--porcelain")
	unpushed, _ := git(path, "rev-list", "--count", "HEAD", "--not", "--remotes")
	token := head + "@" + short
	if (dirty != "" || (unpushed != "" && unpushed != "0")) && discard != token {
		what := "uncommitted changes"
		if unpushed != "" && unpushed != "0" {
			what = unpushed + " unpushed commit(s)"
			if dirty != "" {
				what += " and uncommitted changes"
			}
		}
		return plainf("%s: its worktree %s has %s. To discard them: sxh rm %s --discard-unpushed %s", short, path, what, short, token)
	}
	if repo == "" {
		repo = path
	}
	// The lock of the session that worked here is released (git refuses
	// a locked worktree, also with --force); a lock sxh did not make
	// stays, and nothing is deleted.
	if err := wtlock.Release(context.Background(), repo, path); err != nil {
		return plainf("%s: %v", short, err)
	}
	args := []string{"worktree", "remove"}
	if discard == token || force == short {
		args = append(args, "--force")
	}
	if out, err := git(repo, append(args, path)...); err != nil {
		if force == short {
			if rerr := os.RemoveAll(path); rerr != nil {
				return rerr
			}
			_, _ = git(repo, "worktree", "prune")
			return nil
		}
		return plainf("%s: git could not remove the worktree %s: %s\nTo delete the directory anyway: sxh rm %s --force-remove-worktree %s", short, path, firstLine(out), short, short)
	}
	return nil
}

func respawnCommand() *cmdline.Command {
	return &cmdline.Command{
		Name: "respawn", Args: []cmdline.Arg{{Name: "[id]"}}, AnyArgs: true,
		Options: []*cmdline.Option{{Flags: "--all", Hidden: true}},
		Summary: "Restart a background session, or all of them with --all, so it runs the current sxh version",
		Text:    "Usage: sxh respawn <id>|--all\n\n  Restart a background session (or all of them) so it picks up the current sxh-daemon binary. Sessions run inside sxh-daemon, so either form restarts the daemon in place: running turns are suspended and resumed, sockets stay open.\n",
		Run:     respawnRun,
	}
}

// respawnRun restarts sxh-daemon in place (runtime.restart): that is how
// sxh's sessions pick up a new binary. With an id the session must
// exist.
func respawnRun(p *cmdline.Parsed) int {
	switch {
	case p.Has("all") && len(p.Args) > 0:
		fmt.Fprintf(os.Stderr, "warning: extra arguments ignored: %s\n", strings.Join(p.Args, " "))
		p.Args = nil
	case len(p.Args) > 1:
		fmt.Fprintf(os.Stderr, "warning: extra arguments ignored: %s\n", strings.Join(p.Args[1:], " "))
		p.Args = p.Args[:1]
	}
	if (len(p.Args) != 1) == !p.Has("all") {
		fmt.Fprintln(os.Stderr, "usage: sxh respawn <id>|--all")
		return 1
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cfg, err := config.LoadRuntime("", nil)
	if err != nil {
		return report(os.Stderr, fmt.Errorf("config: %w", err))
	}
	runtimedir.ForClient(cfg)
	if !p.Has("all") {
		c, err := connect(ctx)
		if err != nil {
			return report(os.Stderr, noMatch(p.Args[0], false))
		}
		_, err = MatchSession(ctx, c, p.Args[0], false)
		_ = c.Close()
		if err != nil {
			return report(os.Stderr, err)
		}
	}
	oldPID, newPID, err := restartDaemon(ctx, cfg, 30*time.Second)
	if err != nil {
		return report(os.Stderr, err)
	}
	what := "all sessions"
	if !p.Has("all") {
		what = p.Args[0]
	}
	fmt.Printf("respawned %s (sxh-daemon pid %d -> %d)\n", what, oldPID, newPID)
	return 0
}

// ResolveSession resolves the <id|name> of `sxh attach` to a session
// id (see MatchSession). Without a daemon no session matches.
func ResolveSession(ctx context.Context, arg string) (string, error) {
	sid, _, err := ResolveSessionStart(ctx, arg)
	return sid, err
}

// ResolveSessionStart is ResolveSession that also returns the detail
// of a background session that failed before it started (OWN-050; ""
// otherwise): `sxh attach` refuses it as Claude Code does.
func ResolveSessionStart(ctx context.Context, arg string) (sid, startError string, err error) {
	c, err := connect(ctx)
	if err != nil {
		return "", "", noMatch(arg, true)
	}
	defer c.Close()
	e, err := MatchSession(ctx, c, arg, true)
	if err != nil {
		return "", "", err
	}
	return e.SessionID, e.StartError, nil
}

// StartFailedText is Claude Code's refusal to attach to a background
// session that failed before it started.
func StartFailedText(short, detail string) string {
	return "Session " + short + " can't start — " + detail
}
