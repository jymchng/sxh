package main

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/sxh-io/sxh/internal/cli"
	"github.com/sxh-io/sxh/internal/runtimedir"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// bgPrintConflict is Claude Code's refusal of --bg with --print.
const bgPrintConflict = "--bg and --print conflict: --print never starts the interactive session that `sxh agents` attaches to, so the job would be unattachable. The prompt is the positional — drop --print: `sxh --bg '<task>'`."

// background runs `sxh --bg [prompt]` (Claude Code's background
// session): the session is created (or resumed with -r/-c) in
// sxh-daemon, gets the launch flags, the prompt is submitted, and sxh
// prints the short id the background commands take and returns. Every
// sxh session lives in sxh-daemon, so a background session is an
// ordinary one nobody is attached to.
func background(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, o *options, workspace string, stdout, stderr io.Writer) int {
	if o.bgExec != nil {
		return backgroundExec(ctx, link, caps, o, workspace, stdout, stderr)
	}
	if o.bgStartError != "" {
		return backgroundStartFailed(ctx, link, caps, o, workspace, stdout, stderr)
	}
	sel := selection{cont: o.cont, resume: o.resume.set, id: o.resume.val, name: o.name, workspace: workspace,
		fork: o.forkSession, worktree: o.worktree.set, worktreeName: o.worktree.val, gate: caps.Gate, untrustedOK: o.ignoreTrust, sessionID: o.sessionID}
	if sel.resume && sel.id == "" {
		fmt.Fprintln(stderr, "Error: --bg with --resume needs a session ID: `sxh --bg --resume <session-id> '<task>'`.")
		return exitError
	}
	sid, code, err := selectSession(ctx, link, sel, nil, stderr)
	if untrusted(err) {
		fmt.Fprintf(stderr, "Workspace not trusted. Run `sxh` in %s once and accept the trust prompt, then retry.\n", workspace)
		return exitError
	}
	if err != nil {
		fmt.Fprintln(stderr, "sxh:", err)
		return code
	}
	// The settings first: --managed-settings and --settings can
	// restrict the model --model names.
	if code := applySettingsFlags(ctx, link, caps, sid, o, stderr); code != 0 {
		return code
	}
	if code := applySessionFlags(ctx, link, caps, sid, o); code != 0 {
		return code
	}
	// Code Mode is not offered to background jobs (CODEMODE-01).
	_, _ = codeModeStart(ctx, link, caps, sid, false, true, nil, stderr)
	// Session config background drives the worktree.bgIsolation guard
	// (feature session_background); an older daemon goes without it.
	if caps.Features["session_background"] {
		if _, err := link.Configure(ctx, sid, map[string]any{"background": "true"}); err != nil {
			fmt.Fprintln(stderr, "sxh: --bg:", err)
			return exitError
		}
	}
	if err := daemonlink.AttachOnly(ctx, link, sid, daemonlink.RoleController); err != nil {
		fmt.Fprintln(stderr, "sxh: attach:", err)
		return exitError
	}
	defer func() { _ = link.Detach(context.Background(), sid) }()
	// Marked as a background session: `sxh agents` lists it until
	// `sxh rm`. It reads its task until the daemon has a name for it from
	// the model, as in Claude Code, unless -n named it: name_source ""
	// says that the task is not the user's name for it.
	prompt := strings.TrimSpace(strings.Join(o.args, " "))
	meta := map[string]string{cli.MetaBackground: cli.BackgroundRunning}
	upd := map[string]any{"session_id": sid, "metadata": meta}
	if o.name == "" && prompt != "" && !o.resume.set && !o.cont {
		upd["name"], meta["name_source"] = firstLine(prompt), ""
	}
	if err := link.Call(ctx, "session.update", upd, nil); err != nil {
		o.debug.logf("session", "--bg: session.update: %v", err)
	}
	if prompt != "" {
		if _, err := link.Submit(ctx, sid, prompt, daemonlink.SubmitOptions{IdempotencyKey: newKey()}); err != nil {
			fmt.Fprintln(stderr, submitFailure(err))
			return exitError
		}
	}
	fmt.Fprint(stdout, backgroundedLines(runtimedir.SessionShort(sid), prompt == ""))
	return exitOK
}

// idleSuffix follows the id when --bg was given no prompt (Claude Code
// 2.1.346: `backgrounded · <id> (idle — send a prompt to start)`).
const idleSuffix = " (idle — send a prompt to start)"

// backgroundedLines is backgroundedText for a session `sxh --bg`
// started; idle: it was given no prompt.
func backgroundedLines(short string, idle bool) string {
	text := backgroundedText(short)
	if idle {
		head, rest, _ := strings.Cut(text, "\n")
		text = head + idleSuffix + "\n" + rest
	}
	return text
}

// backgroundedText is what --bg prints, Claude Code's lines.
func backgroundedText(short string, label ...string) string {
	rows := [][2]string{
		{"sxh agents", "list sessions"},
		{"sxh attach " + short, "open in this terminal"},
		{"sxh logs " + short, "show recent output"},
		{"sxh stop " + short, "stop this session"},
	}
	width := 0
	for _, r := range rows {
		width = max(width, len(r[0]))
	}
	var b strings.Builder
	// A shell job has its name or its command after the id (--exec).
	head := "backgrounded · " + short
	if len(label) > 0 && label[0] != "" {
		head += " · " + label[0]
	}
	b.WriteString(head + "\n")
	for _, r := range rows {
		fmt.Fprintf(&b, "  %-*s%s\n", width+4, r[0], r[1])
	}
	return b.String()
}
