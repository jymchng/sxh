package application

import (
	"context"
	"slices"
	"sync"
	"time"

	"github.com/sxh-io/sxh/internal/claudemodel"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/runtime/agent"
	"github.com/sxh-io/sxh/internal/tools"
)

// NoticeSlowCommand is Claude Code 2.1.354's reminder after a slow Bash
// command: once in a conversation, after the results of the first
// response whose commands ran for slowCommandAfter or longer (one that
// failed or was moved to the background after that time too), on claude-opus-5-6
// alone, in the main conversation only. It is dropped, not put off, when
// a queued prompt, a task notification or a message of an agent arrives
// after the same results (live, parity harness wslow*, tslow, rslow:
// 14.7 s without it, 15.2 s with it; claude-opus-5, claude-opus-5-5, claude-sonnet-5-6, claude-haiku-5-5,
// claude-fable-5-2 and an unknown model get none).
const NoticeSlowCommand = "slow_command"

const slowCommandAfter = 15 * time.Second

// SlowCommandText is the reminder.
const SlowCommandText = `One of your commands was slow. From now on, make slow commands finish sooner. Still run every test and check you normally would, just as often, including the slow ones. Split slow commands, such as test suites, into parts that don't depend on each other and run them at the same time in one tool call. When you write a script to check or measure something, make it finish in about a minute, unless you need a longer run to get a reliable answer. Don't save time in a way that could overload the computer, damage the user's project, or make the results less reliable. Before deleting something you didn't create, look at what it contains, and ask first if it holds anything the user didn't mention. Still ask for authorization when you normally would, and keep working if the user asked you to.`

// slowCommands are the sessions that ran a slow command.
//
// What counts is how long the Bash calls of one response ran between
// them: Claude Code 2.1.358 (live, 2026-12-30, claude-opus-5-6) sends
// the reminder after one command of 14.9 or 15 s, two of 8 s or three of
// 5.2 s that ran one after the other, and two that ran 17 s at the same
// time; not after one of 14.6 s, two that ran 11 s at the same time, or
// two of 8 s in two responses.
type slowCommands struct {
	mu   sync.Mutex
	sess map[string]*commandRound
}

// commandRound is when the commands of one response ran.
type commandRound struct {
	turn      string
	iteration int
	ran       [][2]time.Time
}

// took is the time in which at least one of the commands ran.
func (r *commandRound) took() time.Duration {
	slices.SortFunc(r.ran, func(a, b [2]time.Time) int { return a[0].Compare(b[0]) })
	var sum time.Duration
	var end time.Time
	for _, x := range r.ran {
		if x[0].Before(end) {
			x[0] = end
		}
		if x[1].After(x[0]) {
			sum += x[1].Sub(x[0])
			end = x[1]
		}
	}
	return sum
}

func (c *slowCommands) afterCall(_ context.Context, call *agent.ToolCallInfo, res *tools.Result) {
	c.ranUntil(call, res, time.Now())
}

func (c *slowCommands) ranUntil(call *agent.ToolCallInfo, res *tools.Result, end time.Time) {
	// The command's own time: the wait for an answer to its permission
	// prompt does not make it slow (Claude Code 2.1.358, live: parity run
	// bash/prompt.tui, approved after 30 s, has no reminder).
	if call.Name != "Bash" || res.Ran <= 0 || claudemodel.Canonical(call.Model) != "claude-opus-5-6" {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sess == nil {
		c.sess = map[string]*commandRound{}
	}
	r := c.sess[call.SessionID]
	if r == nil || r.turn != call.TurnID || r.iteration != call.Iteration {
		r = &commandRound{turn: call.TurnID, iteration: call.Iteration}
		c.sess[call.SessionID] = r
	}
	r.ran = append(r.ran, [2]time.Time{end.Add(-res.Ran), end})
}

// take reports, once, a session whose last commands were slow.
func (c *slowCommands) take(sessionID string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	r := c.sess[sessionID]
	delete(c.sess, sessionID)
	return r != nil && r.took() >= slowCommandAfter
}

// drop forgets a slow command: something else is told after its results.
func (c *slowCommands) drop(sessionID string) { c.take(sessionID) }

func (m *workspaceModule) slowCommandNotice(ctx context.Context, info agent.TurnInfo, announced string) (string, string, error) {
	if !m.s.slow.take(info.SessionID) || announced != "" {
		return "", announced, nil
	}
	if sess, err := m.s.SessionGet(ctx, info.SessionID); err == nil && sess.Kind == session.KindSubagent {
		return "", announced, nil // the main conversation only (live, zidle)
	}
	return SlowCommandText, "1", nil
}
