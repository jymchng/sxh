package mcpcli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/mcp"
	"github.com/sxh-io/sxh/internal/version"
)

// authTarget finds the server of "mcp login" and "mcp logout", with
// Claude Code's refusals.
func (e *Env) authTarget(name string) (*view, mcp.Resolved, error) {
	v := e.load()
	if v.rejected[name] {
		return v, mcp.Resolved{}, e.fail(fmt.Sprintf("\"%s\" is from .mcp.json and was rejected. Run `sxh mcp reset-project-choices` to review it again.", name))
	}
	if v.pending[name] {
		return v, mcp.Resolved{}, e.fail(fmt.Sprintf("\"%s\" is from .mcp.json and awaiting approval. Run `sxh` in this directory to review it first.", name))
	}
	s, ok := v.find(name)
	if !ok {
		return v, mcp.Resolved{}, e.fail(notFoundPending(name, v.usable(), len(v.pending) > 0))
	}
	return v, s, nil
}

func oauthCapable(s mcp.Resolved) bool { t := s.Transport(); return t == "http" || t == "sse" }

// staticAuth reports an Authorization header in the definition.
func staticAuth(s mcp.Resolved) bool {
	for k := range s.Headers {
		if strings.EqualFold(k, "Authorization") {
			return true
		}
	}
	return false
}

func (e *Env) forgetGrant(s mcp.Resolved) {
	if e.Tokens != nil {
		_ = e.Tokens.Delete(mcp.TokenKey(s.ServerConfig))
	}
}

func cmdLogout(_ context.Context, p parsed, e *Env) error {
	name := p.args[0]
	_, s, err := e.authTarget(name)
	if err != nil {
		return err
	}
	if !oauthCapable(s) {
		return e.fail(fmt.Sprintf("\"%s\" doesn't use OAuth — there are no stored credentials to clear.", name))
	}
	e.forgetGrant(s)
	again := fmt.Sprintf(" Run `sxh mcp login %s` to authenticate again.", name)
	if staticAuth(s) {
		again = ""
	}
	fmt.Fprintf(e.Stdout, "Signed out of \"%s\".%s\n", name, again)
	return nil
}

func authURLText(browser bool, url string) string {
	lead := "Visit this URL to authorize:"
	if browser {
		lead = "If the browser didn't open, visit:"
	}
	return fmt.Sprintf("%s\n  %s\n", lead, url)
}

func cmdLogin(ctx context.Context, p parsed, e *Env) error {
	name := p.args[0]
	browser := !p.set["no-browser"]
	v, s, err := e.authTarget(name)
	if err != nil {
		return err
	}
	if !oauthCapable(s) {
		return e.fail(fmt.Sprintf("\"%s\" doesn't support OAuth login — it's only available for HTTP and SSE servers.", name))
	}
	if staticAuth(s) {
		return e.fail(fmt.Sprintf("\"%s\" authenticates with the `Authorization` header in its configuration, so there's no separate login. Update that header to change its credentials.", name))
	}
	if e.Tokens == nil {
		return e.fail(fmt.Sprintf("Couldn't complete authentication for \"%s\": no credentials store", name))
	}
	if !e.StdinTTY {
		// Before the stored grant is forgotten: a run without a terminal
		// must not sign the user out (Claude Code 2.1.354, D354-67).
		return e.fail(fmt.Sprintf("Couldn't complete authentication for \"%s\": this isn't an interactive terminal. Re-run in one — e.g. `ssh -t` — and paste the redirect URL when prompted.", name))
	}
	fmt.Fprintf(e.Stdout, "Starting authentication for \"%s\"…\n", name)
	cfg := s.ServerConfig
	if !v.trusted {
		cfg.HeadersHelper = ""
	}
	e.forgetGrant(s)
	pool := mcp.NewPool(mcp.PoolOptions{
		Self:           mcp.ClientInfo{Name: "sxh", Version: version.Version},
		StartupTimeout: e.timeout(), HTTPClient: e.HTTPClient, Tokens: e.Tokens,
	})
	defer pool.Close()
	ws := v.store.Project
	pool.Register(ws, cfg)
	// A first attempt collects the server's 401 challenge (its resource
	// metadata and scopes) for the sign-in.
	if st, _ := pool.Ensure(ctx, ws, name); st.Status == mcp.StatusConnected {
		_, _ = pool.Restart(ctx, ws, name)
	}
	flow, err := pool.Authenticate(ctx, ws, name)
	if err != nil {
		return e.fail(fmt.Sprintf("Couldn't complete authentication for \"%s\": %s", name, strings.TrimPrefix(err.Error(), "mcp: ")))
	}
	defer flow.Close()
	if browser && e.OpenBrowser != nil {
		_ = e.OpenBrowser(flow.AuthorizeURL)
	}
	fmt.Fprint(e.Stdout, authURLText(browser, flow.AuthorizeURL)+"Waiting for authorization… (^C to cancel)\n")
	waitCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	// The prompt for a pasted redirect URL runs beside the wait for the
	// browser's redirect; it writes nothing once the wait is over.
	out := &gatedWriter{w: e.Stdout}
	if e.Stdin != nil {
		go func() {
			const prompt = "Or paste the redirect URL here: "
			fmt.Fprint(out, prompt)
			sc := bufio.NewScanner(e.Stdin)
			for sc.Scan() {
				line := strings.TrimSpace(sc.Text())
				if line != "" && flow.Complete(line) == nil {
					return
				}
				if line != "" {
					fmt.Fprint(out, "That doesn't look like a redirect URL for this sign-in — paste the full address from the browser page this sign-in opened.\n")
				}
				fmt.Fprint(out, prompt)
			}
		}()
	}
	tok, err := flow.Wait(waitCtx)
	out.close()
	if e.Stdin != nil {
		fmt.Fprintln(e.Stdout)
	}
	if err != nil {
		if errors.Is(err, context.Canceled) || ctx.Err() != nil {
			return exitError{130}
		}
		return e.fail(fmt.Sprintf("Couldn't complete authentication for \"%s\": %s", name, strings.TrimPrefix(err.Error(), "mcp: ")))
	}
	if err := e.Tokens.Save(mcp.TokenKey(cfg), tok); err != nil {
		return e.fail(fmt.Sprintf("Couldn't complete authentication for \"%s\": %v", name, err))
	}
	if v.off[name] {
		fmt.Fprintf(e.Stdout, "Authenticated with \"%s\", but it's currently disabled. Enable it in /mcp for its tools to load.\n", name)
		return nil
	}
	fmt.Fprintf(e.Stdout, "Authenticated with \"%s\". Its tools are now available in sxh.\n", name)
	return nil
}

// gatedWriter serializes writes and drops them once closed.
type gatedWriter struct {
	mu     sync.Mutex
	w      io.Writer
	closed bool
}

func (g *gatedWriter) Write(p []byte) (int, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closed {
		return len(p), nil
	}
	return g.w.Write(p)
}

func (g *gatedWriter) close() {
	g.mu.Lock()
	g.closed = true
	g.mu.Unlock()
}
