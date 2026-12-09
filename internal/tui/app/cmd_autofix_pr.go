package app

import (
	"encoding/json"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// /autofix-pr, as Claude Code 2.1.339 ("Monitor and autofix any issues
// with the current PR"): the first-use notice, the progress pane, and
// the daemon's agent.autofix_pr, which checks the branch and its PR with
// git and gh and starts a background agent of this session that watches
// the PR and pushes fixes (Claude Code starts a cloud session instead;
// docs/differences-from-cc.md). The agent shows in /tasks and stops like
// any background agent.
//
//	❯ /autofix-pr
//	  ⎿  Started autofix agent on feature-x (PR #42)
//	       → https://github.com/o/r/pull/42

// GateAutofixPR: agent.autofix_pr (feature autofix_pr).
const GateAutofixPR daemonlink.Gate = "autofix_pr"

// Claude Code's texts.
const (
	autofixCancelled  = "Autofix PR cancelled"
	autofixCancelNote = "sxh will stop the autofix agent if one started, or say so here if it can’t."
)

// autofixSeenPref is Claude Code's hasSeenAutofixPrChatOpsNotice.
var autofixSeenPref = prefs.G("hasSeenAutofixPrChatOpsNotice")

// autofixState is the start this client runs.
type autofixState struct {
	args      string
	running   bool
	cancelled bool
	errText   string
}

func autofixOf(m *Model) *autofixState { return feature[autofixState](m, "autofix_pr") }

// autofixResult is agent.autofix_pr's result.
type autofixResult struct {
	Kind           string `json:"kind"`
	Message        string `json:"message"`
	Code           string `json:"code"`
	PR             string `json:"pr"`
	URL            string `json:"url"`
	ChildSessionID string `json:"child_session_id"`
	Already        bool   `json:"already"`
}

func init() {
	daemonlink.RegisterGate(GateAutofixPR, []string{"agent.autofix_pr"})
	commands.Register(&commands.Command{
		Name: "autofix-pr", Description: dialogs.AutofixDescription, Gate: string(GateAutofixPR),
		Run: func(h commands.Host, args string) tea.Cmd { return modelOf(h).autofixPR(args) },
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case dialogs.AutofixConsentMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				if !msg.(dialogs.AutofixConsentMsg).Continue {
					return m.autofixSay(autofixCancelled, recSystem)
				}
				return tea.Batch(m.setPrefsThen(quietPref, prefs.Change{Pref: autofixSeenPref, Value: true}), m.autofixStart())
			}
		case dialogs.AutofixCancelMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.autofixCancel(msg.(dialogs.AutofixCancelMsg).Closed) }
		}
		return nil
	})
	// The spinner of the progress pane turns.
	RegisterDeadlineHook(func(m *Model) time.Time {
		if m.dlg.Get(dialogs.AutofixProgressID) != nil {
			return m.now.Add(120 * time.Millisecond)
		}
		return time.Time{}
	})
}

// autofixPR runs the command: the notice the first time, then the start.
func (m *Model) autofixPR(args string) tea.Cmd {
	st := autofixOf(m)
	st.args, st.cancelled, st.errText = args, false, ""
	seen := false
	if raw, ok := m.prefs.Raw(autofixSeenPref); ok {
		_ = json.Unmarshal(raw, &seen)
	}
	if !seen {
		return m.Push(dialogs.NewAutofixConsent())
	}
	return m.autofixStart()
}

func (m *Model) autofixSay(text string, o recOpts) tea.Cmd {
	return m.record("autofix-pr", autofixOf(m).args, text, o, noticeFallback(text))
}

// autofixStart opens the progress pane and asks the daemon.
func (m *Model) autofixStart() tea.Cmd {
	st := autofixOf(m)
	if st.running {
		return nil
	}
	st.running = true
	return tea.Batch(m.Push(dialogs.NewAutofixProgress()),
		call(m, "agent.autofix_pr", map[string]any{"session_id": m.sid(), "prompt": st.args},
			func(m *Model, r autofixResult, err error) tea.Cmd { return m.autofixDone(r, err) }))
}

// autofixDone takes the daemon's answer.
func (m *Model) autofixDone(r autofixResult, err error) tea.Cmd {
	st := autofixOf(m)
	st.running = false
	if st.cancelled {
		// Esc came first: an agent that started anyway is stopped.
		if err == nil && r.Kind == "ok" && r.ChildSessionID != "" && !r.Already {
			return call(m, "agent.cancel", map[string]any{"session_id": r.ChildSessionID}, func(m *Model, _ json.RawMessage, err error) tea.Cmd {
				if err != nil {
					return m.autofixSay("Couldn't stop the autofix agent "+r.ChildSessionID+": "+err.Error(), recSystem)
				}
				return nil
			})
		}
		return nil
	}
	m.dlg.Remove(dialogs.AutofixProgressID)
	switch {
	case err != nil:
		return m.autofixShowError("Couldn't start autofix: " + err.Error())
	case r.Kind == "error":
		return m.autofixShowError(r.Message)
	}
	return m.autofixSay(r.Message, recUser)
}

// autofixShowError shows the error in the pane until it is closed.
func (m *Model) autofixShowError(text string) tea.Cmd {
	st := autofixOf(m)
	st.errText = text
	d := dialogs.NewAutofixProgress()
	d.Err = text
	return m.Push(d)
}

// autofixCancel is Esc on the pane: the error is recorded when one was
// shown, else the start is cancelled.
func (m *Model) autofixCancel(closed bool) tea.Cmd {
	st := autofixOf(m)
	if closed {
		text := st.errText
		st.errText = ""
		return m.autofixSay(text, recUser)
	}
	st.cancelled = true
	if !st.running {
		return m.autofixSay(autofixCancelled, recSystem)
	}
	return m.autofixSay(autofixCancelled+". "+autofixCancelNote, recSystem)
}
