package extmodule

import (
	"context"
	"errors"
	"time"

	"github.com/sxh-io/sxh/internal/interactions"
	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/tools"
)

// The sign-in prompt at a tool call (Claude Code 2.1.349, D349-03): a
// call to a remote server that needs a sign-in (no grant, or a grant
// the server no longer accepts and that could not be refreshed) asks
// the person, in an interactive session, to sign in now; the browser
// opens on the server's sign-in page, and once the sign-in is done the
// call runs again. Declined, or without a person, the call fails as
// before.
//
// The words are Claude Code 2.1.351's (`Sign in to "`, `" needs you to
// sign in to use this tool. Sign in now?`, "If it doesn't open, run
// /mcp to sign back in; its sign-in screen shows the link."); the
// prompt's layout is inferred from its string table, not captured: it
// would not show offline (docs/cc-parity/captures/cc-2.1.351/tui/NOTES.md
// has the steps to capture it).

// SignInMessage is the question of the sign-in prompt.
func SignInMessage(server string) string {
	return `"` + server + `" needs you to sign in to use this tool. Sign in now?`
}

// needsSignIn reports a call refused for want of a sign-in.
func needsSignIn(err error) bool {
	return err != nil && (errors.Is(err, mcp.ErrNeedsAuth) || mcp.IsAuthRequired(err))
}

// afterCallWait bounds what a finished call waits for its server's
// state (mcp.Pool.AfterCall).
const afterCallWait = 3 * time.Second

// callSignedIn runs the call; when the server needs a sign-in and a
// person signs in at the prompt, it runs it once more.
func (m *Module) callSignedIn(ctx context.Context, t *mcpTool, cc tools.CallContext, ref *callRef, spec mcp.CallSpec) (mcp.CallResult, error) {
	res, err := m.pool.Call(ctx, spec)
	if !needsSignIn(err) || ctx.Err() != nil {
		if ctx.Err() == nil {
			m.pool.AfterCall(ctx, t.workspace, t.server, err, afterCallWait)
		}
		return res, err
	}
	if !m.askSignIn(ctx, t, cc, ref) {
		return res, err
	}
	return m.pool.Call(ctx, spec)
}

// askSignIn asks the person to sign in to t's server and waits for the
// sign-in; it reports whether it succeeded.
func (m *Module) askSignIn(ctx context.Context, t *mcpTool, cc tools.CallContext, ref *callRef) bool {
	im := m.interactionsModule()
	if im == nil || cc.SessionID == "" {
		return false
	}
	if nonInteractive, _, _ := m.headlessOf(ctx, cc.SessionID); nonInteractive {
		return false
	}
	// A sign-in already under way (from /mcp) is the one to finish.
	si, reused, err := m.startSignIn(ctx, t.workspace, t.server, signInTimeout)
	if err != nil {
		return false // not a server that signs in (stdio, no OAuth)
	}
	if ref != nil {
		// The question holds the call in the foreground.
		m.calls.hold(ref, 1)
		defer m.calls.hold(ref, -1)
	}
	out, err := im.Elicit(ctx, interactions.ElicitRequest{
		SessionID: cc.SessionID, TurnID: cc.TurnID, CallID: cc.CallID, Server: t.server, Tool: t.tool.Name,
		Message: SignInMessage(t.server), Mode: "url", URL: si.flow.AuthorizeURL, Purpose: interactions.PurposeSignIn,
	})
	if err != nil || out["action"] != interactions.ActionAccept {
		if !reused {
			si.cancel()
		}
		return false
	}
	wait := time.NewTimer(signInTimeout)
	defer wait.Stop()
	select {
	case <-si.done:
		return si.err == nil
	case <-ctx.Done():
		return false
	case <-wait.C:
		return false
	}
}
