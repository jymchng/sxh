package application

import (
	"context"
	"os"

	"github.com/sxh-io/sxh/internal/actor/message"
	"github.com/sxh-io/sxh/internal/version"
)

// systemActor owns daemon-level lifecycle state. It keeps a health flag
// and handles shutdown coordination messages; it deliberately holds no
// durable state (the database is the system of record).
type systemActor struct {
	svc     *Services
	healthy bool
}

func (a *systemActor) Receive(_ context.Context, msg message.Message) error {
	if req, ok := msg.(*message.Request); ok {
		switch req.Payload.(type) {
		case msgSystemHealth:
			a.healthy = !a.svc.ShuttingDown()
			req.Respond(message.OK(a.healthy))
		case msgSystemShutdown:
			a.svc.Shutdown()
			req.Respond(message.OK(nil))
		default:
			req.Respond(message.Error(message.ErrNotHandled))
		}
	}
	return nil
}

type msgSystemHealth struct{}

func (msgSystemHealth) Type() string { return "system/health" }

type msgSystemShutdown struct{}

func (msgSystemShutdown) Type() string { return "system/shutdown" }

// ---- small helpers ----

func envOr(name string) string {
	if name == "" {
		return ""
	}
	return os.Getenv(name)
}

func mkdirAll(dir string) error { return os.MkdirAll(dir, 0o755) }

func versionString() string { return version.String() }
