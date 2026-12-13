package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/mattn/go-isatty"

	"github.com/sxh-io/sxh/internal/envx"
	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// workspaceTrust asks the user to trust the workspace when sxh-daemon needs a
// decision before a session is created there (LAUNCH-05, LAUNCH-06).
// force shows the prompt even when the trust record says otherwise
// (session.create answered -32006). It returns ok=false with the exit
// code to stop with: "No, exit" exits 0.
func workspaceTrust(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, path string, tcaps term.Caps, interactive, force bool, stderr io.Writer) (bool, int) {
	info, need, err := app.TrustNeeded(ctx, link, caps, path)
	if err != nil {
		if !force {
			fmt.Fprintln(stderr, "sxh: warning: workspace.trust.get:", err)
			return true, exitOK
		}
		info.Path = path
	}
	if !need && !force {
		return true, exitOK
	}
	if info.Path == "" {
		info.Path = path
	}
	if !interactive && tcaps.Linear && trustLine != nil {
		// The linear interface (--linear, a screen reader) has no
		// dialogs: the same question on a line, No by default.
		return linearTrust(ctx, link, info, path, tcaps, trustLine(), stderr)
	}
	if !interactive {
		fmt.Fprintf(stderr, "sxh: %s is not trusted yet; run sxh there once to review and trust it\n", term.Sanitize(info.Path, term.Inline))
		return false, exitError
	}
	trusted, err := app.RunTrust(ctx, app.TrustOptions{Link: link, Path: info.Path, Term: tcaps}, info)
	if err != nil {
		fmt.Fprintln(stderr, "sxh: trust prompt:", err)
		return false, exitError
	}
	if !trusted {
		fmt.Fprint(stderr, trustRefused)
		return false, exitOK
	}
	return true, exitOK
}

// demoMode reports Claude Code's demo mode: IS_DEMO (SXH_IS_DEMO) set
// to anything, "0" included. As Claude Code 2.1.346 (live,
// captures/cc-2.1.346/demo-mode): the launch asks for folder trust like
// any other (2.1.341 changed it; 2.1.337 skipped the question), and
// skips the start-up steps after it: the Bypass Permissions warning
// here and the approval of a project's new MCP servers in the terminal
// UI (internal/tui/app openMCPApprovals), which stay unapproved.
func demoMode() bool { return envx.Get("IS_DEMO") != "" }

// trustRefused is what Claude Code 2.1.341 writes to standard error
// after "No, exit" or Esc (live, captures/cc-2.1.341/slash-mz/cc-trust-*), with
// sxh's name; the exit status is 0.
const trustRefused = "\nsxh didn't start because this folder isn't trusted.\nRun sxh again and choose Yes, or run it in another folder.\n"

// trustLine returns where the linear interface reads the trust answer
// from: the terminal, or nil when standard input is not one (then nobody
// can answer and the launch stops with "not trusted yet").
var trustLine = func() io.Reader {
	if isatty.IsTerminal(os.Stdin.Fd()) || isatty.IsCygwinTerminal(os.Stdin.Fd()) {
		return os.Stdin
	}
	return nil
}

// linearTrust asks the trust question on a line. Only "y" or "yes"
// trusts; anything else, or the end of input, is "No, exit". The answer
// is read one byte at a time so nothing after the line is consumed.
func linearTrust(ctx context.Context, link daemonlink.Link, info dialogs.TrustInfo, path string, tcaps term.Caps, in io.Reader, out io.Writer) (bool, int) {
	if in == nil {
		fmt.Fprintf(out, "sxh: %s is not trusted yet; run sxh there once to review and trust it\n", term.Sanitize(info.Path, term.Inline))
		return false, exitError
	}
	for _, p := range dialogs.TrustText(info, tcaps.Home) {
		fmt.Fprintln(out, p)
	}
	switch {
	case info.InheritedRules():
		fmt.Fprint(out, "Trust this folder and apply its permissions? Type yes to trust it, or press Enter to continue without them: ")
	case info.OffersContinue():
		fmt.Fprint(out, "Trust the repository? Type yes to trust it, or press Enter to continue without trusting it: ")
	case info.AsksRepository():
		fmt.Fprint(out, "Trust this folder and its repository? Type yes to trust them, or press Enter to exit: ")
	default:
		fmt.Fprint(out, "Trust this folder? Type yes to trust it, or press Enter to exit: ")
	}
	var line []byte
	for b := make([]byte, 1); len(line) < 64; {
		n, err := in.Read(b)
		if n == 1 && b[0] == '\n' {
			break
		}
		if n == 1 {
			line = append(line, b[0])
		}
		if err != nil {
			break
		}
	}
	switch strings.ToLower(strings.TrimSpace(string(line))) {
	case "y", "yes":
	default:
		if info.Continues() {
			return true, exitOK // the folder is trusted; nothing is recorded
		}
		fmt.Fprint(out, trustRefused)
		return false, exitOK
	}
	if info.Home {
		// The home folder: Yes lasts for this run, nothing is recorded.
		if a, ok := link.(interface{ AllowUntrusted(path string) }); ok {
			a.AllowUntrusted(info.Path)
			a.AllowUntrusted(path)
		}
		return true, exitOK
	}
	sctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := link.Call(sctx, "workspace.trust.set", map[string]any{"path": info.TrustPath(), "trusted": true}, nil); err != nil {
		fmt.Fprintln(out, "sxh: workspace.trust.set failed:", err)
		return false, exitError
	}
	return true, exitOK
}

// untrusted reports session.create's "workspace needs a trust decision"
// error (-32006).
func untrusted(err error) bool { return daemonlink.IsCode(err, daemonlink.CodeUntrusted) }
