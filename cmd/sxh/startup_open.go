package main

import (
	"context"
	"os"

	"github.com/sxh-io/sxh/internal/shellenv"
	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// Start-up in two session.open requests (PERF-BOOT-10, -12, -13;
// internal/tui/daemonlink/open.go). The launch code below them runs as
// before: its calls take the answers the opens brought, so every
// message, dialog and decision is where it was; a daemon without
// session.open gets the calls one by one.
//
//  1. openFacts, right after the dial: the capabilities, and as reads
//     the facts the launch reads before it picks the session (the
//     settings values, the model list of the first-run check, the
//     workspace's trust, the launch environment's allow-list, and for
//     -c/-r the session list).
//  2. openSession, once the questions before the session are answered:
//     the session's steps (create, the launch environment, Code Mode,
//     the attach, the tail snapshot, the settings with the session, the
//     hooks' start-up reports) and the hooks' start-up reads, which
//     come after the answer as notifications so the first frame waits
//     for none of them.

// openFacts sends the first session.open. It reports whether the daemon
// has session.open.
func openFacts(ctx context.Context, link *daemonlink.Client, o *options, workspace string) bool {
	reads := []daemonlink.OpenCall{
		{Method: "settings.get", Params: map[string]any{"workspace_path": workspace}, View: "values"}, // prefStore(...).Load
		{Method: "model.list", Params: map[string]any{}},                                              // firstRun
		{Method: "workspace.trust.get", Params: map[string]any{"path": workspace}},                    // app.TrustNeeded
		{Method: "shell.status", Params: map[string]any{}},                                            // daemonlink.ApplyLaunchEnv
	}
	if o.cont || o.resume.set {
		reads = append(reads, daemonlink.OpenCall{Method: "session.list", Params: map[string]any{"limit": 1000}}) // workspaceSessions, findSession
		if o.resume.val != "" {
			reads = append(reads, daemonlink.OpenCall{Method: "session.get", Params: map[string]any{"session_id": resumeIDOfTranscript(o.resume.val)}})
		}
	}
	_, err := link.Open(ctx, daemonlink.OpenRequest{
		Steps: []daemonlink.OpenCall{{Method: "runtime.capabilities", Params: map[string]any{}}},
		Reads: reads,
	})
	return err == nil
}

// sessionPlan is what the launch will do with its session, as far as
// the second session.open needs to know it.
type sessionPlan struct {
	sid         string // the session, "" when the launch creates it
	create      bool   // a new session (CreateSession in chooseSession)
	name        string
	workspace   string
	config      bool // the configuration steps make no calls but the launch environment's (configCallsNone)
	interactive bool // codeModeStart's interactive
	ask         bool // codeModeStart has a person to ask
	attach      bool // the TUI attaches with AttachTail (not linear, not tmux)
	role        daemonlink.Role
}

// openSession sends the second session.open: the steps the launch code
// is about to send, then the start-up reads of the TUI's hooks. A step
// is planned only when every call before it is known, so the steps the
// daemon runs are the launch's, in its order.
func openSession(ctx context.Context, link *daemonlink.Client, caps daemonlink.Capabilities, o *options, p sessionPlan) {
	sid := p.sid
	if p.create {
		sid = daemonlink.SessionPlaceholder
	}
	var steps []daemonlink.OpenCall
	if p.create {
		steps = append(steps, link.CreateStep(daemonlink.UserNamed(ctx, p.name != ""), p.name, p.workspace))
	}
	planned := p.config
	if planned {
		env, ok := launchEnvSteps(ctx, link, caps, o, sid)
		planned = ok
		steps = append(steps, env...)
	}
	if planned && caps.Features["code_mode"] {
		c := daemonlink.OpenCall{Method: "session.code_mode", Params: map[string]any{
			"session_id": sid, "env": codeModeEnv(), "interactive": p.interactive && p.ask, "background": false}}
		if p.ask {
			// The opt-in is asked before anything else is done.
			c.StopIf = map[string]any{"state": "opt_in"}
		}
		steps = append(steps, c)
	}
	if !planned && p.create {
		// The configuration calls go one by one after the create: the
		// rest waits for them (openAttach).
		_, _ = link.Open(ctx, daemonlink.OpenRequest{Steps: steps})
		return
	}
	if !p.attach {
		if len(steps) > 0 {
			_, _ = link.Open(ctx, daemonlink.OpenRequest{SessionID: p.sid, Steps: steps})
		}
		return
	}
	openAttachSteps(ctx, link, caps, o, p, sid, steps)
}

// openAttach sends, right before the TUI attaches, the session.open of a
// launch whose configuration went call by call: the attach, the
// snapshot, the settings and the hooks' start-up calls.
func openAttach(ctx context.Context, link *daemonlink.Client, caps daemonlink.Capabilities, o *options, sid string) {
	openAttachSteps(ctx, link, caps, o, sessionPlan{sid: sid, role: daemonlink.Role(o.role)}, sid, nil)
}

func openAttachSteps(ctx context.Context, link *daemonlink.Client, caps daemonlink.Capabilities, o *options, p sessionPlan, sid string, steps []daemonlink.OpenCall) {
	steps = append(steps, link.AttachSteps(daemonlink.LoadMods(ctx), sid, p.role, 0)...)
	// store.SetSession(sid); store.Load: the preferences with the session.
	steps = append(steps, daemonlink.OpenCall{Method: "settings.get", Params: map[string]any{"session_id": sid}, View: "values"})
	steps = append(steps, app.StartupSteps(caps)...)
	req := daemonlink.OpenRequest{Steps: steps, Reads: app.StartupReads(caps, p.role, true)}
	if sid != daemonlink.SessionPlaceholder {
		req.SessionID = sid
	}
	_, _ = link.Open(ctx, req)
}

// launchEnvSteps are the calls daemonlink.ApplyLaunchEnv makes for this
// launch (applyLaunchEnv), from the allow-list the first open brought.
// ok is false when they cannot be known (no allow-list in hand).
func launchEnvSteps(ctx context.Context, link *daemonlink.Client, caps daemonlink.Capabilities, o *options, sid string) ([]daemonlink.OpenCall, bool) {
	if o.noShellEnv || o.role != string(daemonlink.RoleApprover) || !caps.Features["shell_launch_env"] || !caps.HasMethod("session.env.set") {
		return nil, true
	}
	var st struct {
		EnvAllow []string `json:"env_allow"`
	}
	if !link.PeekRead(ctx, "shell.status", map[string]any{}, &st) {
		return nil, false
	}
	env := shellenv.LaunchEnvFor(os.Environ(), st.EnvAllow)
	return []daemonlink.OpenCall{
		{Method: "session.attach", Params: map[string]any{"session_id": sid, "client_id": link.ClientID(), "role": string(daemonlink.RoleApprover)}},
		{Method: "session.env.set", Params: map[string]any{"session_id": sid, "env": env}},
	}, true
}

// configCallsNone reports that the configuration steps of the launch
// (applySettingsFlags, applySessionFlags but its launch environment,
// applyResumeAt, the reply prompt) send nothing for these options, so
// what follows them can be planned.
func configCallsNone(o *options, caps daemonlink.Capabilities, newSession bool) bool {
	f := &o.launchFlags
	lf := *f
	lf.cliRules = caps.Features["cli_permission_rules"]
	if changes, err := o.settingsFlags.changesWith(&lf, newSession, os.Getenv); err != nil || len(changes) > 0 {
		return false
	}
	if o.model != "" || o.permMode != "" || o.skipPerms || o.allowSkip || o.effort != "" {
		return false
	}
	if len(f.needs()) > 0 || len(f.sessionConfig(0)) > 0 || f.autocompact != "" || f.inheritMode != "" {
		return false
	}
	if len(o.addDirs) > 0 || f.init || f.initOnly || f.maintenance {
		return false
	}
	if o.name != "" && (o.cont || o.resume.set) {
		return false
	}
	if o.rewindFiles != "" || o.resumeAt != "" || o.resumeDrops != "" || (len(o.args) == 0 && o.replyOnResume && (o.resume.set || o.cont)) {
		return false
	}
	return true
}

// pendingAttach reports that a session.open already holds the TUI's
// attach.
func pendingAttach(link *daemonlink.Client) bool {
	steps, _ := link.PendingPrimes()
	for _, m := range steps {
		if m == "session.snapshot" {
			return true
		}
	}
	return false
}

// featureSessionOpen is the daemon feature of session.open.
const featureSessionOpen = "session_open"

// openRun sends, before a print run's model check, the session.open of
// what the run asks first: model.list (warnUnknownModel) and the attach
// with the tail snapshot (headlessRun.run).
func openRun(ctx context.Context, link *daemonlink.Client, r headlessRun) {
	role := daemonlink.RoleController
	if r.denyPrompts {
		role = daemonlink.RoleApprover
	}
	steps := []daemonlink.OpenCall{{Method: "model.list", Params: map[string]any{"session_id": r.sid}}}
	steps = append(steps, link.AttachSteps(ctx, r.sid, role, 0)...)
	_, _ = link.Open(ctx, daemonlink.OpenRequest{SessionID: r.sid, Steps: steps})
}
