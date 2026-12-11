package app

import (
	"context"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
)

// /clear [name] starts a new session with empty context, as Claude Code
// 2.1.341 does: the argument names the new session (else it keeps the
// old one's own title), loops carry over, and the new session opens with
// the /clear record ("❯ /clear", read by the model). The old session
// stays in sxh-daemon (and in /resume).
func init() {
	commands.Register(&commands.Command{
		Name:        "clear",
		ArgHint:     "[name]",
		Aliases:     []string{"reset", "new"},
		Description: "Start a new session with empty context; loops carry over, and the old one stays in /resume",
		Run: func(h commands.Host, args string) tea.Cmd {
			if hh, ok := h.(host); ok {
				return hh.m.newSessionReq(newSessionOpts{name: strings.TrimSpace(args), clear: true, clearArgs: args})
			}
			return h.NewSession()
		},
	})
}

// carryLoops moves the live schedules (/loop, cron and wake-ups) of
// session from to session to: Claude Code's loops are process state and
// survive /clear. With schedule.move (move) each keeps its id, author
// and so its cron jitter; otherwise (an older daemon) each is created
// anew on to (same timing, prompt, remaining runs and expiry; a paused
// one stays paused) and deleted from from. One that cannot be moved or
// recreated stays where it was.
func carryLoops(ctx context.Context, link daemonlink.Link, from, to string, move bool) {
	var list struct {
		Schedules []map[string]any `json:"schedules"`
	}
	if link.Call(ctx, "schedule.list", map[string]any{"session_id": from}, &list) != nil {
		return
	}
	now := time.Now()
	for _, sc := range list.Schedules {
		if r, _ := sc["end_reason"].(string); r != "" {
			continue
		}
		id, _ := sc["id"].(string)
		if move && link.Call(ctx, "schedule.move", map[string]any{"schedule_id": id, "session_id": to}, nil) == nil {
			continue
		}
		p := map[string]any{"session_id": to, "prompt": sc["prompt"]}
		switch {
		case sc["cron"] != nil && sc["cron"] != "":
			p["cron"] = sc["cron"]
		case sc["interval_ms"] != nil:
			p["interval_ms"] = sc["interval_ms"]
		default:
			next, _ := sc["next_run_at"].(string)
			at, err := time.Parse(time.RFC3339Nano, next)
			if err != nil {
				continue
			}
			p["delay_ms"] = max(at.Sub(now).Milliseconds(), 0)
		}
		if e, ok := sc["expires_at"]; ok && e != nil {
			p["expires_at"] = e
		}
		if mr, ok := sc["max_runs"].(float64); ok && mr > 0 {
			rc, _ := sc["run_count"].(float64)
			if mr-rc <= 0 {
				continue
			}
			p["max_runs"] = mr - rc
		}
		var created map[string]any
		if link.Call(ctx, "schedule.create", p, &created) != nil {
			continue
		}
		if en, ok := sc["enabled"].(bool); ok && !en {
			if nid, _ := created["id"].(string); nid != "" {
				_ = link.Call(ctx, "schedule.update", map[string]any{"schedule_id": nid, "enabled": false}, nil)
			}
		}
		_ = link.Call(ctx, "schedule.delete", map[string]any{"schedule_id": id}, nil)
	}
}
