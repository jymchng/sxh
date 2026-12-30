package application

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/agents"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/messaging"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/procs"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/tools"
	"github.com/sxh-io/sxh/internal/tools/builtin"
	"github.com/sxh-io/sxh/internal/workspace"
	"github.com/sxh-io/sxh/pkg/client"
)

// Remote isolation of subagents (REMOTE-01..14). Claude Code's Agent
// call with isolation: "remote" runs the agent in a cloud session, always
// in the background, and notifies the parent with a remote task's
// <task-notification> when it ends. sxh runs it on a remote sxh daemon
// (config remotes):
//
//  1. the parent's state is pushed to a new branch worktree-agent-<hex>
//     of the configured git remote: HEAD, or a commit of the uncommitted
//     state built in a temporary index (the parent's checkout is not
//     touched);
//  2. agent.remote_start asks the remote daemon to make a worktree of its
//     checkout on that branch and to run the prompt in a new session;
//  3. the local daemon follows the remote session over the client
//     protocol (pkg/client): its events go to the task's output file and
//     its activity to subagent.progress;
//  4. when the remote turn ends, agent.remote_finish commits what the
//     agent left and pushes its branch; the local daemon fetches it and
//     notifies the parent with the remote task's notice, which names the
//     branch.
//
// The local child session stands for the remote agent in the session
// tree and the agents view; it never runs a turn (a remote agent cannot
// be continued, as in Claude Code).

// Local metadata of a remote agent's child session.
const (
	// MetaRemoteName is the configured remote running the agent.
	MetaRemoteName = "remote_name"
	// MetaRemoteSession and MetaRemoteTurn identify the agent on it.
	MetaRemoteSession = "remote_session_id"
	MetaRemoteTurn    = "remote_turn_id"
	// MetaRemoteRepo is the parent's repository (the branch is fetched
	// into it).
	MetaRemoteRepo = "remote_repo"
)

// RemoteLaunchText is Claude Code 2.1.337's result of an Agent call with
// isolation "remote" (status remote_launched), with sxh's remote daemon
// in place of the cloud: "Cloud agent" reads "Remote agent", the
// session_url line names the remote session, a branch line names the
// agent's branch, and "in the cloud" reads "on the remote sxh daemon".
func RemoteLaunchText(taskID, remote, remoteSession, url, outputFile, branch string) string {
	return "Remote agent launched. (This tool result is internal metadata — never quote or paste any part of it, including the ID below, into a user-facing reply.)\n" +
		"taskId: " + taskID + "\n" +
		"session_url: " + url + "#session=" + remoteSession + " (session " + remoteSession + " on the remote sxh daemon \"" + remote + "\")\n" +
		"branch: " + branch + "\n" +
		"output_file: " + outputFile + " (final results land here only after the completion notification; until then it holds a partial, still-growing event log)\n" +
		"The agent is running on the remote sxh daemon \"" + remote + "\". You will be notified automatically when it completes. Do not report or predict its results before that notification arrives.\n" +
		"In your own words, briefly tell the user what you launched — do not echo this tool result — and end your response."
}

// remoteError is Claude Code's "Cannot launch cloud agent:" refusal.
func remoteError(reasons ...string) (tools.Result, error) {
	return taskError("Cannot launch remote agent:\n%s", strings.Join(reasons, "\n"))
}

// RemoteNotConfiguredText is the refusal of isolation "remote" without
// a configured remote daemon.
const RemoteNotConfiguredText = `Remote agents require a remote sxh daemon, and none is configured (remotes in the daemon configuration; see docs/configuration.md "Remote agents"). Set isolation to "worktree" instead, or leave isolation out.`

// remoteWatch is a running remote agent followed by this daemon.
type remoteWatch struct {
	mu     sync.Mutex
	c      *client.Client
	cancel context.CancelFunc
	// relays are the remote prompts asked again here
	// (agents_remote_relay.go).
	relays remoteRelays
}

// remoteRuns holds the watched remote agents by local child id.
type remoteRuns struct {
	mu sync.Mutex
	m  map[string]*remoteWatch
}

func (m *AgentsModule) remoteWatches() *remoteRuns {
	m.remoteOnce.Do(func() { m.remote = &remoteRuns{m: map[string]*remoteWatch{}} })
	return m.remote
}

// remoteToken resolves a remote's bearer token: token_env, else the
// output of token_helper.
func remoteToken(ctx context.Context, rm config.Remote) (string, error) {
	switch {
	case rm.TokenEnv != "":
		v := strings.TrimSpace(os.Getenv(rm.TokenEnv))
		if v == "" {
			return "", fmt.Errorf("the token variable %s is not set in the daemon's environment", rm.TokenEnv)
		}
		return v, nil
	case rm.TokenHelper != "":
		hctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		out, err := exec.CommandContext(hctx, "/bin/sh", "-c", rm.TokenHelper).Output()
		if err != nil {
			return "", fmt.Errorf("token_helper failed: %v", err)
		}
		v := strings.TrimSpace(string(out))
		if v == "" {
			return "", fmt.Errorf("token_helper printed no token")
		}
		return v, nil
	}
	return "", nil
}

// dialRemote connects to a configured remote daemon.
func dialRemote(ctx context.Context, rm config.Remote, clientID string) (*client.Client, error) {
	url, err := rm.WebSocketURL()
	if err != nil {
		return nil, err
	}
	tok, err := remoteToken(ctx, rm)
	if err != nil {
		return nil, err
	}
	if tok == "" {
		tok = "-" // never fall back to this daemon's own token file
	}
	dctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	return client.DialWS(dctx, url, client.Options{Token: tok, ClientID: clientID, RequestTimeout: 10 * time.Minute})
}

// remoteMode is the permission mode handed to the remote session:
// Claude Code hands bypassPermissions over as auto.
func remoteMode(mode string) string {
	if mode == string(permissions.ModeBypass) {
		return string(permissions.ModeAuto)
	}
	return mode
}

// runRemoteTask implements an Agent call with isolation "remote".
func (m *AgentsModule) runRemoteTask(ctx context.Context, cc tools.CallContext, parent *session.Session, def agents.Definition, req builtin.TaskRequest, depth int) (tools.Result, error) {
	remoteName, rm, ok := m.s.cfg.Remotes.Pick()
	if !ok {
		if n := m.s.cfg.Remotes.Names(); len(n) > 1 {
			return remoteError(fmt.Sprintf("Several remote sxh daemons are configured (%s) and remotes.default names none of them.", strings.Join(n, ", ")))
		}
		return remoteError(RemoteNotConfiguredText)
	}
	url, err := rm.WebSocketURL()
	if err != nil {
		return remoteError(fmt.Sprintf("remotes.registry.%s: %v", remoteName, err))
	}
	gitRemote := rm.GitRemoteName()
	g := workspace.RemoteGit{Dir: parent.WorkspacePath}
	top, err := g.TopLevel(ctx)
	if err != nil {
		return remoteError(fmt.Sprintf("Remote agents require a git repository (checked: %s). Initialize git or run from a git repository.", parent.WorkspacePath))
	}
	g.Dir = top
	if !g.HasRemote(ctx, gitRemote) {
		return remoteError(fmt.Sprintf("Remote agents require a git remote both machines reach: this repository has no git remote %q. Add one with `git remote add %s REPO_URL`, or set git_remote in remotes.registry.%s.", gitRemote, gitRemote, remoteName))
	}
	branch := newRemoteAgentBranch()
	base, dirty, err := g.SnapshotCommit(ctx, "Remote agent base: the uncommitted state of "+top)
	if err != nil {
		return remoteError(fmt.Sprintf("Could not record the repository's state: %v", err))
	}
	if err := g.PushCommit(ctx, gitRemote, base, branch); err != nil {
		return remoteError(fmt.Sprintf("Could not push the repository's state to %s: %v", gitRemote, err))
	}
	dropBranch := func() {
		cctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), time.Minute)
		defer cancel()
		_ = g.DeleteRemoteBranch(cctx, gitRemote, branch)
	}

	// Model, effort and permission mode as a local child gets them; the
	// remote daemon maps an alias onto its own provider.
	model := m.subagentModelChoice(req.Model, def.Model)
	if m.s.modelRule(parent) != nil {
		model, _ = m.childModel(ctx, parent, parent.Config, req.Model, def.Model)
	}
	effort := req.Effort
	if effort == "" {
		effort = def.Effort
	}
	if effort == "" {
		effort = strings.ToLower(strings.TrimSpace(m.s.cfg.Agents.SubagentEffort))
	}
	if effort == "" {
		effort = parent.Config[ConfigEffort]
	}
	mode, _ := narrowMode(parent.Config[ConfigPermissionMode], def.PermissionMode, m.s.PermissionModes())

	clientID := "sxh-remote-" + strings.TrimPrefix(branch, builtin.WorktreeBranchPrefix)
	c, err := dialRemote(ctx, rm, clientID)
	if err != nil {
		dropBranch()
		return remoteError(fmt.Sprintf("Could not reach the remote sxh daemon %q (%s): %v", remoteName, url, err))
	}
	started, err := c.RemoteAgentStart(ctx, client.RemoteAgentStartParams{
		WorkspacePath: rm.Workspace, GitRemote: gitRemote, Branch: branch, Commit: base,
		Name: req.Description, Prompt: req.Prompt, Model: model, Effort: effort, PermissionMode: remoteMode(mode),
		IdempotencyKey: branch,
	})
	if err != nil {
		_ = c.Close()
		dropBranch()
		return taskError("Failed to create remote session: %v", err)
	}
	if err := attachRemote(ctx, c, started.SessionID); err != nil {
		m.s.log.Warn("agents: attach to the remote agent", "remote", remoteName, "session", started.SessionID, "err", err)
	}

	_ = os.MkdirAll(filepath.Dir(m.remoteOutputPath("x")), 0o700)
	name := req.Description
	if req.Name != "" {
		name = req.Name
	}
	meta := map[string]string{
		"subagent_type": def.Name, "description": req.Description,
		MetaWorktreeIsolation: "remote", MetaRemoteName: remoteName, MetaRemoteSession: started.SessionID,
		MetaRemoteTurn: started.TurnID, MetaWorktreeBranch: branch, MetaWorktreeBase: base,
		MetaRemoteGitRemote: gitRemote, MetaRemoteRepo: top,
	}
	cfg := map[string]string{}
	for _, k := range []string{ConfigProvider, ConfigModel, ConfigEffort} {
		if v := parent.Config[k]; v != "" {
			cfg[k] = v
		}
	}
	m.spawnMu.Lock()
	child, err := m.s.SessionCreateWith(ctx, CreateOptions{
		Name: name, WorkspacePath: parent.WorkspacePath,
		Lineage: session.Lineage{Kind: session.KindSubagent, ParentSessionID: parent.ID, ParentTurnID: cc.TurnID, ParentCallID: cc.CallID},
		Config:  cfg, Metadata: meta,
	})
	if err != nil {
		m.spawnMu.Unlock()
		_, _ = c.TurnCancel(context.WithoutCancel(ctx), started.SessionID, started.TurnID)
		_ = c.Close()
		return taskError("task: could not create the subagent session: %v", err)
	}
	outFile := m.remoteOutputPath(child.ID)
	_ = os.WriteFile(outFile, nil, 0o600)
	shownModel := started.Model
	run := &sqlite.SubagentRun{
		ChildSessionID: child.ID, ParentSessionID: parent.ID, ParentTurnID: cc.TurnID, ParentCallID: cc.CallID,
		Description: req.Description, SubagentType: def.Name, Model: shownModel, Background: true,
		Status: sqlite.RunRunning, Runs: 1, StartedAt: time.Now().UTC(),
	}
	_, err = m.s.events.Commit(ctx, parent.ID, func(tx *sqlTx) error {
		return m.runs.InsertRunTx(ctx, tx, run)
	}, NewEvent(event.SubagentStarted, map[string]any{
		"child_session_id": child.ID, "call_id": cc.CallID, "turn_id": cc.TurnID,
		"description": req.Description, "subagent_type": def.Name, "background": true, "effort": effort,
		"model": shownModel, "depth": depth + 1, "run": 1, "source": SourceSubagent,
		"isolation": "remote", "remote": remoteName, "remote_session_id": started.SessionID, "worktree_branch": branch,
	}))
	m.spawnMu.Unlock()
	if err != nil {
		_ = c.Close()
		return tools.Result{}, fmt.Errorf("task: record run: %w", err)
	}
	m.startRemoteWatch(child.ID, c)
	data := map[string]any{
		"child_session_id": child.ID, "subagent_type": def.Name, "background": true, "description": req.Description,
		"status": "remote_launched", "isolation": "remote", "remote": remoteName, "remote_session_id": started.SessionID,
		"worktree_branch": branch, "output_file": outFile, "base": base, "uncommitted_included": dirty,
		// Claude Code's remote_launched result: {taskId, sessionUrl} (06:146).
		"task_id": child.ID, "session_url": url + "#session=" + started.SessionID,
	}
	return tools.Result{Output: RemoteLaunchText(child.ID, remoteName, started.SessionID, url, outFile, branch), Data: data}, nil
}

// remoteOutputPath is the output file of a remote agent's task: its
// remote session's events as JSON lines, then its result.
func (m *AgentsModule) remoteOutputPath(childID string) string {
	return filepath.Join(m.s.cfg.DataDir, "remote-agents", childID+".output")
}

// isRemoteChild reports a local child standing for a remote agent.
func isRemoteChild(sess *session.Session) bool {
	return sess != nil && sess.Metadata[MetaWorktreeIsolation] == "remote" && sess.Metadata[MetaRemoteSession] != ""
}

// startRemoteWatch follows a remote agent until it ends (c may be nil:
// the watcher dials).
func (m *AgentsModule) startRemoteWatch(childID string, c *client.Client) {
	rr := m.remoteWatches()
	ctx, cancel := context.WithCancel(m.ctx)
	w := &remoteWatch{c: c, cancel: cancel}
	rr.mu.Lock()
	if old := rr.m[childID]; old != nil {
		rr.mu.Unlock()
		cancel()
		if c != nil {
			_ = c.Close()
		}
		return
	}
	if !m.track() {
		// The daemon is closing: the next one follows the agent.
		rr.mu.Unlock()
		cancel()
		if c != nil {
			_ = c.Close()
		}
		return
	}
	rr.m[childID] = w
	rr.mu.Unlock()
	go func() {
		defer m.wg.Done()
		defer func() {
			rr.mu.Lock()
			delete(rr.m, childID)
			rr.mu.Unlock()
			w.mu.Lock()
			if w.c != nil {
				_ = w.c.Close()
			}
			w.mu.Unlock()
			w.relays.stopAll()
			cancel()
		}()
		m.watchRemote(ctx, childID, w)
	}()
}

// remoteEnd is how a followed remote agent ended.
type remoteEnd struct {
	status  string // procs.TaskCompleted, TaskFailed, TaskKilled, TaskBlocked
	result  string
	errText string
	blocked string
	finish  bool // ask the remote daemon to commit and push
}

// watchRemote follows the remote session, reconnecting when the
// connection drops, and finishes the run when the agent ends.
func (m *AgentsModule) watchRemote(ctx context.Context, childID string, w *remoteWatch) {
	sess, err := m.s.repos.Sessions.GetTx(ctx, m.s.db.SQL(), childID)
	if err != nil || !isRemoteChild(sess) {
		return
	}
	rm, ok := m.s.cfg.Remotes.Registry[sess.Metadata[MetaRemoteName]]
	if !ok {
		m.finishRemote(ctx, sess, remoteEnd{status: procs.TaskFailed, errText: fmt.Sprintf("the remote %q is no longer configured", sess.Metadata[MetaRemoteName])})
		return
	}
	out, _ := os.OpenFile(m.remoteOutputPath(sess.ID), os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600)
	if out != nil {
		defer out.Close()
	}
	var cursor int64
	if out != nil {
		if fi, err := out.Stat(); err == nil && fi.Size() > 0 {
			_ = out.Truncate(0) // replayed from the start below
		}
	}
	lostSince := time.Time{}
	backoff := time.Second
	for ctx.Err() == nil {
		w.mu.Lock()
		c := w.c
		w.mu.Unlock()
		if c == nil {
			nc, err := dialRemote(ctx, rm, "sxh-remote-"+strings.TrimPrefix(sess.Metadata[MetaWorktreeBranch], builtin.WorktreeBranchPrefix))
			if err == nil {
				_ = attachRemote(ctx, nc, sess.Metadata[MetaRemoteSession])
				w.mu.Lock()
				w.c, c = nc, nc
				w.mu.Unlock()
			} else {
				if lostSince.IsZero() {
					lostSince = time.Now()
				}
				if time.Since(lostSince) > m.s.cfg.Remotes.Lost() {
					m.finishRemote(ctx, sess, remoteEnd{status: procs.TaskFailed, errText: fmt.Sprintf("lost contact with the remote sxh daemon %q: %v", sess.Metadata[MetaRemoteName], err)})
					return
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(backoff):
				}
				backoff = min(backoff*2, 30*time.Second)
				continue
			}
		}
		lostSince, backoff = time.Time{}, time.Second
		end, lost := m.followRemote(ctx, childID, sess, w, c, out, &cursor)
		if lost {
			w.mu.Lock()
			if w.c != nil {
				_ = w.c.Close()
			}
			w.c = nil
			w.mu.Unlock()
			continue
		}
		if end == nil {
			return // stopping
		}
		w.relays.stopAll()
		if end.finish {
			m.publishRemote(ctx, sess, c, end)
		}
		m.finishRemote(ctx, sess, *end)
		return
	}
}

// followRemote reads the remote session's events until its turn ends
// (end set), the connection drops (lost) or ctx ends (both zero).
func (m *AgentsModule) followRemote(ctx context.Context, childID string, sess *session.Session, w *remoteWatch, c *client.Client, out *os.File, cursor *int64) (end *remoteEnd, lost bool) {
	rsid, rtid := sess.Metadata[MetaRemoteSession], sess.Metadata[MetaRemoteTurn]
	ended := func() *remoteEnd {
		tctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		defer cancel()
		tr, err := c.TurnGet(tctx, rsid, rtid)
		if err != nil {
			return nil
		}
		switch tr.Status {
		case "COMPLETED":
			return &remoteEnd{status: procs.TaskCompleted, result: tr.Result, finish: true}
		case "FAILED":
			e := tr.Error
			if e == "" {
				e = "the remote turn failed"
			}
			return &remoteEnd{status: procs.TaskFailed, errText: e, result: tr.Result, finish: true}
		case "CANCELLED", "INTERRUPTED":
			return &remoteEnd{status: procs.TaskKilled, errText: strings.ToLower(tr.Status), result: tr.Result, finish: true}
		}
		return nil
	}
	stream, err := c.Subscribe(ctx, rsid, *cursor, 1024)
	if err != nil {
		return nil, ctx.Err() == nil
	}
	defer stream.Unsubscribe()
	if e := ended(); e != nil {
		m.drainRemote(stream, out, cursor)
		return e, false
	}
	// open: the remote questions and approvals waiting, since when.
	open := map[string]time.Time{}
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		nctx, cancel := context.WithTimeout(ctx, time.Second)
		env, ok := stream.Next(nctx)
		cancel()
		if ctx.Err() != nil {
			return nil, false
		}
		if !ok {
			select {
			case <-stream.Done():
				return nil, true
			case <-c.Done():
				return nil, true
			default:
			}
		} else {
			m.recordRemoteEvent(childID, env, out, cursor)
			id := remoteAttentionID(env)
			switch env.Type {
			case event.PermissionRequested, event.InteractionRequested:
				if _, seen := open[id]; !seen {
					open[id] = time.Now()
					if env.Type == event.PermissionRequested {
						m.relayRemotePrompt(ctx, sess, w, env)
					}
				}
			case event.PermissionApproved, event.PermissionDenied, event.PermissionExpired, event.PermissionCancelled,
				event.InteractionAnswered, event.InteractionCancelled:
				delete(open, id)
				w.relays.withdraw(id)
			case event.TurnCompleted, event.TurnFailed, event.TurnCancelled, event.TurnInterrupted:
				if e := ended(); e != nil {
					return e, false
				}
			}
		}
		select {
		case <-tick.C:
			if e := ended(); e != nil {
				return e, false
			}
		default:
		}
		blocked := false
		for id, since := range open {
			if time.Since(w.relays.waitingSince(id, since)) >= m.s.cfg.Remotes.Blocked() {
				blocked = true
			}
		}
		if blocked {
			return &remoteEnd{status: procs.TaskBlocked, blocked: "the remote session is waiting on input (a question, or a permission prompt this session couldn't answer for it). Answer it on the remote sxh daemon \"" +
				sess.Metadata[MetaRemoteName] + "\" (session " + rsid + "), or relaunch with an agent whose permission mode doesn't prompt."}, false
		}
	}
}

func remoteAttentionID(env events.Envelope) string {
	var p map[string]any
	_ = json.Unmarshal(env.Payload, &p)
	for _, k := range []string{"approval_id", "interaction_id", "id", "call_id"} {
		if v, ok := p[k].(string); ok && v != "" {
			return v
		}
	}
	return env.Type
}

// drainRemote records the events already queued on the stream.
func (m *AgentsModule) drainRemote(stream *client.EventStream, out *os.File, cursor *int64) {
	for {
		ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		env, ok := stream.Next(ctx)
		cancel()
		if !ok {
			return
		}
		m.recordRemoteEvent("", env, out, cursor)
	}
}

// recordRemoteEvent appends a durable remote event to the output file
// and turns the remote session's activity into the child's.
func (m *AgentsModule) recordRemoteEvent(childID string, env events.Envelope, out *os.File, cursor *int64) {
	if env.Sequence > 0 {
		if env.Sequence <= *cursor {
			return
		}
		*cursor = env.Sequence
		if out != nil {
			if b, err := json.Marshal(env); err == nil {
				_, _ = out.Write(append(b, '\n'))
			}
		}
	}
	if childID == "" {
		return
	}
	var p map[string]any
	_ = json.Unmarshal(env.Payload, &p)
	str := func(k string) string { v, _ := p[k].(string); return v }
	switch env.Type {
	case event.AgentThinking:
		m.recordActivity(childID, "", "thinking", "", "thinking", nil, nil)
	case event.MessageDelta:
		m.recordActivity(childID, "", "responding", "", "responding", nil, nil)
	case event.ToolExecutionStarted:
		if t := str("tool"); t != "" {
			m.recordActivity(childID, "", "running "+t, t, "tool_call", nil, nil)
		}
	case event.PermissionRequested:
		m.recordActivity(childID, "", "waiting for approval on the remote daemon", str("tool"), "awaiting_approval", nil, nil)
	default:
		m.touchProgress(childID)
	}
}

// publishRemote asks the remote daemon to commit and push the agent's
// branch, then fetches it into the parent's repository.
func (m *AgentsModule) publishRemote(ctx context.Context, sess *session.Session, c *client.Client, end *remoteEnd) {
	pctx, cancel := context.WithTimeout(ctx, 10*time.Minute)
	defer cancel()
	if _, err := c.RemoteAgentFinish(pctx, sess.Metadata[MetaRemoteSession], true); err != nil {
		if end.status == procs.TaskCompleted {
			end.status = procs.TaskFailed
		}
		end.errText = strings.TrimSpace(end.errText + "; the agent's branch was not pushed: " + err.Error())
		end.errText = strings.TrimPrefix(end.errText, "; ")
		return
	}
	g := workspace.RemoteGit{Dir: sess.Metadata[MetaRemoteRepo]}
	if _, err := g.FetchBranch(pctx, sess.Metadata[MetaRemoteGitRemote], sess.Metadata[MetaWorktreeBranch]); err != nil {
		m.s.log.Warn("agents: fetch a remote agent's branch", "child", sess.ID, "err", err)
	}
}

// finishRemote records the end of a remote agent's run and notifies the
// parent (exactly once: FinishRunTx compare-and-sets).
func (m *AgentsModule) finishRemote(ctx context.Context, sess *session.Session, end remoteEnd) {
	ctx = context.WithoutCancel(ctx)
	run, err := m.runs.GetRunTx(ctx, m.s.db.SQL(), sess.ID)
	if err != nil || run.Status != sqlite.RunRunning {
		return
	}
	status := agents.StatusCompleted
	switch end.status {
	case procs.TaskFailed, procs.TaskBlocked:
		status = agents.StatusFailed
	case procs.TaskKilled:
		status = agents.StatusCancelled
	}
	errText := end.errText
	if end.status == procs.TaskBlocked {
		errText = "blocked: " + end.blocked
	}
	text := end.result
	if status != agents.StatusCompleted && text == "" {
		text = errText
	}
	branch := sess.Metadata[MetaWorktreeBranch]
	pushed := end.status != procs.TaskBlocked && !strings.Contains(errText, "was not pushed") && end.finish
	if path := m.remoteOutputPath(sess.ID); path != "" {
		line, _ := json.Marshal(map[string]any{"type": "result", "status": end.status, "result": end.result, "error": errText, "branch": branch, "pushed": pushed})
		if f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_APPEND, 0o600); err == nil {
			_, _ = f.Write(append(line, '\n'))
			_ = f.Close()
		}
	}
	now := time.Now().UTC()
	payload := map[string]any{
		"child_session_id": sess.ID, "call_id": run.ParentCallID, "child_turn_id": "",
		"status": status, "result_preview": agents.PreviewOf(text), "background": true,
		"duration_ms": now.Sub(run.StartedAt).Milliseconds(), "run": run.Runs,
		"isolation": "remote", "remote": sess.Metadata[MetaRemoteName], "remote_session_id": sess.Metadata[MetaRemoteSession],
	}
	if pushed {
		payload["worktree_branch"] = branch
	}
	if errText != "" {
		payload["error"] = errText
	}
	_, err = m.s.events.Commit(ctx, run.ParentSessionID, func(tx *sqlTx) error {
		ok, err := m.runs.FinishRunTx(ctx, tx, sess.ID, "", status, agents.PreviewOf(text), errText, now)
		if err != nil {
			return err
		}
		if !ok {
			return errNoop
		}
		return nil
	}, NewEvent(event.SubagentCompleted, payload))
	if errors.Is(err, errNoop) {
		return
	}
	if err != nil {
		m.s.log.Warn("agents: finish remote run", "child", sess.ID, "err", err)
		return
	}
	m.signalWaiters(sess.ID)
	result := agents.SanitizeReport(strings.TrimSpace(end.result))
	an := procs.RemoteAgentNotice{
		TaskID: sess.ID, ToolUseID: run.ParentCallID, OutputFile: m.remoteOutputPath(sess.ID), Description: run.Description,
		Status: end.status, Blocked: end.blocked, Result: m.boundedResult(result, sess.ID), Error: end.errText,
	}
	if pushed {
		an.Branch, an.GitRemote = branch, sess.Metadata[MetaRemoteGitRemote]
	}
	notice := procs.RemoteAgentNotification(an).XML()
	parentID := run.ParentSessionID
	m.goAsync(func(actx context.Context) {
		if _, err := m.s.deliverNotice(actx, parentID, notice, SourceSubagent, map[string]string{
			MetaTrigger: TriggerTaskNotification, "child_session_id": sess.ID, "status": status,
		}); err != nil {
			m.s.log.Warn("agents: remote completion notice not delivered", "parent", parentID, "child", sess.ID, "err", err)
		}
	})
}

// cancelRemote stops a remote agent's turn on its daemon (agent.cancel,
// TaskStop); the watcher then finishes the run.
func (m *AgentsModule) cancelRemote(ctx context.Context, sess *session.Session) (bool, string, error) {
	run, err := m.runs.GetRunTx(ctx, m.s.db.SQL(), sess.ID)
	if err != nil || run.Status != sqlite.RunRunning {
		st := ""
		if run != nil {
			st = run.Status
		}
		return false, st, nil
	}
	if err := m.s.db.WithTx(ctx, func(tx *sqlTx) error {
		return m.runs.SetRunStoppedByTx(ctx, tx, sess.ID, StoppedByClient)
	}); err != nil {
		return false, "", err
	}
	var c *client.Client
	rr := m.remoteWatches()
	rr.mu.Lock()
	if w := rr.m[sess.ID]; w != nil {
		w.mu.Lock()
		c = w.c
		w.mu.Unlock()
	}
	rr.mu.Unlock()
	if c == nil {
		rm, ok := m.s.cfg.Remotes.Registry[sess.Metadata[MetaRemoteName]]
		if !ok {
			return false, "", fmt.Errorf("the remote %q is no longer configured", sess.Metadata[MetaRemoteName])
		}
		nc, err := dialRemote(ctx, rm, "sxh-remote-"+strings.TrimPrefix(sess.Metadata[MetaWorktreeBranch], builtin.WorktreeBranchPrefix))
		if err != nil {
			return false, "", fmt.Errorf("could not reach the remote sxh daemon %q: %w", sess.Metadata[MetaRemoteName], err)
		}
		defer nc.Close()
		_ = attachRemote(ctx, nc, sess.Metadata[MetaRemoteSession])
		c = nc
	}
	if _, err := c.TurnCancel(ctx, sess.Metadata[MetaRemoteSession], sess.Metadata[MetaRemoteTurn]); err != nil {
		return false, "", fmt.Errorf("stop the remote agent: %w", err)
	}
	return true, agents.StatusRunning, nil
}

// remoteChildBySession finds the local child of the remote session id,
// which the launch result shows next to the child's own id.
func (m *AgentsModule) remoteChildBySession(ctx context.Context, cands []messaging.Candidate, id string) string {
	if !agentID.MatchString(id) {
		return ""
	}
	for _, c := range cands {
		if s, err := m.s.SessionGet(ctx, c.SessionID); err == nil && isRemoteChild(s) && s.Metadata[MetaRemoteSession] == id {
			return c.SessionID
		}
	}
	return ""
}

// remoteMessagePrefix introduces a message handed to a remote agent: the
// remote daemon has no session to name as its sender.
const remoteMessagePrefix = "Message from the session that launched you:\n\n"

// sendToRemote hands a message to a running remote agent (REMOTE-19): it
// steers the agent's turn on the remote daemon, which reads it at its
// next tool round. The local child runs no turn, so a message queued on
// it would never be read. msg is stored as delivered once the remote
// daemon took it.
func (m *AgentsModule) sendToRemote(ctx context.Context, to *session.Session, msg *sqlite.SessionMessage, hops int, refuse func(*messaging.Refusal) (*SendResult, error)) (*SendResult, error) {
	name, rsid := to.Metadata[MetaRemoteName], to.Metadata[MetaRemoteSession]
	var c *client.Client
	rr := m.remoteWatches()
	rr.mu.Lock()
	w := rr.m[to.ID]
	rr.mu.Unlock()
	if w != nil {
		w.mu.Lock()
		c = w.c
		w.mu.Unlock()
	}
	if c == nil {
		return refuse(messaging.Refuse(messaging.ReasonNotAccepting,
			"the message was not delivered: the connection to the remote sxh daemon %q is down (it is being retried); send it again later", name))
	}
	sctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	res, err := c.TurnSteer(sctx, rsid, to.Metadata[MetaRemoteTurn], remoteMessagePrefix+msg.Body, msg.ID)
	if err != nil {
		return refuse(messaging.Refuse(messaging.ReasonNotAccepting, "the message was not delivered: the remote sxh daemon %q answered: %v", name, err))
	}
	if res.QueuedTurnID != "" {
		// The agent ended meanwhile and the input became a new turn there,
		// which nobody here would follow.
		_, _ = c.TurnCancel(sctx, rsid, res.QueuedTurnID)
		return refuse(messaging.Refuse(messaging.ReasonNotAccepting, "%s", remoteTurnRefusal(to)))
	}
	now := time.Now().UTC()
	msg.State, msg.DeliveredAt, msg.Hops, msg.Outcome = sqlite.MessageDelivered, &now, hops, messaging.OutcomeQueued
	if err := m.s.db.WithTx(ctx, func(tx *sqlTx) error { return m.msgs.InsertTx(ctx, tx, msg) }); err != nil {
		m.s.log.Warn("agents: record a message to a remote agent", "child", to.ID, "err", err)
	}
	return &SendResult{MessageID: msg.ID, Outcome: messaging.OutcomeQueued, ToSessionID: to.ID, ToName: to.Name, ToHandle: handleOf(to),
		RecipientStatus: strings.ToLower(to.Status.String()), InReplyTo: msg.InReplyTo, Remote: name}, nil
}

// remoteTurnRefusal is the refusal of a turn on a remote agent's
// local child (Claude Code: a remote agent cannot be continued).
func remoteTurnRefusal(sess *session.Session) string {
	return fmt.Sprintf("this agent ran on the remote sxh daemon %q (session %s) and cannot be continued here; launch a new agent instead", sess.Metadata[MetaRemoteName], sess.Metadata[MetaRemoteSession])
}
