package app

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// /loop, /goal, /peers (/list-agents) and /msg (BG-22, BG-25, MSG-10,
// MSG-12; BE-E1 schedules.md, BE-E2 messaging.md).

// defaultLoopInterval is /loop's interval when none is given.
const defaultLoopInterval = 10 * time.Minute

var intervalRe = regexp.MustCompile(`^(\d+)(s|m|h|d)$`)

// parseLoop splits `/loop [interval] [prompt]`.
func parseLoop(args string) (time.Duration, string, bool) {
	args = strings.TrimSpace(args)
	first, rest, _ := strings.Cut(args, " ")
	if m := intervalRe.FindStringSubmatch(strings.ToLower(first)); m != nil {
		n, _ := strconv.Atoi(m[1])
		unit := map[string]time.Duration{"s": time.Second, "m": time.Minute, "h": time.Hour, "d": 24 * time.Hour}[m[2]]
		return time.Duration(n) * unit, strings.TrimSpace(rest), true
	}
	return defaultLoopInterval, args, false
}

func init() {
	commands.Register(&commands.Command{
		Name: "loop", ArgHint: "[interval] [prompt]", Description: "Run a prompt now and on a schedule (no args: list loops)",
		Gate: string(daemonlink.GateSchedules),
		Run:  func(h commands.Host, args string) tea.Cmd { return h.(host).m.loop(args) },
	})
	commands.Register(&commands.Command{
		Name: "goal", ArgHint: "[<condition> | clear]", Description: "Set a goal the model checks before stopping",
		Gate: string(daemonlink.GateGoals),
		Run:  func(h commands.Host, args string) tea.Cmd { return h.(host).m.goal(args) },
	})
	commands.Register(&commands.Command{
		Name: "list-agents", Aliases: []string{"peers"}, Description: "List subagents, teammates, and other sxh sessions you can message",
		Gate: string(daemonlink.GatePeers),
		Run:  func(h commands.Host, args string) tea.Cmd { return h.(host).m.listAgents(args) },
	})
	commands.Register(&commands.Command{
		Name: "msg", ArgHint: "<session> <text>", Description: "Send a message to another session",
		Gate: string(daemonlink.GateMessaging),
		Run:  func(h commands.Host, args string) tea.Cmd { return h.(host).m.msgCommand(args) },
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case dialogs.ScheduleIntent, dialogs.PrefillIntent:
		default:
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			switch r := msg.(type) {
			case dialogs.ScheduleIntent:
				return m.scheduleOp(r)
			case dialogs.PrefillIntent:
				m.comp.SetValue(r.Text)
			}
			return nil
		}
	})
}

// loop runs /loop.
func (m *Model) loop(args string) tea.Cmd {
	d, prompt, explicit := parseLoop(args)
	if prompt == "" {
		if explicit {
			m.toasts.Show("usage: /loop [interval] <prompt>", m.now, 4*time.Second)
			return nil
		}
		return m.Push(dialogs.NewSchedules())
	}
	// The daemon enforces its minimum interval (schedules.min_interval).
	if !m.o.Role.CanSubmit() {
		m.toasts.Show("/loop needs a controller role", m.now, 3*time.Second)
		return nil
	}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return async(func() func(*Model) tea.Cmd {
		var sc state.Schedule
		err := link.Call(ctx, "schedule.create", map[string]any{
			"session_id": sid, "prompt": prompt, "interval_ms": d.Milliseconds(), "run_now": true,
		}, &sc)
		return func(m *Model) tea.Cmd {
			if err != nil {
				m.toasts.Show("/loop failed: "+rpcErrText(err), m.now, 6*time.Second)
				return nil
			}
			// Short enough to fit the footer at 80 columns.
			txt := "Scheduled " + sc.ID + " every " + anim.FormatElapsed(d)
			if sc.NextRunAt != nil {
				txt += " · next " + anim.FormatClock(*sc.NextRunAt, m.o.TimeFormat)
			}
			m.toasts.Show(txt, m.now, 6*time.Second)
			return nil
		}
	})
}

// scheduleOp pauses, resumes or deletes a schedule.
func (m *Model) scheduleOp(r dialogs.ScheduleIntent) tea.Cmd {
	method, params := "schedule.update", map[string]any{"schedule_id": r.ID}
	switch r.Op {
	case "pause":
		params["enabled"] = false
	case "resume":
		params["enabled"] = true
	case "delete":
		method = "schedule.delete"
	}
	link, ctx := m.o.Link, m.ctx
	return async(func() func(*Model) tea.Cmd {
		err := link.Call(ctx, method, params, nil)
		return func(m *Model) tea.Cmd {
			if err != nil {
				m.toasts.Show(r.Op+" failed: "+rpcErrText(err), m.now, 5*time.Second)
			}
			return nil
		}
	})
}

// goalClearWords are Claude Code's words that clear the goal.
var goalClearWords = []string{"clear", "stop", "off", "reset", "none", "cancel"}

// goalMaxLen is Claude Code's limit on a goal condition.
const goalMaxLen = 4000

// goal runs /goal, as Claude Code 2.1.337: no argument opens the panel;
// a clear word clears the goal (`Goal cleared: <condition>` is the
// transcript's row, `No goal set` a system record); otherwise the
// condition is set (`Goal set: <condition>` is the transcript's row).
// Refusals are system records.
func (m *Model) goal(args string) tea.Cmd {
	raw := args
	args = strings.TrimSpace(args)
	if args == "" {
		return m.Push(dialogs.NewGoal())
	}
	sys := func(m *Model, text string) tea.Cmd {
		return m.record("goal", raw, text, recSystem, toastFallback(text, 5*time.Second))
	}
	if !m.o.Role.CanSubmit() {
		m.toasts.Show("/goal needs a controller role", m.now, 3*time.Second)
		return nil
	}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	if slices.Contains(goalClearWords, strings.ToLower(args)) {
		return async(func() func(*Model) tea.Cmd {
			var r struct {
				Cleared bool `json:"cleared"`
			}
			err := link.Call(ctx, "session.goal.clear", map[string]any{"session_id": sid}, &r)
			return func(m *Model) tea.Cmd {
				switch {
				case err != nil:
					return sys(m, errText(err))
				case !r.Cleared:
					return sys(m, "No goal set")
				}
				// The transcript's `⎿  Goal cleared: <condition>` says
				// it (as in Claude Code).
				return nil
			}
		})
	}
	if n := jsLen(args); n > goalMaxLen {
		return sys(m, fmt.Sprintf("Goal condition is limited to %d characters (got %d)", goalMaxLen, n))
	}
	return async(func() func(*Model) tea.Cmd {
		err := link.Call(ctx, "session.goal.set", map[string]any{"session_id": sid, "condition": args}, nil)
		return func(m *Model) tea.Cmd {
			if err != nil {
				return sys(m, errText(err))
			}
			// No toast: the transcript's `⎿  Goal set: <condition>` row
			// says it, as in Claude Code, and a toast would push the
			// footer's `◎ /goal active` out while it shows.
			return nil
		}
	})
}

// listAgents is /list-agents (/peers), as Claude Code 2.1.337: the
// listing is the command's output, kept as a user record.
func (m *Model) listAgents(args string) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return async(func() func(*Model) tea.Cmd {
		var r dialogs.PeersResult
		err := link.Call(ctx, "session.peers", map[string]any{"session_id": sid}, &r)
		return func(m *Model) tea.Cmd {
			res := &r
			if err != nil {
				res = nil
			}
			text := dialogs.ListAgentsText(res, m.now)
			return m.record("list-agents", args, text, recUser, noticeFallback(text))
		}
	})
}

// msgCommand runs `/msg <session> <text>`: the target is a session id, or
// a name resolved through session.peers (exactly one match).
func (m *Model) msgCommand(args string) tea.Cmd {
	target, text, _ := strings.Cut(strings.TrimSpace(args), " ")
	text = strings.TrimSpace(text)
	target = strings.TrimPrefix(target, "@")
	if target == "" || text == "" {
		m.toasts.Show("usage: /msg <session> <text>", m.now, 4*time.Second)
		return nil
	}
	if !m.o.Role.CanSubmit() {
		m.toasts.Show("/msg needs a controller role", m.now, 3*time.Second)
		return nil
	}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	peers := m.gate(string(daemonlink.GatePeers))
	label := "@" + target
	if c := m.s.Agents().Get(target); c != nil {
		label = "@" + c.Label() // a subagent named by id reads as its description
	}
	return async(func() func(*Model) tea.Cmd {
		id, label := target, label
		if peers {
			var r dialogs.PeersResult
			if link.Call(ctx, "session.peers", map[string]any{"session_id": sid}, &r) == nil {
				var all []dialogs.Peer
				if r.Parent != nil {
					all = append(all, *r.Parent)
				}
				all = append(append(append(all, r.Children...), r.Tree...), r.Peers...)
				var hits []dialogs.Peer
				seen := map[string]bool{}
				for _, p := range all {
					if seen[p.SessionID] {
						continue
					}
					if p.SessionID == target || strings.EqualFold(p.Name, target) || (target == "parent" && p.Relation == "parent") ||
						(p.Addr != "" && p.Addr == strings.TrimPrefix(target, "@")) {
						seen[p.SessionID] = true
						hits = append(hits, p)
					}
				}
				if len(hits) == 1 {
					id = hits[0].SessionID
					if hits[0].Addr != "" {
						label = "@" + hits[0].Addr
					} else if hits[0].Name != "" {
						label = "@" + hits[0].Name
					}
				} else if len(hits) > 1 {
					return func(m *Model) tea.Cmd {
						m.toasts.Show("several sessions are named "+target+"; use the session id", m.now, 5*time.Second)
						return nil
					}
				}
			}
		}
		return func(m *Model) tea.Cmd { return m.sendMessage(id, label, text) }
	})
}
