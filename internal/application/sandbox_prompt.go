package application

import (
	"context"
	"os"
	"runtime"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/config"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// NoticeSandbox is Claude Code 2.1.351's "## Bash command sandbox"
// section: with the sandbox on, the first part of the system message
// that follows the first user message, before the environment (live
// capture, docs/cc-parity/captures/cc-2.1.351/sandbox/NOTES.md). Until
// 2.1.351 sxh described the sandbox in its own words at the end of the
// Bash tool's description.
const NoticeSandbox = "sandbox"

// sandboxCredentialNames are the credential stores of
// config.CredentialStores as Claude Code's section names them. sxh's
// own sign-in tokens are in its data directory, which is hidden as a
// whole: Claude Code's "Claude Code sign-in tokens" under sxh's name.
var sandboxCredentialNames = []string{"SSH", "AWS", "Google Cloud", "Azure", "Okta", "Vault", "Terraform", "GnuPG", "sxh sign-in tokens"}

func (m *shellModule) sandboxNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	if announced != "" || m.sb == nil {
		return "", announced, nil
	}
	p, ok := m.sandboxPrompt(ctx, info.SessionID)
	if !ok {
		return "", "", nil
	}
	return ccprompt.SandboxSection(p), "1", nil
}

// sandboxPrompt describes the session's sandbox to the model; false
// when its commands do not run in one.
func (m *shellModule) sandboxPrompt(ctx context.Context, sessionID string) (ccprompt.Sandbox, bool) {
	cfg := m.confFor(ctx, sessionID)
	if !cfg.Enabled || !m.sb.backendFor().Available() {
		return ccprompt.Sandbox{}, false
	}
	var roots []string
	if sess, err := m.s.SessionGet(ctx, sessionID); err == nil {
		roots = append([]string{sess.WorkspacePath}, ExtraRoots(sess)...)
	}
	tmp, _ := m.sb.sessionTmp(sessionID)
	return sandboxPromptOf(cfg, m.sandboxSpecLists(cfg, roots, tmp)), true
}

// sandboxLists are the paths of a session's sandbox, as the section
// lists them.
type sandboxLists struct {
	readDeny, readAllow, writeAllow, writeDeny []string
}

func (m *shellModule) sandboxSpecLists(cfg config.Sandbox, roots []string, tmp string) sandboxLists {
	spec, closed := m.sandboxSpec(cfg, roots, tmp)
	var l sandboxLists
	// A path of filesystem.ask is listed as one that cannot be read, also
	// before it exists, and not once more as one that cannot be written.
	shut := map[string]bool{}
	for _, c := range closed {
		for _, t := range c.targets {
			shut[t] = true
		}
	}
	l.readDeny = append(append(append(l.readDeny, spec.HideDirs...), spec.HideFiles...), spec.DenyRead...)
	l.readAllow = spec.AllowRead
	session := map[string]bool{}
	for _, r := range append(append([]string(nil), roots...), tmp) {
		if p, ok := realPath(r); ok {
			session[p] = true
		}
	}
	for _, d := range spec.WriteDirs {
		if !session[d] {
			l.writeAllow = append(l.writeAllow, d)
		}
	}
	// The session's own directories, as Claude Code names them.
	l.writeAllow = append(l.writeAllow, ".", "$TMPDIR")
	for _, p := range append(append([]string(nil), spec.ReadOnly...), spec.GuardDirs...) {
		if !shut[p] {
			l.writeDeny = append(l.writeDeny, p)
		}
	}
	if cfg.Credentials.HidesStores() {
		// Claude Code lists the stores and the files that stay
		// readable whether they exist or not (live, a home without
		// any).
		home, _ := os.UserHomeDir()
		stores, readable := config.CredentialStores(home)
		l.readDeny = append(l.readDeny, stores...)
		l.readAllow = append(append([]string(nil), l.readAllow...), readable...)
	}
	l.readDeny, l.readAllow, l.writeDeny = uniqueStrings(l.readDeny), uniqueStrings(l.readAllow), uniqueStrings(l.writeDeny)
	return l
}

// uniqueStrings is in without its repeated entries, in order.
func uniqueStrings(in []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range in {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}

func sandboxPromptOf(cfg config.Sandbox, l sandboxLists) ccprompt.Sandbox {
	p := ccprompt.Sandbox{
		FSDisabled:        cfg.Filesystem.Disabled,
		ReadDeny:          l.readDeny,
		ReadAllow:         l.readAllow,
		WriteAllow:        l.writeAllow,
		WriteDeny:         l.writeDeny,
		DeniedHosts:       cfg.Network.DeniedDomains,
		IgnoredViolations: cfg.IgnoreViolations,
		AllowEscape:       cfg.AllowsUnsandboxed(),
		PerCommandHosts:   cfg.Network.Asks(),
	}
	if runtime.GOOS == "darwin" {
		p.Backend = "macOS Seatbelt"
	}
	if cfg.Credentials.HidesStores() {
		p.Credentials = sandboxCredentialNames
	}
	return p
}
