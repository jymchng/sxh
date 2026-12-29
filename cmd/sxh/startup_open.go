package main

import (
	"context"
	"os"
	"strconv"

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
		{Method: "workspace.imports.get", Params: map[string]any{"path": workspace}},                  // app.ExternalImportsNeeded
		{Method: "shell.status", Params: map[string]any{}, KeepOnWrite: true},                         // daemonlink.ApplyLaunchEnv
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
	cfg, ok := configSteps(ctx, link, caps, o, sid, p.create)
	if !ok {
		if p.create {
			// The configuration calls go one by one after the create;
			// the attach and the rest come with openAttach.
			_, _ = link.Open(ctx, daemonlink.OpenRequest{Steps: steps})
		}
		return
	}
	steps = append(steps, cfg...)
	if caps.Features["code_mode"] {
		c := daemonlink.OpenCall{Method: "session.code_mode", Params: map[string]any{
			"session_id": sid, "env": codeModeEnv(), "interactive": p.interactive && p.ask, "background": false}}
		if p.ask {
			// The opt-in is asked before anything else is done.
			c.StopIf = map[string]any{"state": "opt_in"}
		}
		steps = append(steps, c)
	}
	if !p.attach || !resumeCallsNone(o) {
		req := daemonlink.OpenRequest{Steps: steps}
		if !p.create {
			req.SessionID = sid
		}
		if len(steps) > 0 {
			_, _ = link.Open(ctx, req)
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
		KeyEnv   []string `json:"key_env"`
	}
	if !link.PeekRead(ctx, "shell.status", map[string]any{}, &st) {
		return nil, false
	}
	environ := os.Environ()
	env := shellenv.LaunchEnvFor(environ, st.EnvAllow)
	steps := []daemonlink.OpenCall{
		{Method: "session.attach", Params: map[string]any{"session_id": sid, "client_id": link.ClientID(), "role": string(daemonlink.RoleApprover)}},
		{Method: "session.env.set", Params: map[string]any{"session_id": sid, "env": env}},
	}
	if params, ok := daemonlink.SessionKeysParams(caps, sid, environ, st.KeyEnv); ok {
		// A refusal (a detached client) does not end the launch's steps.
		steps = append(steps, daemonlink.OpenCall{Method: "session.keys.set", Params: params, Optional: true})
	}
	return steps, true
}

// configSteps are the calls the configuration steps of a launch send
// (applySettingsFlags, applySessionFlags) for these options, worked out
// with the same functions; ok is false when they cannot be known before
// they run (a call whose params depend on an earlier answer, or one that
// may fail over to another call).
func configSteps(ctx context.Context, link *daemonlink.Client, caps daemonlink.Capabilities, o *options, sid string, newSession bool) ([]daemonlink.OpenCall, bool) {
	var steps []daemonlink.OpenCall
	held := daemonlink.Role("")
	attachOnly := func(role daemonlink.Role) { // daemonlink.AttachOnly
		if held != role {
			steps = append(steps, link.AttachSteps(ctx, sid, role, 0)[0])
			held = role
		}
	}
	configure := func(changes map[string]any) { // link.Configure
		params := map[string]any{"session_id": sid}
		for k, v := range changes {
			params[k] = v
		}
		steps = append(steps, daemonlink.OpenCall{Method: "session.configure", Params: params})
	}
	// applySettingsFlags.
	f := &o.launchFlags
	lf := *f
	lf.cliRules = caps.Features["cli_permission_rules"]
	changes, err := o.settingsFlags.changesWith(&lf, newSession, os.Getenv)
	if err != nil {
		return nil, false
	}
	if len(changes) > 0 {
		if !caps.Gate(daemonlink.GateProfiles) || o.settings != "" {
			return nil, false // refused, or --settings may be retried without itself
		}
		attachOnly(daemonlink.RoleApprover)
		configure(changes)
	}
	// applySessionFlags.
	if o.model != "" || o.permMode != "" || o.skipPerms || o.allowSkip || o.effort != "" {
		return nil, false
	}
	for _, feature := range f.needs() {
		if !caps.Gate(daemonlink.Gate(feature)) {
			return nil, false
		}
	}
	if f.autocompact != "" || f.inheritMode != "" || f.proactivity == "ask" || f.proactivity == "proactive" {
		return nil, false // the level chooses the mode (applySessionFlags)
	}
	f.personFeature, f.restrictFeature = caps.Features["plugin_dirs_person"], caps.Features["restrict_personal_config"]
	f.denyFeature = caps.Features["deny_prompts_setting"]
	if lc := f.sessionConfig(0); len(lc) > 0 { // applyLaunchConfig
		attachOnly(launchConfigRole(o, lc))
		configure(lc)
	}
	if len(o.addDirs) > 0 || f.init || f.initOnly || f.maintenance {
		return nil, false
	}
	env, ok := launchEnvSteps(ctx, link, caps, o, sid)
	if !ok {
		return nil, false
	}
	steps = append(steps, env...)
	if o.name != "" && (o.cont || o.resume.set) {
		return nil, false
	}
	return steps, true
}

// resumeCallsNone reports that applyResumeAt and the reply prompt send
// nothing for these options.
func resumeCallsNone(o *options) bool {
	return o.rewindFiles == "" && o.resumeAt == "" && o.resumeDrops == "" && !(len(o.args) == 0 && o.replyOnResume && (o.resume.set || o.cont))
}

// openPrint sends the session.open of a print run that creates its
// session (headless): the create, the configuration, Code Mode, the run's
// limits, the model check and the run's attach with its tail snapshot,
// in the order headless sends them. It reports whether it planned the
// run's attach.
func openPrint(ctx context.Context, link *daemonlink.Client, caps daemonlink.Capabilities, o *options, workspace string, streamIn bool, denyPrompts bool) bool {
	if o.cont || o.resume.set || o.worktree.set || o.fromPR.set || streamIn || o.promptTool != "" || !resumeCallsNone(o) {
		return false
	}
	steps := []daemonlink.OpenCall{link.CreateStep(daemonlink.UserNamed(ctx, o.name != ""), o.name, workspace)}
	sid := daemonlink.SessionPlaceholder
	cfg, ok := configSteps(ctx, link, caps, o, sid, true)
	if !ok {
		_, _ = link.Open(ctx, daemonlink.OpenRequest{Steps: steps})
		return false
	}
	steps = append(steps, cfg...)
	if caps.Features["code_mode"] {
		steps = append(steps, daemonlink.OpenCall{Method: "session.code_mode", Params: map[string]any{
			"session_id": sid, "env": codeModeEnv(), "interactive": false, "background": false}})
	}
	if o.maxBudget > 0 && caps.Features["agent_max_budget"] {
		steps = append(steps, daemonlink.OpenCall{Method: "session.configure", Params: map[string]any{
			"session_id": sid, "max_budget_usd": strconv.FormatFloat(o.maxBudget, 'f', -1, 64)}})
	}
	if caps.Features["process_deadline"] {
		steps = append(steps, daemonlink.OpenCall{Method: "session.configure", Params: map[string]any{"session_id": sid, "print_single_shot": "true"}})
	}
	role := daemonlink.RoleController
	if denyPrompts {
		role = daemonlink.RoleApprover
	}
	steps = append(steps, daemonlink.OpenCall{Method: "model.list", Params: map[string]any{"session_id": sid}})
	steps = append(steps, link.AttachSteps(ctx, sid, role, 0)...)
	_, err := link.Open(ctx, daemonlink.OpenRequest{Steps: steps})
	return err == nil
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
