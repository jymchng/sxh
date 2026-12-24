package config

import (
	"fmt"
	"net"
	"net/url"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// Remotes configures the remote sxh daemons that run the agents the
// Agent tool launches with isolation: "remote" (REMOTE-01..14;
// docs/configuration.md "Remote agents"). Claude Code runs such an agent
// in Anthropic's cloud; sxh runs it on another sxh-daemon, in a worktree
// of a checkout of the same repository, and hands the work back through
// a branch of a git remote both machines reach.
//
//	"remotes": {
//	  "default": "build",
//	  "registry": {
//	    "build": {
//	      "url": "ws://127.0.0.1:7601/ws",
//	      "token_env": "SXH_BUILD_TOKEN",
//	      "workspace": "/home/me/src/project",
//	      "git_remote": "origin"
//	    }
//	  }
//	}
type Remotes struct {
	// Default names the remote "remote" isolation uses. Empty: the only
	// configured remote, if there is exactly one.
	Default string `json:"default,omitempty"`
	// Registry holds the remotes by name.
	Registry map[string]Remote `json:"registry,omitempty"`
	// BlockedAfter is how long a remote agent may wait on an approval
	// or a question nobody answers before its task is reported blocked
	// (0 = 2m; Claude Code: a cloud session waiting on input).
	BlockedAfter Duration `json:"blocked_after,omitempty"`
	// LostAfter is how long the remote daemon may stay unreachable
	// before a remote agent's task fails (0 = 30m).
	LostAfter Duration `json:"lost_after,omitempty"`
}

// Blocked is BlockedAfter with its default.
func (r Remotes) Blocked() time.Duration {
	if r.BlockedAfter > 0 {
		return r.BlockedAfter.D()
	}
	return 2 * time.Minute
}

// Lost is LostAfter with its default.
func (r Remotes) Lost() time.Duration {
	if r.LostAfter > 0 {
		return r.LostAfter.D()
	}
	return 30 * time.Minute
}

// Remote is one remote sxh daemon.
type Remote struct {
	// URL is the remote daemon's HTTP or WebSocket transport:
	// "ws://host:port/ws", "wss://…", or "http(s)://host:port" (the
	// WebSocket endpoint /ws is used). Plain ws:// and http:// are
	// accepted only for a loopback host (an SSH tunnel, the
	// recommended setup) unless InsecureTransport is set.
	URL string `json:"url"`
	// TokenEnv names the environment variable of the local daemon that
	// holds the bearer token of the remote daemon (one of its
	// auth.tokens, role approver or admin, so the local session can
	// answer the agent's permission prompts; with controller the agent
	// runs and its prompts stay with the remote daemon).
	TokenEnv string `json:"token_env,omitempty"`
	// TokenHelper is a shell command that prints the token on stdout
	// (a password manager, a secret store). Tokens are never written in
	// this file.
	TokenHelper string `json:"token_helper,omitempty"`
	// Workspace is the absolute path, on the remote machine, of a
	// checkout of the repository: the remote agent's worktree is made
	// from it.
	Workspace string `json:"workspace"`
	// GitRemote is the name of the git remote both checkouts reach
	// ("" = origin): the agent's base commit is pushed to it and the
	// agent's branch comes back through it.
	GitRemote string `json:"git_remote,omitempty"`
	// InsecureTransport allows ws:// or http:// to a host that is not
	// loopback (a trusted private network). The token then travels in
	// clear text.
	InsecureTransport bool `json:"insecure_transport,omitempty"`
}

// remoteNameRE bounds remote names.
var remoteNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)

// gitRemoteRE bounds git remote names (no option-like or path-like
// values reach git).
var gitRemoteRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,99}$`)

func init() { RegisterValidator("remotes", func(c *Config) error { return c.Remotes.validate() }) }

func (r Remotes) validate() error {
	if r.BlockedAfter < 0 || r.LostAfter < 0 {
		return fmt.Errorf("config: remotes.blocked_after and remotes.lost_after must not be negative")
	}
	for name, rm := range r.Registry {
		if !remoteNameRE.MatchString(name) {
			return fmt.Errorf("config: remotes.registry: invalid remote name %q", name)
		}
		if err := rm.validate(); err != nil {
			return fmt.Errorf("config: remotes.registry.%s: %w", name, err)
		}
	}
	if r.Default != "" {
		if _, ok := r.Registry[r.Default]; !ok {
			return fmt.Errorf("config: remotes.default %q names no configured remote", r.Default)
		}
	}
	return nil
}

func (rm Remote) validate() error {
	if _, err := rm.WebSocketURL(); err != nil {
		return err
	}
	if rm.TokenEnv != "" && rm.TokenHelper != "" {
		return fmt.Errorf("set token_env or token_helper, not both")
	}
	if rm.TokenEnv != "" && !regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`).MatchString(rm.TokenEnv) {
		return fmt.Errorf("token_env %q is not a variable name", rm.TokenEnv)
	}
	if strings.TrimSpace(rm.Workspace) == "" || !filepath.IsAbs(rm.Workspace) {
		return fmt.Errorf("workspace must be the absolute path of the repository checkout on the remote machine")
	}
	if rm.GitRemote != "" && !gitRemoteRE.MatchString(rm.GitRemote) {
		return fmt.Errorf("git_remote %q is not a git remote name", rm.GitRemote)
	}
	return nil
}

// GitRemoteName is the git remote of the remote ("origin" by default).
func (rm Remote) GitRemoteName() string {
	if rm.GitRemote == "" {
		return "origin"
	}
	return rm.GitRemote
}

// WebSocketURL is the remote daemon's WebSocket endpoint, checked:
// http(s) becomes ws(s), an empty path becomes /ws, and a clear-text
// scheme needs a loopback host or InsecureTransport.
func (rm Remote) WebSocketURL() (string, error) {
	raw := strings.TrimSpace(rm.URL)
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "", fmt.Errorf("url %q is not an http(s):// or ws(s):// URL", rm.URL)
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		return "", fmt.Errorf("url %q: scheme must be ws, wss, http or https", rm.URL)
	}
	if u.User != nil {
		return "", fmt.Errorf("url %q must not carry credentials: use token_env or token_helper", rm.URL)
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = "/ws"
	}
	if u.Scheme == "ws" && !rm.InsecureTransport && !loopbackHost(u.Hostname()) {
		return "", fmt.Errorf("url %q sends the token in clear text to a host that is not loopback: use wss:// (a TLS proxy), an SSH tunnel to 127.0.0.1, or set insecure_transport", rm.URL)
	}
	return u.String(), nil
}

func loopbackHost(h string) bool {
	if strings.EqualFold(h, "localhost") {
		return true
	}
	ip := net.ParseIP(h)
	return ip != nil && ip.IsLoopback()
}

// Pick returns the remote "remote" isolation uses: Default, else the
// only configured one. ok=false when none (or several without a
// default) is configured.
func (r Remotes) Pick() (name string, rm Remote, ok bool) {
	if r.Default != "" {
		rm, ok = r.Registry[r.Default]
		return r.Default, rm, ok
	}
	if len(r.Registry) != 1 {
		return "", Remote{}, false
	}
	for n, v := range r.Registry {
		return n, v, true
	}
	return "", Remote{}, false
}

// Names lists the configured remotes, sorted.
func (r Remotes) Names() []string {
	out := make([]string, 0, len(r.Registry))
	for n := range r.Registry {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}
