package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// selection is the session the user asked for on the command line.
type selection struct {
	cont      bool   // -c: latest non-archived session of the workspace
	resume    bool   // -r given
	id        string // -r <id>
	name      string // -n: name for a new session
	workspace string
	fork      bool // --fork-session: open a fork of the -c/-r session
	// worktree (-w [name]): a new session in a new git worktree of the
	// workspace's repository (session.create_worktree, LAUNCH-11).
	worktree     bool
	worktreeName string
	// picker runs the full-screen session picker (a TTY is needed); nil
	// falls back to the numbered picker on in/out. It returns "" when the
	// user cancelled.
	picker func(query string) (string, error)
	// gate reports daemon feature gates (--fork-session needs "fork").
	gate func(daemonlink.Gate) bool
	// untrustedOK: the run cannot show the trust dialog (-p, or stdout is
	// not a terminal). As in Claude Code the dialog is skipped: a new
	// session is created with untrusted "allow" when the workspace needs
	// a trust decision, and the workspace stays untrusted (LAUNCH-07).
	untrustedOK bool
	// print: the run is headless (-p). As in Claude Code, -c with
	// nothing to continue then starts a new session, and -r needs a
	// value that names a session.
	print bool
	// sessionID is --session-id <uuid>: the new session answers to it
	// (--resume <uuid>), recorded as its metadata key MetaSessionUUID.
	sessionID string
	// created, when set, receives the worktree -w made (the status
	// line's worktree object).
	created *app.WorktreeInfo
}

// MetaSessionUUID is the session metadata key that holds the UUID given
// with --session-id. sxh-daemon names sessions itself (ses_…); the UUID
// is a second name the command line resolves.
const MetaSessionUUID = "cli_session_id"

// errNothingToContinue is -c without a session in the workspace.
var errNothingToContinue = errors.New("No conversation found to continue")

// selectErrorText is the line the launch prints for a session that
// could not be chosen. Claude Code's own messages stand as they are
// (`claude --continue` in a folder without a conversation prints `No
// conversation found to continue`, live 2.1.358); sxh's get its name
// in front.
func selectErrorText(err error) string {
	if errors.Is(err, errNothingToContinue) {
		return err.Error()
	}
	return "sxh: " + err.Error()
}

// errCancelled ends the launch without a session (the picker was left).
var errCancelled = errors.New("no session chosen")

// selectSession resolves the session id: a new one by default, -c the
// latest session for the workspace, -r <id> that session, -r alone a
// numbered picker on stdin/stderr. It returns an exit code with errors.
func selectSession(ctx context.Context, link daemonlink.Link, sel selection, in io.Reader, out io.Writer) (string, int, error) {
	if sel.worktree {
		if sel.cont || sel.resume || sel.fork {
			return "", exitError, errors.New("-w starts a new session: it cannot be combined with -c, -r or --fork-session")
		}
		return worktreeSession(ctx, link, sel)
	}
	id, code, err := chooseSession(ctx, link, sel, in, out)
	if err != nil || !sel.fork {
		return id, code, err
	}
	if !sel.cont && !sel.resume {
		// As in Claude Code, --fork-session alone is ignored.
		return id, code, nil
	}
	if sel.sessionID != "" {
		if _, err := findSession(ctx, link, sel.sessionID); err == nil {
			return "", exitError, fmt.Errorf("Error: Session ID %s is already in use.", sel.sessionID)
		}
	}
	id, code, err = forkSession(ctx, link, sel, id)
	if err == nil && sel.sessionID != "" {
		// --resume <id> --session-id <uuid> --fork-session: the fork
		// answers to the UUID (Claude Code 2.1.358, live).
		if err := setSessionUUID(ctx, link, id, sel.sessionID); err != nil {
			return "", exitError, fmt.Errorf("--session-id: %w", err)
		}
	}
	return id, code, err
}

// worktreeSession creates a session in a new linked git worktree of the
// workspace's repository (-w [name], LAUNCH-11). sxh-daemon names the worktree
// when no name is given; the session takes -n, else the worktree name.
func worktreeSession(ctx context.Context, link daemonlink.Link, sel selection) (string, int, error) {
	if sel.gate != nil && !sel.gate(daemonlink.GateWorktreeSessions) {
		return "", exitError, fmt.Errorf("-w needs daemon worktree support (session.create_worktree)")
	}
	name := firstNonEmpty(sel.name, sel.worktreeName, "worktree")
	params := map[string]any{
		"name": name, "workspace_path": sel.workspace,
		"idempotency_key": "tui-wt-" + strconv.FormatInt(time.Now().UnixNano(), 36),
	}
	if sel.worktreeName != "" {
		params["worktree"] = map[string]any{"name": sel.worktreeName}
	}
	var r struct {
		ID       string `json:"id"`
		Worktree struct {
			Name   string `json:"name"`
			Path   string `json:"path"`
			Branch string `json:"branch"`
		} `json:"worktree"`
	}
	err := link.Call(ctx, "session.create_worktree", params, &r)
	if untrusted(err) && sel.untrustedOK {
		params["untrusted"] = "allow"
		err = link.Call(ctx, "session.create_worktree", params, &r)
	}
	if err != nil {
		return "", exitError, fmt.Errorf("create worktree session: %w", err)
	}
	if r.ID == "" {
		return "", exitError, errors.New("create worktree session: sxh-daemon returned no session")
	}
	if sel.created != nil {
		*sel.created = app.WorktreeInfo{Name: r.Worktree.Name, Path: r.Worktree.Path, Branch: r.Worktree.Branch,
			OriginalCwd: sel.workspace, OriginalBranch: currentBranch(ctx, sel.workspace)}
	}
	return r.ID, exitOK, nil
}

// forkSession opens a fork of id (--fork-session, LAUNCH-04).
func forkSession(ctx context.Context, link daemonlink.Link, sel selection, id string) (string, int, error) {
	if sel.gate != nil && !sel.gate(daemonlink.GateFork) {
		return "", exitError, fmt.Errorf("--fork-session needs daemon fork support (session.fork)")
	}
	var forked state.SessionInfo
	params := map[string]any{"session_id": id}
	if sel.name != "" {
		params["name"] = sel.name
	} else {
		// Claude Code's --fork-session gives the fork no title of its
		// own (2.1.358, live: no custom-title record in its transcript).
		params["untitled"] = true
	}
	// session.fork needs a controller attachment to the source: a
	// launch is attached to no session yet, so it attaches for the fork
	// and detaches after (without it the daemon answered
	// "unauthorized"; D349-12/D349-24 probes, 2026-12-17).
	if err := link.Call(ctx, "session.attach", map[string]any{"session_id": id, "client_id": link.ClientID(), "role": string(daemonlink.RoleController)}, nil); err != nil {
		return "", exitError, fmt.Errorf("fork session %s: %w", id, err)
	}
	err := link.Call(ctx, "session.fork", params, &forked)
	_ = link.Call(ctx, "session.detach", map[string]any{"session_id": id, "client_id": link.ClientID()}, nil)
	if err != nil {
		return "", exitError, fmt.Errorf("fork session %s: %w", id, err)
	}
	if forked.ID == "" {
		return "", exitError, fmt.Errorf("fork session %s: sxh-daemon returned no session", id)
	}
	return forked.ID, exitOK, nil
}

func chooseSession(ctx context.Context, link daemonlink.Link, sel selection, in io.Reader, out io.Writer) (string, int, error) {
	switch {
	case sel.resume && sel.id != "":
		sel.id = resumeIDOfTranscript(sel.id)
		s, err := findSession(ctx, link, sel.id)
		var amb *ambiguousError
		if errors.As(err, &amb) && sel.picker != nil {
			// Several matches: the picker, filtered by the name.
			return picked(sel.picker(sel.id))
		}
		if err != nil && sel.print && amb == nil {
			// Claude Code's two messages for `-p --resume <value>`.
			if uuidPattern.MatchString(sel.id) || strings.HasPrefix(sel.id, "ses_") {
				return "", exitError, fmt.Errorf("No conversation found with session ID: %s", sel.id)
			}
			return "", exitError, fmt.Errorf("Error: --resume requires a valid session ID or session title when used with --print. Usage: sxh -p --resume <session-id|title>. Provided value %q is not a UUID and does not match any session title.", sel.id)
		}
		if err != nil {
			return "", exitNotFound, err
		}
		return s.ID, exitOK, nil
	case sel.resume && sel.picker != nil:
		return picked(sel.picker(""))
	case sel.resume:
		list, err := workspaceSessions(ctx, link, sel.workspace)
		if err != nil {
			return "", exitError, err
		}
		if len(list) == 0 {
			return "", exitNotFound, fmt.Errorf("no sessions for %s", sel.workspace)
		}
		s, err := pick(list, in, out)
		if err != nil {
			return "", exitError, err
		}
		return s.ID, exitOK, nil
	case sel.cont:
		list, err := workspaceSessions(ctx, link, sel.workspace)
		if err != nil {
			return "", exitError, err
		}
		if len(list) > 0 {
			return list[0].ID, exitOK, nil
		}
		if !sel.print {
			return "", exitNotFound, errNothingToContinue
		}
		// -p -c with nothing to continue starts a new session, silently.
	}
	if sel.sessionID != "" {
		if _, err := findSession(ctx, link, sel.sessionID); err == nil {
			return "", exitError, fmt.Errorf("Error: Session ID %s is already in use.", sel.sessionID)
		}
	}
	idem := "tui-new-" + strconv.FormatInt(time.Now().UnixNano(), 36)
	s, err := link.CreateSession(daemonlink.UserNamed(ctx, sel.name != ""), sel.name, sel.workspace, idem)
	if untrusted(err) && sel.untrustedOK {
		name := sel.name
		if name == "" {
			name = daemonlink.DefaultSessionName(sel.workspace, time.Now())
		}
		err = link.Call(ctx, "session.create", map[string]any{
			"name": name, "workspace_path": sel.workspace, "idempotency_key": idem, "untrusted": "allow",
			"name_source": map[bool]string{true: "user"}[sel.name != ""],
		}, &s)
	}
	if err != nil {
		return "", exitError, fmt.Errorf("create session: %w", err)
	}
	if sel.name != "" {
		// A name given with --name is the user's: setting it through
		// session.update records name_source "user" (feature
		// session_name_source), so the hub's Ctrl+R starts from it.
		_ = link.Call(ctx, "session.update", map[string]any{"session_id": s.ID, "name": sel.name}, nil)
	}
	if sel.sessionID != "" {
		if err := setSessionUUID(ctx, link, s.ID, sel.sessionID); err != nil {
			return "", exitError, fmt.Errorf("--session-id: %w", err)
		}
	}
	return s.ID, exitOK, nil
}

// setSessionUUID records the --session-id UUID of a session. session.update
// needs a controller attachment and a launch is attached to no session
// yet, so it attaches for the call and detaches after (as forkSession).
func setSessionUUID(ctx context.Context, link daemonlink.Link, id, uuid string) error {
	if err := link.Call(ctx, "session.attach", map[string]any{"session_id": id, "client_id": link.ClientID(), "role": string(daemonlink.RoleController)}, nil); err != nil {
		return err
	}
	err := link.Call(ctx, "session.update", map[string]any{"session_id": id, "metadata": map[string]string{MetaSessionUUID: uuid}}, nil)
	_ = link.Call(ctx, "session.detach", map[string]any{"session_id": id, "client_id": link.ClientID()}, nil)
	return err
}

// findSession accepts a full id or a unique prefix.
func findSession(ctx context.Context, link daemonlink.Link, id string) (state.SessionInfo, error) {
	if s, err := link.Session(ctx, id); err == nil {
		return s, nil
	}
	all, err := link.Sessions(ctx, daemonlink.SessionFilter{Limit: 1000})
	if err != nil {
		return state.SessionInfo{}, err
	}
	var hits []state.SessionInfo
	for _, s := range all {
		// A full id's prefix, the short id that --bg prints and `sxh
		// agents --json` lists, the name, or the --session-id UUID.
		if strings.HasPrefix(s.ID, id) || s.Name == id || runtimedir.SessionShort(s.ID) == id ||
			(s.Metadata[MetaSessionUUID] != "" && strings.EqualFold(s.Metadata[MetaSessionUUID], id)) {
			hits = append(hits, s)
		}
	}
	switch len(hits) {
	case 1:
		return hits[0], nil
	case 0:
		return state.SessionInfo{}, fmt.Errorf("session %s not found", id)
	}
	return state.SessionInfo{}, &ambiguousError{id: id, n: len(hits)}
}

// ambiguousError is a -r value matching several sessions.
type ambiguousError struct {
	id string
	n  int
}

func (e *ambiguousError) Error() string {
	return fmt.Sprintf("session %s is ambiguous (%d matches)", e.id, e.n)
}

// picked maps a picker result to selectSession's results.
func picked(id string, err error) (string, int, error) {
	switch {
	case err != nil:
		return "", exitError, err
	case id == "":
		// Claude Code 2.1.358 (and 2.1.341) ends with status 1 when
		// its `--resume` picker is left with Esc, and prints nothing.
		return "", exitError, errCancelled
	}
	return id, exitOK, nil
}

// workspaceSessions lists non-archived sessions of the workspace, newest
// first.
func workspaceSessions(ctx context.Context, link daemonlink.Link, ws string) ([]state.SessionInfo, error) {
	all, err := link.Sessions(ctx, daemonlink.SessionFilter{Limit: 1000})
	if err != nil {
		return nil, err
	}
	clean := filepath.Clean(ws)
	var out []state.SessionInfo
	for _, s := range all {
		if strings.EqualFold(s.Status, "ARCHIVED") || filepath.Clean(s.WorkspacePath) != clean {
			continue
		}
		if s.Metadata[app.MetaHubHolder] != "" {
			continue // the holder of an agent hub is not a session to continue (HUB-27)
		}
		out = append(out, s)
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].UpdatedAt.After(out[j].UpdatedAt) })
	return out, nil
}

// pick is the simple numbered picker for `-r` without an id.
func pick(list []state.SessionInfo, in io.Reader, out io.Writer) (state.SessionInfo, error) {
	const maxShown = 20
	fmt.Fprintln(out, "Resume a session:")
	n := min(len(list), maxShown)
	for i := 0; i < n; i++ {
		s := list[i]
		name := term.Sanitize(s.Name, term.Inline)
		if name == "" {
			name = "(unnamed)"
		}
		fmt.Fprintf(out, "  %2d. %-24s %s · %s · %s\n", i+1, term.Truncate(name, 24), s.ID,
			strings.ToLower(s.Status), anim.FormatClock(s.UpdatedAt, anim.TimeFormat{}))
	}
	if len(list) > n {
		fmt.Fprintf(out, "  … %d older sessions (use sxh --resume <id>)\n", len(list)-n)
	}
	fmt.Fprintf(out, "Number (1-%d, Enter for 1): ", n)
	line, err := bufio.NewReader(in).ReadString('\n')
	if err != nil && line == "" {
		return state.SessionInfo{}, fmt.Errorf("no session chosen")
	}
	line = strings.TrimSpace(line)
	if line == "" {
		return list[0], nil
	}
	k, err := strconv.Atoi(line)
	if err != nil || k < 1 || k > n {
		return state.SessionInfo{}, fmt.Errorf("invalid choice %q", line)
	}
	return list[k-1], nil
}

// applySessionFlags applies --model, --permission-mode,
// --dangerously-skip-permissions and -n to the selected session, before the
// caller attaches for the run (so the snapshot shows them). A model the
// daemon refuses is a warning; a permission mode it refuses is an error
// (exit code returned, 0 = go on): the user asked for that mode
// explicitly, and running in another one would mislead them.
func applySessionFlags(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid string, o *options) int {
	followSessionDebug(ctx, link, sid, o.debug)
	changes := map[string]any{}
	if o.model != "" {
		changes["model"] = o.model
	}
	mode := o.permMode
	if mode == "manual" {
		mode = "default" // Claude Code's name of the default mode
	}
	if mode == "" && o.skipPerms {
		mode = "bypassPermissions"
	}
	// --proactivity ask or proactive chooses the start mode of a new
	// session when the command line names none, ahead of the settings'
	// default mode (Claude Code 2.1.337 `Pot`): auto mode where it is
	// available, otherwise manual for ask and accept edits for
	// proactive.
	byLevel := ""
	if lf := &o.launchFlags; mode == "" && !o.cont && !o.resume.set && lf.inheritMode == "" && (lf.proactivity == "ask" || lf.proactivity == "proactive") {
		byLevel, mode = lf.proactivity, "auto"
	}
	// A resumed session at the ask level, stored in auto mode, with
	// levels off in this start: auto mode alone would not ask before
	// file edits, so the session goes on in manual mode and says so
	// (Claude Code 2.1.337's session restore).
	if lf := &o.launchFlags; mode == "" && (o.cont || o.resume.set) && lf.levelsOff() {
		if info, err := findSession(ctx, link, sid); err == nil && info.Config["proactivity_level"] == "ask" && info.Config["permission_mode"] == "auto" {
			mode, lf.proactivityNote = "default", resumedInsteadOfAuto("default")
		}
	}
	if mode != "" {
		changes["permission_mode"] = mode
	}
	if o.allowSkip && mode != "bypassPermissions" && caps.Gate(daemonlink.GateSessionConfigure) {
		// --allow-dangerously-skip-permissions makes the mode available
		// without starting in it. Claude Code's plan mode then does not
		// ask ("Session was started with bypass permissions, …"); the
		// daemon is told so. A daemon that refuses the mode to this
		// client leaves the session as it is.
		if err := daemonlink.AttachOnly(ctx, link, sid, daemonlink.RoleController); err == nil {
			_, _ = link.Configure(ctx, sid, map[string]any{"permission_bypass_started": "true"})
		}
	}
	noted := false // the model's notice was printed
	if len(changes) > 0 {
		var err error
		var info state.SessionInfo
		switch {
		case !caps.Gate(daemonlink.GateSessionConfigure):
			err = errors.New("needs daemon support (session.configure)")
		default:
			// session.configure needs a controller attachment; the caller's
			// own attach later replaces this one.
			if err = daemonlink.AttachOnly(ctx, link, sid, daemonlink.RoleController); err == nil {
				info, err = link.Configure(ctx, sid, changes)
			}
		}
		var rpcErr *daemonlink.RPCError
		if err != nil && mode == "auto" && errors.As(err, &rpcErr) && rpcErr.Code == daemonlink.CodeDenied {
			// Auto mode is turned off: as Claude Code, start in the
			// default mode without a message, with the other changes.
			delete(changes, "permission_mode")
			mode, err = "", nil
			switch byLevel {
			case "ask":
				mode = "default"
			case "proactive":
				mode = "acceptEdits"
			}
			if mode != "" {
				changes["permission_mode"] = mode
			}
			if len(changes) > 0 {
				info, err = link.Configure(ctx, sid, changes)
			}
		}
		if err == nil && o.model != "" && info.ModelNotice != "" {
			// An alias whose newest model is not allowed runs on an
			// older one of its family.
			fmt.Fprintln(os.Stderr, term.Sanitize(info.ModelNotice, term.Prose))
			noted = true
		}
		if notice, ok := restrictedModel(err); ok && o.model != "" {
			// A model the organization's settings do not allow: Claude
			// Code prints its notice and goes on with the default model
			// (on stderr, measured with 2.1.353 and 2.1.354).
			fmt.Fprintln(os.Stderr, notice)
			noted = true
			delete(changes, "model")
			err = nil
			if len(changes) > 0 {
				_, err = link.Configure(ctx, sid, changes)
			}
		}
		if err != nil {
			if mode != "" {
				fmt.Fprintf(os.Stderr, "sxh: cannot start in %s mode: %v\n", mode, err)
				if mode == "bypassPermissions" {
					fmt.Fprintln(os.Stderr, `sxh: hint: set "daemon": {"permissions": {"allowBypass": true}} in ~/.sxh/settings.json and restart sxh-daemon`)
				}
				return exitError
			}
			fmt.Fprintln(os.Stderr, "sxh: warning: --model ignored:", err)
		}
	}
	if o.print && !noted && caps.Features["model_notice"] {
		// A model of the settings or of ANTHROPIC_MODEL gets the same
		// notice.
		var info state.SessionInfo
		if err := link.Call(ctx, "session.get", map[string]any{"session_id": sid}, &info); err == nil && info.ModelNotice != "" {
			fmt.Fprintln(os.Stderr, term.Sanitize(info.ModelNotice, term.Prose))
		}
	}
	if o.effort != "" {
		// An effort the daemon does not take is a warning, in Claude
		// Code's words, and the session keeps its default.
		var err error
		if !caps.Gate(daemonlink.GateSessionConfigure) {
			err = errors.New("needs daemon support (session.configure)")
		} else if err = daemonlink.AttachOnly(ctx, link, sid, daemonlink.RoleController); err == nil {
			_, err = link.Configure(ctx, sid, map[string]any{"effort": o.effort})
		}
		if err != nil {
			o.debug.logf("session", "--effort %s: %v", o.effort, err)
		}
		if err != nil && contains(effortLevels, o.effort) {
			// An unknown level was warned of as the option was read
			// (effortArg): once, as Claude Code does.
			fmt.Fprintf(os.Stderr, "Warning: Unknown --effort value '%s' — ignoring it and using the default effort. Valid values: %s.\n", o.effort, strings.Join(effortLevels, ", "))
		}
	}
	if code := applyLaunchConfig(ctx, link, caps, sid, o, os.Stderr); code != 0 {
		return code
	}
	applyAddDirs(ctx, link, caps, sid, o)
	applyLaunchEnv(ctx, link, caps, sid, o, os.Environ(), os.Stderr)
	if code := runSetupHooks(ctx, link, caps, sid, o, os.Stderr); code != 0 {
		return code
	}
	if o.name != "" && (o.cont || o.resume.set) {
		if err := link.Call(ctx, "session.update", map[string]any{"session_id": sid, "name": o.name}, nil); err != nil {
			fmt.Fprintln(os.Stderr, "sxh: warning: rename:", err)
		}
	}
	return 0
}

// applyAddDirs adds each --add-dir directory to the session's workspace
// roots (session.add_dir, controller attachment). sxh-daemon wants absolute
// paths on its host: a relative path is resolved against the workspace.
// A refused directory is a warning; the session still starts.
func applyAddDirs(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid string, o *options) {
	if len(o.addDirs) == 0 {
		return
	}
	if !caps.Gate(daemonlink.GateRoots) {
		fmt.Fprintln(os.Stderr, "sxh: warning: --add-dir ignored: needs daemon workspace_roots support (session.add_dir)")
		return
	}
	if err := daemonlink.AttachOnly(ctx, link, sid, daemonlink.RoleController); err != nil {
		fmt.Fprintln(os.Stderr, "sxh: warning: --add-dir ignored:", err)
		return
	}
	ws := firstNonEmpty(o.workspace, ".")
	for _, d := range o.addDirs {
		p := d
		if strings.HasPrefix(p, "~/") {
			if home, err := os.UserHomeDir(); err == nil {
				p = filepath.Join(home, p[2:])
			}
		}
		if !filepath.IsAbs(p) {
			p = filepath.Join(ws, p)
		}
		if abs, err := filepath.Abs(p); err == nil {
			p = abs
		}
		if err := link.Call(ctx, "session.add_dir", map[string]any{"session_id": sid, "path": p}, nil); err != nil {
			if o.print {
				// Claude Code -p says nothing of a folder it cannot add
				// (2.1.358, live, parity runs oddcli/add-dir-missing
				// and add-dir-file).
				o.debug.logf("session", "--add-dir %s: %v", d, err)
				continue
			}
			fmt.Fprintf(os.Stderr, "sxh: warning: --add-dir %s: %v\n", d, err)
		}
	}
}

// restrictedModel recognises session.configure's refusal of a model the
// organization's settings restrict (availableModels): invalid params
// whose data is Claude Code's line `Model "x" is restricted by your
// organization's settings. Using <default> instead.`
func restrictedModel(err error) (string, bool) {
	var rpcErr *daemonlink.RPCError
	if err == nil || !errors.As(err, &rpcErr) || rpcErr.Code != -32602 {
		return "", false
	}
	line, ok := rpcErr.Data.(string)
	if !ok || !strings.HasPrefix(line, "Model ") || !strings.Contains(line, "is restricted by your organization's settings") {
		return "", false
	}
	return line, true
}

// submitFailure is the line for a prompt sxh-daemon did not take. The
// refusal of a session whose settings leave no model to run is the whole
// line, as Claude Code prints it.
func submitFailure(err error) string {
	var rpcErr *daemonlink.RPCError
	if errors.As(err, &rpcErr) && strings.HasPrefix(rpcErr.Message, "sxh can't start: ") {
		return term.Sanitize(rpcErr.Message, term.Prose)
	}
	return "sxh: submit: " + err.Error()
}

// runSetupHooks runs the session's Setup hooks for --init, --init-only
// (trigger init) and --maintenance (trigger maintenance). A hook that
// blocks stops the launch.
func runSetupHooks(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid string, o *options, errw io.Writer) int {
	trigger := ""
	switch {
	case o.initOnly || o.init:
		trigger = "init"
	case o.maintenance:
		trigger = "maintenance"
	default:
		return 0
	}
	if !caps.HasMethod("hooks.run_setup") {
		fmt.Fprintln(errw, "sxh: --init and --maintenance need daemon support (feature setup_hooks)")
		return exitError
	}
	// Print mode writes the hooks' stream lines before its init
	// (headlessRun.run): it reads their events from where the session's
	// events stood before they ran.
	from := int64(-1)
	if o.print {
		snap, err := daemonlink.AttachTail(ctx, link, sid, daemonlink.RoleController, 0)
		if err != nil {
			fmt.Fprintln(errw, "sxh: attach:", err)
			return exitError
		}
		from = snap.Cursor
	} else if err := daemonlink.AttachOnly(ctx, link, sid, daemonlink.RoleController); err != nil {
		fmt.Fprintln(errw, "sxh: attach:", err)
		return exitError
	}
	var res struct {
		Ran      int      `json:"ran"`
		Blocked  bool     `json:"blocked"`
		Reason   string   `json:"reason"`
		Messages []string `json:"messages"`
	}
	if err := link.Call(ctx, "hooks.run_setup", map[string]any{"session_id": sid, "trigger": trigger, "session_start": o.initOnly}, &res); err != nil {
		fmt.Fprintln(errw, "sxh: Setup hooks:", err)
		return exitError
	}
	if o.print {
		// Claude Code 2.1.358 -p writes nothing of a Setup hook on
		// stderr, whether it says something or fails (live, parity runs
		// oddhooks/setup-sys and setup-fail, text and stream-json):
		// stream-json has the hook's two lines.
		// A Setup hook that ends with exit code 2 still stops the run in
		// sxh: Claude Code ignores it and answers the prompt
		// (oddhooks/setup-block), but nobody watches a print run, and
		// the hook's author said stop (docs/differences-from-cc.md).
		res.Messages = nil
		if res.Ran > 0 {
			o.setupFrom, o.setupTrigger = &from, trigger
		}
	}
	for _, m := range res.Messages {
		fmt.Fprintln(errw, term.Sanitize(m, term.Prose))
	}
	if res.Blocked {
		fmt.Fprintln(errw, "Setup hook blocked:", term.Sanitize(res.Reason, term.Prose))
		return exitError
	}
	return 0
}

// resumeIDOfTranscript turns a transcript path given to --resume
// (Claude Code accepts `<session id>.jsonl` files) into its session id:
// the file is named after the session.
func resumeIDOfTranscript(v string) string {
	if strings.HasSuffix(v, ".jsonl") {
		return strings.TrimSuffix(filepath.Base(v), ".jsonl")
	}
	return v
}

// currentBranch is the branch checked out in dir ("" when unknown or
// detached).
func currentBranch(ctx context.Context, dir string) string {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", "-C", dir, "symbolic-ref", "--short", "-q", "HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}
