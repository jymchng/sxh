package application

import (
	"context"
	"sync/atomic"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
)

// DaemonBuild describes the binary sxh-daemon runs and whether it
// restarts itself (OWN-101): cmd/sxh-daemon sets it at start. An
// embedded daemon (tests, in-process servers) sets none.
type DaemonBuild struct {
	// ID is version.BuildID of the running binary: its version, "+",
	// and the file's size and modification time when it started.
	ID string
	// Executable is the binary's path, symbolic links resolved: the file
	// a restart executes again.
	Executable string
	// AutoRestart: the daemon restarts itself (the hand-over of
	// `sxh daemon restart`) once no turn runs, when a daemon-level
	// setting changes or its binary is replaced (feature
	// daemon_auto_restart).
	AutoRestart bool
}

var daemonBuild atomic.Pointer[DaemonBuild]

// SetDaemonBuild records the running daemon's build (process-wide).
func SetDaemonBuild(b DaemonBuild) { daemonBuild.Store(&b) }

// CurrentDaemonBuild returns the recorded build (zero when none).
func CurrentDaemonBuild() DaemonBuild {
	if b := daemonBuild.Load(); b != nil {
		return *b
	}
	return DaemonBuild{}
}

// Phases of runtime.restarting.
const (
	// RestartPending: the restart waits for running turns to end.
	RestartPending = "pending"
	// RestartNow: the hand-over starts.
	RestartNow = "restarting"
	// RestartInvalid: a daemon-level settings edit cannot be loaded;
	// the daemon keeps its configuration and does not restart.
	RestartInvalid = "invalid"
	// RestartFailed: the new daemon did not start; this one keeps
	// serving and does not try the same change again.
	RestartFailed = "failed"
)

// DaemonRestartNotice is one runtime.restarting event.
type DaemonRestartNotice struct {
	// Reason is "settings" (a daemon-level setting changed), "provider"
	// (a first provider key with no provider configured) or "binary"
	// (the daemon's binary was replaced).
	Reason string
	Phase  string
	// Keys are the daemon-level settings that changed (reason settings).
	Keys []string
	// Version is the replacing binary's version (reason binary).
	Version string
	// Message is the line a client shows.
	Message string
}

// NotifyDaemonRestart sends runtime.restarting to every live session,
// so that attached clients can say why the daemon restarts.
func (s *Services) NotifyDaemonRestart(ctx context.Context, n DaemonRestartNotice) {
	sessions, err := s.SessionListFiltered(ctx, SessionFilter{
		Limit:    1000,
		Statuses: []string{string(session.Created), string(session.Active), string(session.Idle), string(session.Paused), string(session.Interrupted)},
	})
	if err != nil {
		return
	}
	keys := n.Keys
	if keys == nil {
		keys = []string{}
	}
	for _, sess := range sessions {
		payload := map[string]any{
			"session_id": sess.ID, "reason": n.Reason, "phase": n.Phase,
			"keys": keys, "message": n.Message,
		}
		if n.Version != "" {
			payload["version"] = n.Version
		}
		s.events.Ephemeral(ctx, sess.ID, event.RuntimeRestarting, payload)
	}
}
