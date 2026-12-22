package sandbox

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// The Seatbelt profile of the macOS backend (darwin.go). It is built
// here, without a build constraint, so that its text is tested on every
// platform.

func sbString(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

func real(p string) string {
	if r, err := filepath.EvalSymlinks(p); err == nil {
		return r
	}
	return p
}

// machServices are the Mach services a sandboxed command may look up:
// the list of Claude Code 2.1.337's Seatbelt profile.
var machServices = []string{
	"com.apple.audio.systemsoundserver", "com.apple.distributed_notifications@Uv3", "com.apple.FontObjectsServer",
	"com.apple.fonts", "com.apple.logd", "com.apple.lsd.mapdb", "com.apple.PowerManagement.control",
	"com.apple.system.logger", "com.apple.system.notification_center", "com.apple.system.opendirectoryd.libinfo",
	"com.apple.system.opendirectoryd.membership", "com.apple.bsd.dirhelper", "com.apple.securityd.xpc",
	"com.apple.coreservices.launchservicesd",
}

// profile is the Seatbelt profile of a command.
func profile(s Spec) string {
	var sb strings.Builder
	sb.WriteString("(version 1)\n(allow default)\n")
	if !s.NoFilesystem {
		sb.WriteString("(deny file-write*)\n")
		sb.WriteString("(allow file-write* (literal \"/dev/null\") (literal \"/dev/tty\") (literal \"/dev/dtracehelper\"))\n")
	}
	// The later of two matching rules wins, so the rules are emitted from
	// the shallowest path to the deepest, as the Linux backend orders its
	// mounts: a hidden directory inside a writable root stays hidden, a
	// writable directory inside a hidden one is usable.
	type rule struct {
		path, text string
	}
	var rs []rule
	add := func(paths []string, format string) {
		for _, p := range paths {
			r := real(p)
			rs = append(rs, rule{r, fmt.Sprintf(format, sbString(r))})
		}
	}
	add(s.HideDirs, "(deny file-read* file-write* (subpath %s))\n")
	add(s.HideFiles, "(deny file-read* file-write* network-outbound (literal %s))\n")
	if !s.NoFilesystem {
		add(s.WriteDirs, "(allow file-read* file-write* (subpath %s))\n")
		add(s.WriteFiles, "(allow file-read* file-write* (literal %s))\n")
		add(s.ReadOnly, "(deny file-write* (subpath %s))\n")
		add(s.DenyRead, "(deny file-read* (subpath %s))\n")
		add(s.AllowRead, "(allow file-read* (subpath %s))\n")
	}
	add(s.ReadFiles, "(allow file-read* (literal %s))\n")
	if !s.NoFilesystem {
		add(s.GuardDirs, "(deny file-write* (subpath %s))\n")
	}
	sort.SliceStable(rs, func(i, j int) bool { return depth(rs[i].path) < depth(rs[j].path) })
	for _, r := range rs {
		sb.WriteString(r.text)
	}
	if !s.NoFilesystem {
		// Renaming needs file-write-unlink on what moves.
		for _, p := range s.PinDirs {
			fmt.Fprintf(&sb, "(deny file-write-unlink (literal %s))\n", sbString(real(p)))
		}
	}
	// Network, as Claude Code 2.1.337's profile.
	sb.WriteString("(deny network*)\n")
	if s.AllowLocalBinding {
		sb.WriteString("(allow network-bind (local ip \"*:*\"))\n(allow network-inbound (local ip \"*:*\"))\n(allow network-outbound (remote ip \"localhost:*\"))\n")
	}
	for _, p := range s.AllowLocalPorts {
		// Claude Code 2.1.352: connecting only (D352-05).
		fmt.Fprintf(&sb, "(allow network-outbound (remote ip \"localhost:%d\"))\n", p)
	}
	switch {
	case s.AllowAllUnixSockets:
		sb.WriteString("(allow system-socket (socket-domain AF_UNIX))\n(allow network-bind (local unix-socket (path-regex #\"^/\")))\n(allow network-outbound (remote unix-socket (path-regex #\"^/\")))\n")
	case len(s.AllowUnixSockets) > 0:
		sb.WriteString("(allow system-socket (socket-domain AF_UNIX))\n")
		for _, p := range s.AllowUnixSockets {
			q := sbString(real(p))
			fmt.Fprintf(&sb, "(allow network-bind (local unix-socket (subpath %s)))\n(allow network-outbound (remote unix-socket (subpath %s)))\n", q, q)
		}
	}
	if s.ProxyPort > 0 {
		// The proxy's own port is never the command's to bind.
		fmt.Fprintf(&sb, "(deny network-bind network-inbound (local ip \"*:%d\"))\n", s.ProxyPort)
		fmt.Fprintf(&sb, "(allow network-outbound (remote ip \"localhost:%d\"))\n", s.ProxyPort)
	}
	// Mach services: Claude Code's list, the user's, and the two
	// opt-ins.
	sb.WriteString("(deny mach-lookup)\n(allow mach-lookup")
	for _, n := range machServices {
		sb.WriteString(" (global-name " + sbString(n) + ")")
	}
	sb.WriteString(")\n")
	if s.WeakerNetwork {
		sb.WriteString("(allow mach-lookup (global-name \"com.apple.trustd.agent\"))\n")
	}
	if s.AppleEvents {
		sb.WriteString("(allow mach-lookup (global-name \"com.apple.coreservices.appleevents\") (global-name \"com.apple.CoreServices.coreservicesd\") (global-name \"com.apple.coreservices.quarantine-resolver\"))\n")
	} else {
		sb.WriteString("(deny appleevent-send)\n(deny lsopen)\n")
	}
	for _, n := range s.AllowMachLookup {
		if strings.HasSuffix(n, "*") {
			sb.WriteString("(allow mach-lookup (global-name-prefix " + sbString(strings.TrimSuffix(n, "*")) + "))\n")
		} else {
			sb.WriteString("(allow mach-lookup (global-name " + sbString(n) + "))\n")
		}
	}
	if s.ObserveTag == "" || s.ObserveLog == "" {
		return sb.String()
	}
	// The monitor of violations (logmonitor.go): every refusal is logged
	// with the run's message.
	lines := strings.Split(sb.String(), "\n")
	for i, l := range lines {
		if strings.HasPrefix(l, "(deny ") && strings.HasSuffix(l, ")") {
			lines[i] = l[:len(l)-1] + " (with message " + sbString(logMessage(s.ObserveTag, s.ObserveLog)) + "))"
		}
	}
	return strings.Join(lines, "\n")
}
