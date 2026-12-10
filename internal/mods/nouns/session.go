package nouns

// $.session, $.turn, $.prompt (submit, compose), $.model, $.agent and
// $.mcp: area 3's nouns. Their engine side is a per-session Backend the
// daemon binds (internal/mods/wire → internal/application/mods_nouns.go);
// a host with none (sxh plugin test, a bare host) answers "not available
// in this session".

import (
	"context"
	"fmt"
	"runtime"
	"sync"

	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
	"github.com/sxh-io/sxh/internal/version"
)

// Backend is the engine side of area 3's nouns for one daemon.
type Backend interface {
	ModsFacts(ctx context.Context, sessionID string) (events.Facts, error)
	ModsMessages(ctx context.Context, sessionID, agentID string) ([]events.Message, error)
	ModsAbort(ctx context.Context, sessionID, turnID string) error
	ModsSubmit(ctx context.Context, sessionID, plugin, text string, asUser bool, context []string) error
	ModsComplete(ctx context.Context, sessionID string, req events.CompleteRequest, onText func(string)) (events.CompleteResult, error)
	ModsAgents(ctx context.Context, sessionID string) ([]events.AgentInfo, error)
	ModsAgentLimits(ctx context.Context, sessionID string) (concurrent, depth int, background bool)
	ModsMCPCall(ctx context.Context, sessionID, server, tool string, args any) (any, error)
	ModsMCPConnect(ctx context.Context, sessionID, server string) (any, error)
	ModsCompact(ctx context.Context, sessionID, instructions string) error
	ModsSend(ctx context.Context, sessionID, to, text string) (delivered bool, reason string, err error)
	// ModsSystem is the system prompt the main loop last sent ("" before
	// its first request).
	ModsSystem(ctx context.Context, sessionID string) (model, system string)
	// ModsSpawn starts a subagent from the session ($.agent.spawn): its
	// agent id, and its report when it ran in the foreground.
	ModsSpawn(ctx context.Context, sessionID string, s events.Spawn) (agentID, report string, err error)
	// ModsAppend keeps a plugin's row ($.session.append): a "user" row
	// waits for the next request of its loop, a "system" one is stored
	// at once. It answers the row's id.
	ModsAppend(ctx context.Context, sessionID string, row events.AppendRow) (uuid string, err error)
	// ModsAgentCall runs a tool as an agent's own call ($.agent.call):
	// agentID "" is the main conversation.
	ModsAgentCall(ctx context.Context, sessionID, agentID, tool, callID string, input any) (events.CallResult, error)
	// ModsLoadPlan reads $.session.load's rows against the session's
	// conversation; ModsBranch forks it through one item.
	ModsLoadPlan(ctx context.Context, sessionID string, rows []map[string]any) (events.LoadPlan, error)
	ModsBranch(ctx context.Context, sessionID, atItem string) (string, error)
	// ModsAgentRegister defines a plugin's agent type for the session
	// ($.agent.register): its full name, and what takes it out again.
	ModsAgentRegister(ctx context.Context, sessionID, plugin string, spec map[string]any) (name string, dispose func(), err error)
}

var (
	backMu   sync.RWMutex
	backends = map[string]Backend{}
)

// Bind sets the backend of a root session's mods; Unbind drops it.
func Bind(sessionID string, b Backend) {
	backMu.Lock()
	backends[sessionID] = b
	backMu.Unlock()
}

// Unbind drops a session's backend.
func Unbind(sessionID string) {
	backMu.Lock()
	delete(backends, sessionID)
	backMu.Unlock()
}

func backend(c *host.Call) (Backend, error) {
	backMu.RLock()
	b := backends[c.Session.ID]
	backMu.RUnlock()
	if b == nil {
		return nil, fmt.Errorf("not available in this session")
	}
	return b, nil
}

func facts(c *host.Call) (events.Facts, error) {
	b, err := backend(c)
	if err != nil {
		return events.Facts{}, err
	}
	return b.ModsFacts(c.Ctx, c.Session.ID)
}

// getter is an op method that answers one fact.
func getter(name string, read func(f events.Facts) host.Value) host.Method {
	return host.Method{Name: name, Event: host.EventSame, Input: noArgs, Call: func(c *host.Call) (host.Value, error) {
		f, err := facts(c)
		if err != nil {
			return nil, err
		}
		return read(f), nil
	}}
}

func noArgs(*host.Call) (host.Value, error) { return jsrt.NewObject(), nil }

func strList(s []string) []any {
	out := make([]any, 0, len(s))
	for _, x := range s {
		out = append(out, x)
	}
	return out
}

func init() {
	host.RegisterNoun(host.NounFunc{N: "session", M: append(sessionMore[:len(sessionMore):len(sessionMore)], []host.Method{
		getter("id", func(f events.Facts) host.Value { return f.ID }),
		getter("cwd", func(f events.Facts) host.Value { return f.Cwd }),
		getter("root", func(f events.Facts) host.Value { return f.Root }),
		getter("model", func(f events.Facts) host.Value { return f.Model }),
		getter("turns", func(f events.Facts) host.Value { return float64(f.Turns) }),
		getter("surfaces", func(f events.Facts) host.Value { return strList(f.Surfaces) }),
		getter("surface", func(f events.Facts) host.Value {
			if len(f.Surfaces) == 0 {
				return nil
			}
			return f.Surfaces[0]
		}),
		getter("repo", func(f events.Facts) host.Value {
			if f.RepoRoot == "" {
				return nil
			}
			var remote any
			if f.RepoRemote != "" {
				remote = f.RepoRemote
			}
			return jsrt.NewObject("root", f.RepoRoot, "remote", remote, "internal", false, "name", repoName(f.RepoRemote))
		}),
		getter("usage", func(f events.Facts) host.Value {
			ctx := jsrt.NewObject("window", float64(f.ContextWindow))
			if f.ContextTokens > 0 {
				ctx.Set("tokens", float64(f.ContextTokens))
				if f.ContextWindow > 0 {
					ctx.Set("percent", float64(f.ContextTokens)*100/float64(f.ContextWindow))
				}
			}
			return jsrt.NewObject("startedAt", float64(f.StartedAt), "context", ctx, "rateLimits", []any{})
		}),
		getter("info", func(f events.Facts) host.Value {
			o := jsrt.NewObject("transcriptPath", f.TranscriptPath, "platform", platform())
			if f.ConfigRoot != "" {
				o.Set("configRoot", f.ConfigRoot)
			}
			if f.AgentType != "" {
				o.Set("agentType", f.AgentType)
			}
			return o
		}),
		{Name: "version", Event: host.EventSame, Input: noArgs, Call: func(*host.Call) (host.Value, error) {
			return jsrt.NewObject("version", version.String()), nil
		}},
		{Name: "machine", Event: host.EventSame, Input: noArgs, Call: func(*host.Call) (host.Value, error) {
			return machine(), nil
		}},
		{Name: "redact", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			t, ok := arg(c, 0).(string)
			if !ok {
				return nil, fmt.Errorf("takes a string")
			}
			return jsrt.NewObject("text", t), nil
		}, Call: func(c *host.Call) (host.Value, error) {
			return events.Redact(jsrt.StringField(c.Input, "text")), nil
		}},
		{Name: "messages", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			a := arg(c, 0)
			if isUndef(a) {
				return jsrt.NewObject(), nil
			}
			if _, ok := a.(*jsrt.Object); !ok {
				return nil, fmt.Errorf("takes { agentId?, last?, as? }")
			}
			return a, nil
		}, Call: sessionMessages},
		{Name: "waitUntil", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			o := jsrt.NewObject()
			if l := jsrt.StringField(arg(c, 1), "label"); l != "" {
				o.Set("label", l)
			}
			return o, nil
		}, Call: func(*host.Call) (host.Value, error) {
			// sxh's daemon outlives a -p run's client: the work settles
			// in the daemon whatever the client does.
			return jsrt.Undefined{}, nil
		}},
		{Name: "compact", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			e := jsrt.NewObject("trigger", "plugin")
			if s := jsrt.StringField(arg(c, 0), "instructions"); s != "" {
				e.Set("instructions", s)
			}
			return e, nil
		}, Call: func(c *host.Call) (host.Value, error) {
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			if err := b.ModsCompact(c.Ctx, c.Session.ID, jsrt.StringField(c.Input, "instructions")); err != nil {
				return jsrt.NewObject("skip", err.Error()), nil
			}
			return jsrt.NewObject("isCompacted", true), nil
		}},
		{Name: "send", Event: host.EventSame, Input: func(c *host.Call) (host.Value, error) {
			to, text := jsrt.StringField(arg(c, 0), "to"), jsrt.StringField(arg(c, 0), "text")
			if to == "" || text == "" {
				return nil, fmt.Errorf("takes { to, text }")
			}
			return events.SessionSend(to, text, jsrt.NewObject("kind", "plugin", "name", c.Mod.Name), c.Dispatch.AgentID), nil
		}, Call: func(c *host.Call) (host.Value, error) {
			b, err := backend(c)
			if err != nil {
				return nil, err
			}
			ok, reason, err := b.ModsSend(c.Ctx, c.Session.ID, jsrt.StringField(c.Input, "to"), jsrt.StringField(c.Input, "text"))
			if err != nil {
				return nil, err
			}
			if !ok {
				return jsrt.NewObject("isDelivered", false, "reason", reason), nil
			}
			return jsrt.NewObject("isDelivered", true), nil
		}},
		{Name: "identity", Event: host.EventSame, Input: noArgs, Call: func(*host.Call) (host.Value, error) {
			// sxh signs in to no claude.ai account: providers hold keys.
			return jsrt.NewObject("kind", "api-key", "isVerified", false), nil
		}},
		{Name: "authorize", Event: host.EventSame, Input: noArgs, Call: func(c *host.Call) (host.Value, error) {
			return nil, &host.Refusal{Reason: c.Mod.Name + ": $.session.authorize: this session has no first-party credential to authorize"}
		}},
	}...)})
}

func sessionMessages(c *host.Call) (host.Value, error) {
	b, err := backend(c)
	if err != nil {
		return nil, err
	}
	agentID := jsrt.StringField(c.Input, "agentId")
	list, err := b.ModsMessages(c.Ctx, c.Session.ID, agentID)
	if err != nil {
		return nil, err
	}
	if n, ok := field(c.Input, "last").(float64); ok && n >= 0 && int(n) < len(list) {
		list = list[len(list)-int(n):]
	}
	if name := jsrt.StringField(c.Input, "name"); name != "" {
		var named []events.Message
		for _, m := range list {
			if m.Name == name {
				named = append(named, m)
			}
		}
		list = named
	}
	if after := jsrt.StringField(c.Input, "after"); after != "" {
		for i, m := range list {
			if m.UUID == after {
				list = list[i+1:]
				break
			}
		}
	}
	return events.Messages(list), nil
}

func repoName(remote string) any {
	if remote == "" {
		return nil
	}
	r := remote
	for _, suf := range []string{".git", "/"} {
		if len(r) > len(suf) && r[len(r)-len(suf):] == suf {
			r = r[:len(r)-len(suf)]
		}
	}
	// owner/name of host:owner/name or https://host/owner/name.
	parts := []rune(r)
	slashes := 0
	for i := len(parts) - 1; i >= 0; i-- {
		if parts[i] == '/' || parts[i] == ':' {
			slashes++
			if slashes == 2 {
				return string(parts[i+1:])
			}
		}
	}
	return r
}

func platform() string {
	switch runtime.GOOS {
	case "darwin":
		return "macos"
	case "windows":
		return "windows"
	case "linux":
		return "linux"
	}
	return "unknown"
}
