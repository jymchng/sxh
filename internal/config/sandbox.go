package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/sxh-io/sxh/internal/sandbox"
)

// Sandbox configures the command sandbox (docs/protocol/sandbox.md). The
// keys follow Claude Code's sandbox settings in snake_case:
// autoAllowBashIfSandboxed is auto_allow, allowUnsandboxedCommands is
// allow_unsandboxed_commands, excludedCommands is excluded_commands,
// network.allowedDomains is network.allowed_domains.
type Sandbox struct {
	// Enabled runs the model's shell commands inside the sandbox.
	Enabled bool `json:"enabled"`
	// FailIfUnavailable refuses shell commands when the sandbox is
	// enabled but cannot start (missing bwrap, unsupported platform).
	// Default false: commands then run unsandboxed and sandbox.status
	// says why.
	FailIfUnavailable bool `json:"fail_if_unavailable,omitempty"`
	// AutoAllow approves a command that will run inside the sandbox
	// without a permission prompt, unless a deny rule, an ask rule that
	// names the command, or a protected-path check stops it.
	AutoAllow bool `json:"auto_allow"`
	// AllowUnsandboxedCommands lets the model take one command out of
	// the sandbox with dangerously_disable_sandbox; such a call always
	// asks. Default true. When false the parameter is ignored.
	AllowUnsandboxedCommands *bool `json:"allow_unsandboxed_commands,omitempty"`
	// ExcludedCommands are command patterns (shell permission-rule
	// syntax, e.g. "docker *") that run outside the sandbox. They still
	// go through the permission flow.
	ExcludedCommands []string          `json:"excluded_commands"`
	Network          SandboxNetwork    `json:"network"`
	Filesystem       SandboxFilesystem `json:"filesystem"`
	// BwrapPath is the bubblewrap binary (Linux). Empty uses the
	// system's (/usr/bin/bwrap and the like, whatever PATH says). Only
	// the managed settings set it (ManagedBwrapPath).
	BwrapPath string `json:"bwrap_path,omitempty"`
	// IgnoreViolations leaves sandbox violations out of a command's
	// result: command patterns ("*" for every command; else text the
	// command contains) to the texts (paths, hosts) whose violations are
	// not reported.
	IgnoreViolations map[string][]string `json:"ignore_violations,omitempty"`
	// EnableWeakerNestedSandbox (Linux) runs without a fresh /proc mount,
	// for hosts such as unprivileged containers that cannot create one.
	// The host's /proc stays readable by sandboxed commands.
	EnableWeakerNestedSandbox bool `json:"enable_weaker_nested_sandbox,omitempty"`
	// AllowNestedUserNamespaces (Linux) lets sandboxed commands create
	// user namespaces of their own (Chromium's sandbox, a nested bwrap).
	AllowNestedUserNamespaces bool `json:"allow_nested_user_namespaces,omitempty"`
	// EnableWeakerNetworkIsolation (macOS) allows com.apple.trustd.agent,
	// which Go programs need to verify TLS certificates.
	EnableWeakerNetworkIsolation bool `json:"enable_weaker_network_isolation,omitempty"`
	// AllowAppleEvents (macOS) lets sandboxed commands send Apple Events
	// (open, osascript).
	AllowAppleEvents bool `json:"allow_apple_events,omitempty"`
	// AllowManagedExcludedCommandsOnly counts only the excluded commands
	// of the managed settings (and of the daemon's configuration).
	AllowManagedExcludedCommandsOnly bool `json:"allow_managed_excluded_commands_only,omitempty"`
	// Credentials are files and environment variables sandboxed commands
	// must not see. It is read from the settings files only.
	Credentials SandboxCredentials `json:"-"`
}

// SandboxCredentials is the "sandbox.credentials" object of a settings
// file (Claude Code's key names).
type SandboxCredentials struct {
	// Preset is "standard" (the default: sandboxed commands cannot read
	// the known credential stores, CredentialStores) or "none" (Claude
	// Code 2.1.341). Another value is read as "standard".
	Preset  string                  `json:"preset,omitempty"`
	Files   []SandboxCredentialFile `json:"files,omitempty"`
	EnvVars []SandboxCredentialEnv  `json:"envVars,omitempty"`
}

// HidesStores reports whether the known credential stores are hidden
// from sandboxed commands: preset "standard", the default.
func (c SandboxCredentials) HidesStores() bool { return c.Preset != "none" }

// CredentialStores are the known credential stores of Claude Code
// 2.1.341's sandbox.credentials.preset "standard", in their default
// places in home: SSH, AWS, Google Cloud, Azure, Okta, Vault, Terraform
// and GnuPG (sxh's own sign-in tokens are in its data directory, which
// sandboxed commands never see). They are denied as filesystem.denyRead
// denies, so filesystem.allowRead can open one again. readable are the
// files of ~/.ssh that stay readable: known_hosts, allowed_signers and up
// to 100 *.pub files.
func CredentialStores(home string) (stores, readable []string) {
	if home == "" {
		return nil, nil
	}
	for _, rel := range []string{".ssh", ".aws", ".config/gcloud", ".azure", ".okta", ".vault-token", ".terraform.d/credentials.tfrc.json", ".gnupg"} {
		stores = append(stores, filepath.Join(home, filepath.FromSlash(rel)))
	}
	ssh := filepath.Join(home, ".ssh")
	readable = []string{filepath.Join(ssh, "known_hosts"), filepath.Join(ssh, "allowed_signers")}
	pubs, _ := filepath.Glob(filepath.Join(ssh, "*.pub"))
	if len(pubs) > 100 {
		pubs = pubs[:100]
	}
	return stores, append(readable, pubs...)
}

// SandboxCredentialFile is one credential file or directory. Mode is
// "deny" or "mask"; sxh has no masking, so "mask" hides the file as
// "deny" does (Claude Code does the same on macOS and Windows).
type SandboxCredentialFile struct {
	Path string `json:"path"`
	Mode string `json:"mode"`
}

// SandboxCredentialEnv is one credential environment variable: it is
// unset for sandboxed commands ("mask" as "deny").
type SandboxCredentialEnv struct {
	Name string `json:"name"`
	Mode string `json:"mode"`
}

// Paths lists the credential files.
func (c SandboxCredentials) Paths() []string {
	var out []string
	for _, f := range c.Files {
		if f.Path != "" {
			out = append(out, f.Path)
		}
	}
	return out
}

// Names lists the credential environment variables.
func (c SandboxCredentials) Names() []string {
	var out []string
	for _, e := range c.EnvVars {
		if e.Name != "" {
			out = append(out, e.Name)
		}
	}
	return out
}

// SandboxNetwork configures what sandboxed commands may reach. With no
// allowed domain the sandbox has no network at all.
type SandboxNetwork struct {
	// AllowedDomains are hosts sandboxed commands may reach through the
	// daemon's proxy ("github.com", "*.npmjs.org", "api.example.com:443").
	AllowedDomains []string `json:"allowed_domains"`
	// DeniedDomains are always blocked, even when an allowed entry
	// matches.
	DeniedDomains []string `json:"denied_domains"`
	// AskDomains are put to the user although an allowed entry covers
	// them (sandbox.network.ask of the settings, which counts on macOS
	// only; see sandboxnet.go).
	AskDomains []string `json:"ask_domains,omitempty"`
	// StrictAllowlist denies hosts that are not allowed without asking
	// (without it the proxy puts such a host to the user), and leaves
	// the project's settings files out of the allowed domains.
	StrictAllowlist bool `json:"strict_allowlist,omitempty"`
	// AllowManagedDomainsOnly counts only the allowed domains of the
	// managed settings (and of the daemon's configuration).
	AllowManagedDomainsOnly bool `json:"allow_managed_domains_only,omitempty"`
	// AllowUnixSockets (macOS) are Unix socket paths sandboxed commands
	// may use. Ignored on Linux, where the filter cannot see paths.
	AllowUnixSockets []string `json:"allow_unix_sockets,omitempty"`
	// AllowAllUnixSockets lets sandboxed commands use every Unix socket
	// they can see (on Linux no seccomp filter is installed).
	AllowAllUnixSockets bool `json:"allow_all_unix_sockets,omitempty"`
	// AllowLocalBinding (macOS) lets sandboxed commands bind and reach
	// localhost ports.
	AllowLocalBinding bool `json:"allow_local_binding,omitempty"`
	// AllowLocalPorts (macOS) are the localhost ports sandboxed commands
	// may connect to (Claude Code 2.1.352,
	// sandbox.network.allowLocalPorts).
	AllowLocalPorts []int `json:"allow_local_ports,omitempty"`
	// AllowMachLookup (macOS) are more XPC/Mach service names sandboxed
	// commands may look up ("com.example.*" matches a prefix).
	AllowMachLookup []string `json:"allow_mach_lookup,omitempty"`
	// HTTPProxyPort and SocksProxyPort are the local TCP ports of the
	// user's own proxies, used for sandboxed traffic in place of the
	// daemon's filtering proxy.
	HTTPProxyPort  int `json:"http_proxy_port,omitempty"`
	SocksProxyPort int `json:"socks_proxy_port,omitempty"`
	// TLSTerminate is Claude Code's experimental TLS termination. sxh
	// has no per-request filter, so it is accepted and has no effect.
	TLSTerminate *SandboxTLSTerminate `json:"tls_terminate,omitempty"`
}

// SandboxTLSTerminate is sandbox.network.tlsTerminate.
type SandboxTLSTerminate struct {
	CACertPath string `json:"ca_cert_path,omitempty"`
	CAKeyPath  string `json:"ca_key_path,omitempty"`
}

// OwnProxy reports whether one of the user's own proxies is set.
func (n SandboxNetwork) OwnProxy() bool { return n.HTTPProxyPort > 0 || n.SocksProxyPort > 0 }

// HasNetwork reports whether sandboxed commands reach anything: an
// allowed domain, the user's own proxy, or a host the user is asked
// about (Asks).
func (n SandboxNetwork) HasNetwork() bool {
	return len(n.AllowedDomains) > 0 || n.OwnProxy() || n.Asks()
}

// Asks reports whether a host off the allow list is put to the user (or
// to the session's permission mode), as Claude Code's sandbox proxy
// does. With strictAllowlist such a host is refused outright.
func (n SandboxNetwork) Asks() bool { return !n.StrictAllowlist }

// SandboxFilesystem configures what sandboxed commands may write besides
// the session's roots and their private temporary directory.
type SandboxFilesystem struct {
	// AllowWrite are additional writable directories (absolute, or
	// starting with ~/).
	AllowWrite []string `json:"allow_write"`
	// DenyWrite are paths sandboxed commands cannot write, also inside a
	// writable directory.
	DenyWrite []string `json:"deny_write,omitempty"`
	// DenyRead are paths sandboxed commands cannot read (a glob names
	// every match). AllowRead opens paths inside them again.
	DenyRead  []string `json:"deny_read,omitempty"`
	AllowRead []string `json:"allow_read,omitempty"`
	// Ask are paths sandboxed commands cannot open until the user allows
	// them on a prompt (sandboxask.go).
	Ask SandboxAskList `json:"ask,omitempty"`
	// Allow are paths commands may write, as AllowWrite; Deny are paths
	// they can neither read nor write, and nothing AllowWrite or Allow
	// names inside them opens (sandboxask.go).
	Allow SandboxAllowList `json:"allow,omitempty"`
	Deny  SandboxDenyList  `json:"deny,omitempty"`
	// AskAllowed and AskDenied are the paths of the
	// SandboxNetworkAccess(file:…) rules, AskSession the ones the user
	// allowed for the session.
	AskAllowed, AskDenied, AskSession []string `json:"-"`
	// AllowManagedReadPathsOnly counts only the AllowRead paths of the
	// managed settings (and of the daemon's configuration).
	AllowManagedReadPathsOnly bool `json:"allow_managed_read_paths_only,omitempty"`
	// Disabled skips the file-system isolation: sandboxed commands read
	// and write as the daemon's user does, and only their network and
	// their Unix sockets stay confined. The daemon's own state stays
	// hidden.
	Disabled bool `json:"disabled,omitempty"`
}

// AllowsUnsandboxed is the effective sandbox.allow_unsandboxed_commands.
func (s Sandbox) AllowsUnsandboxed() bool {
	return s.AllowUnsandboxedCommands == nil || *s.AllowUnsandboxedCommands
}

func init() { RegisterValidator("sandbox", validateSandbox) }

func validateSandbox(c *Config) error {
	s := c.Sandbox
	for _, d := range s.Network.AllowedDomains {
		if err := sandbox.ValidDomain(d, false); err != nil {
			return fmt.Errorf("config: sandbox.network.allowed_domains: %v", err)
		}
	}
	for _, d := range s.Network.DeniedDomains {
		if err := sandbox.ValidDomain(d, true); err != nil {
			return fmt.Errorf("config: sandbox.network.denied_domains: %v", err)
		}
	}
	for _, p := range s.ExcludedCommands {
		if strings.TrimSpace(p) == "" {
			return fmt.Errorf("config: sandbox.excluded_commands: empty pattern")
		}
	}
	for _, p := range s.Filesystem.AllowWrite {
		if !filepath.IsAbs(p) && !strings.HasPrefix(p, "~/") {
			return fmt.Errorf("config: sandbox.filesystem.allow_write: %q must be absolute or start with ~/", p)
		}
	}
	for name, port := range map[string]int{"http_proxy_port": s.Network.HTTPProxyPort, "socks_proxy_port": s.Network.SocksProxyPort} {
		if port < 0 || port > 65535 {
			return fmt.Errorf("config: sandbox.network.%s: %d is not a port", name, port)
		}
	}
	for _, n := range s.Network.AllowMachLookup {
		if strings.Contains(strings.TrimSuffix(n, "*"), "*") {
			return fmt.Errorf("config: sandbox.network.allow_mach_lookup: %q: a wildcard is only accepted as a single trailing *", n)
		}
	}
	if s.BwrapPath != "" && !filepath.IsAbs(s.BwrapPath) {
		return fmt.Errorf("config: sandbox.bwrap_path must be absolute")
	}
	return nil
}

// applySandboxEnv reads the sandbox settings' environment overrides.
func applySandboxEnv(c *Config) {
	if _, ok := os.LookupEnv("SXH_SANDBOX"); ok {
		envBool("SXH_SANDBOX", &c.Sandbox.Enabled)
	}
}
