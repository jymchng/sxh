package engine

import (
	"context"
	"slices"
	"sync"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/mods/nouns"
)

// The engine's per-daemon state. A process runs one daemon, but tests
// start several in one process: each Init registers its daemon's
// services here, and a call reaches the services of the daemon that
// owns its session; nothing per daemon is written to a package global
// another daemon reads (go test -race).
var (
	daemonsMu sync.Mutex
	daemons   []*application.Services
	owners    sync.Map // session id -> *application.Services
)

func addDaemon(s *application.Services) {
	daemonsMu.Lock()
	defer daemonsMu.Unlock()
	if !slices.Contains(daemons, s) {
		daemons = append(daemons, s)
	}
	if len(daemons) == 1 {
		nouns.BindEngine(&engine{}) // the mods reach a daemon's engine
	}
}

func removeDaemon(s *application.Services) {
	daemonsMu.Lock()
	daemons = slices.DeleteFunc(daemons, func(x *application.Services) bool { return x == s })
	if len(daemons) == 0 {
		nouns.BindEngine(nil)
	}
	daemonsMu.Unlock()
	owners.Range(func(k, v any) bool {
		if v == s {
			owners.Delete(k)
		}
		return true
	})
	roots.Range(func(k, _ any) bool { roots.Delete(k); return true })
}

// servicesFor is the services of the daemon that owns a session: the
// only daemon when there is one, else the one that knows the session.
func servicesFor(ctx context.Context, sessionID string) *application.Services {
	daemonsMu.Lock()
	list := slices.Clone(daemons)
	daemonsMu.Unlock()
	switch len(list) {
	case 0:
		return nil
	case 1:
		return list[0]
	}
	if v, ok := owners.Load(sessionID); ok {
		return v.(*application.Services)
	}
	for _, s := range list {
		if _, err := s.SessionGet(ctx, sessionID); err == nil {
			owners.Store(sessionID, s)
			return s
		}
	}
	return nil
}
