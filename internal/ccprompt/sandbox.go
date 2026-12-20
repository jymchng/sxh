package ccprompt

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Sandbox describes a session's command sandbox for SandboxSection.
type Sandbox struct {
	// Backend names the sandbox in the first sentence ("Linux
	// bubblewrap", "macOS Seatbelt").
	Backend string
	// FSDisabled: no file-system isolation (sandbox.filesystem.disabled).
	FSDisabled bool
	// The file-system lists: what commands cannot read, what stays
	// readable inside that, where they write and what stays read-only
	// inside that.
	ReadDeny, ReadAllow, WriteAllow, WriteDeny []string
	// DeniedHosts are the hosts of sandbox.network.deniedDomains.
	DeniedHosts []string
	// IgnoredViolations is sandbox.ignoreViolations.
	IgnoredViolations map[string][]string
	// Credentials names the credential stores hidden from commands
	// ("SSH", "AWS", …); none: the paragraph is left out.
	Credentials []string
	// AllowEscape: dangerouslyDisableSandbox takes a command out of the
	// sandbox (sandbox.allowUnsandboxedCommands).
	AllowEscape bool
	// PerCommandHosts: a command may name the hosts it needs in
	// allowed_domains (not with network.strictAllowlist).
	PerCommandHosts bool
}

// sandboxListCap is how many paths of one list the section names; the
// rest is counted ("... and 137 more (truncated for prompt size)").
const sandboxListCap = 50

func sandboxList(paths []string) []string {
	if len(paths) <= sandboxListCap {
		if paths == nil {
			return []string{}
		}
		return paths
	}
	out := append([]string(nil), paths[:sandboxListCap]...)
	return append(out, fmt.Sprintf("... and %d more (truncated for prompt size)", len(paths)-sandboxListCap))
}

// sandboxJSON is JSON.stringify of v: no HTML escaping, no newline.
func sandboxJSON(v any) string {
	var b strings.Builder
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
	return strings.TrimRight(b.String(), "\n")
}

// SandboxSection is Claude Code 2.1.351's "## Bash command sandbox"
// text (Linux): the first part of the system message that follows the
// first user message, before "# Environment". The words are Claude
// Code's; the lists are the session's
// (docs/cc-parity/captures/cc-2.1.351/sandbox/NOTES.md).
func SandboxSection(s Sandbox) string {
	backend := s.Backend
	if backend == "" {
		backend = "Linux bubblewrap"
	}
	lines := []string{strings.Replace(sbxHead, "(Linux bubblewrap)", "("+backend+")", 1)}
	if s.FSDisabled {
		lines = append(lines, sbxFSOffA+`["."]`+sbxFSOffB+sandboxJSON(sandboxList(s.ReadDeny))+Brand(sbxFSOffC))
	} else {
		type read struct {
			DenyOnly        []string `json:"denyOnly"`
			AllowWithinDeny []string `json:"allowWithinDeny"`
		}
		type write struct {
			AllowOnly       []string `json:"allowOnly"`
			DenyWithinAllow []string `json:"denyWithinAllow"`
		}
		fs := struct {
			Read  read  `json:"read"`
			Write write `json:"write"`
		}{
			read{sandboxList(s.ReadDeny), s.ReadAllow},
			write{sandboxList(s.WriteAllow), sandboxList(s.WriteDeny)},
		}
		// Claude Code always writes the list, empty included
		// ("allowWithinDeny":[], live with credentials.preset "none").
		if len(fs.Read.AllowWithinDeny) > sandboxListCap {
			fs.Read.AllowWithinDeny = sandboxList(fs.Read.AllowWithinDeny)
		}
		if fs.Read.AllowWithinDeny == nil {
			fs.Read.AllowWithinDeny = []string{}
		}
		lines = append(lines, "Filesystem: "+sandboxJSON(fs))
	}
	if len(s.DeniedHosts) > 0 {
		lines = append(lines, "Network: "+sandboxJSON(struct {
			DeniedHosts []string `json:"deniedHosts"`
		}{s.DeniedHosts}))
	}
	if len(s.IgnoredViolations) > 0 {
		lines = append(lines, "Ignored violations: "+sandboxJSON(s.IgnoredViolations))
	}
	creds := len(s.Credentials) > 0 && !s.FSDisabled
	if creds {
		mid := sbxCredEscape
		if !s.AllowEscape {
			mid = sbxCredNoEscape
		}
		lines = append(lines, sbxCredA+strings.Join(s.Credentials, ", ")+sbxCredB+mid+sbxCredC)
	}
	lines = append(lines, "")
	if s.AllowEscape {
		retry := sbxEscapeRetry
		if s.PerCommandHosts {
			retry = sbxEscapeRetryHosts
		}
		noSuggest := sbxNoSuggest
		if creds {
			noSuggest += sbxNoSuggestCred
		}
		lines = append(lines, sbxEscapeA, retry, sbxEscapeB, noSuggest+".")
	} else {
		lines = append(lines, sbxNoEscape)
	}
	egress := sbxEgress
	if s.PerCommandHosts {
		egress += sbxEgressHosts
	}
	lines = append(lines, egress)
	if s.AllowEscape {
		lines = append(lines, sbxPrivateNet)
	} else {
		lines = append(lines, sbxPrivateNetNoEscape)
	}
	if !s.FSDisabled {
		ph := Brand(sbxPlaceholders)
		ph = strings.Replace(ph, "`.claude/settings.json`", "`.sxh/settings.json`", 1)
		if s.AllowEscape {
			ph += sbxPlaceholdersEscape
		}
		lines = append(lines, ph, sbxTmp)
	} else {
		lines = append(lines, sbxTmpOff)
	}
	return strings.Join(lines, "\n")
}
