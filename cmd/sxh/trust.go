package main

import (
	"context"
	"fmt"
	"io"

	"github.com/sxh-io/sxh/internal/tui/app"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// workspaceTrust asks the user to trust the workspace when sxhd needs a
// decision before a session is created there (LAUNCH-05, LAUNCH-06).
// force shows the prompt even when the trust record says otherwise
// (session.create answered -32006). It returns ok=false with the exit
// code to stop with: "No, exit" exits 0.
func workspaceTrust(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, path string, tcaps term.Caps, interactive, force bool, stderr io.Writer) (bool, int) {
	info, need, err := app.TrustNeeded(ctx, link, caps, path)
	if err != nil {
		if !force {
			fmt.Fprintln(stderr, "sxh-tui: warning: workspace.trust.get:", err)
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
	if !interactive {
		fmt.Fprintf(stderr, "sxh-tui: %s is not trusted yet; run sxh-tui there once to review and trust it\n", term.Sanitize(info.Path, term.Inline))
		return false, exitError
	}
	trusted, err := app.RunTrust(ctx, app.TrustOptions{Link: link, Path: info.Path, Term: tcaps}, info)
	if err != nil {
		fmt.Fprintln(stderr, "sxh-tui: trust prompt:", err)
		return false, exitError
	}
	if !trusted {
		return false, exitOK
	}
	return true, exitOK
}

// untrusted reports session.create's "workspace needs a trust decision"
// error (-32006).
func untrusted(err error) bool { return daemonlink.IsCode(err, daemonlink.CodeUntrusted) }
