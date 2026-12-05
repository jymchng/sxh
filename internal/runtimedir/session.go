package runtimedir

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

// Session sockets (feature session_sockets, docs/protocol/transport.md
// "Session sockets"): each open session gets its own socket, the way each
// Claude Code session has its own sockets beside the daemon's
// control.sock (docs/cc-parity/session-sockets.md).
//
// They live in the subfolder SessionDirName of the runtime directory:
//
//	<runtime dir>/s/<short>.sock
//
// <short> is 8 hex digits of the session id (SessionShort). When that
// path would not fit a socket address, or the folder fails Vet, the
// temp candidate's folder is used instead (<tmp>/sxh-<uid>/<id>/s), as
// Claude Code falls back from $XDG_RUNTIME_DIR/cc-socks to
// /tmp/cc-socks-<uid>. A name taken by a live socket is moved aside to
// <short>-<8 hex>.sock (Claude Code's <pid>-<8 hex>.sock).

// SessionDirName is the subfolder of the runtime directory that holds the
// session sockets.
const SessionDirName = "s"

// SessionNameRoom is the longest file name a session socket takes: a
// moved-aside name, 8 + 1 + 8 hex digits and ".sock".
const SessionNameRoom = 8 + 1 + 8 + len(".sock")

// MaxSocketPath is the longest socket path used (see maxSocketPath).
const MaxSocketPath = maxSocketPath

var hexTail = regexp.MustCompile(`^[a-z]+_([0-9a-f]{8,})$`)

// SessionShort is the short name of a session's socket: the first 8 hex
// digits of a generated id (ses_<hex>), else 8 hex digits of the SHA-256
// of the id.
func SessionShort(sessionID string) string {
	if m := hexTail.FindStringSubmatch(sessionID); m != nil {
		return m[1][:8]
	}
	sum := sha256.Sum256([]byte(sessionID))
	return hex.EncodeToString(sum[:4])
}

// SessionDirs lists the folders session sockets may use, in order:
// <runtimeDir>/s, then the temp candidate's s folder (when it differs).
func SessionDirs(runtimeDir string, o Options) []Candidate {
	var out []Candidate
	if runtimeDir != "" {
		out = append(out, Candidate{Dir: filepath.Join(runtimeDir, SessionDirName), Source: "runtime_dir"})
	}
	for _, c := range Candidates(o) {
		if c.Source != SourceTemp {
			continue
		}
		d := filepath.Join(c.Dir, SessionDirName)
		if len(out) == 0 || out[0].Dir != d {
			out = append(out, Candidate{Dir: d, Source: SourceTemp})
		}
	}
	return out
}

// ResolveSessionDir returns the first of SessionDirs that passes Vet and
// leaves room for every session socket name. The error lists every
// refusal when none does.
func ResolveSessionDir(runtimeDir string, o Options) (Result, error) {
	var res Result
	for _, c := range SessionDirs(runtimeDir, o) {
		var ref *Refusal
		if probe := filepath.Join(c.Dir, strings.Repeat("x", SessionNameRoom)); len(probe) > maxSocketPath {
			ref = &Refusal{Kind: KindTooLong, Path: probe}
		} else {
			ref = Vet(c.Dir)
		}
		if ref == nil {
			res.Dir, res.Source = c.Dir, c.Source
			return res, nil
		}
		ref.Dir, ref.Source = c.Dir, c.Source
		res.Refused = append(res.Refused, *ref)
	}
	return res, fmt.Errorf("%w for session sockets: %s", ErrNoRuntimeDir, joinRefusals(res.Refused))
}
