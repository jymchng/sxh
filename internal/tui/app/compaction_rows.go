package app

import (
	"encoding/json"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/anim"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Rows of the conversation for what the automatic compaction did
// without compacting (Claude Code 2.1.358, live, terminal probes t1 to
// t5 of 2026-12-29; OWN-122, COMPACT-30):
//
//	∷ Could not compact · summarization produced empty response
//	∷ Raised this conversation's auto-compact window from 400k to 631.7k tokens · /context to see why
//
// The first is written when automatic compaction is given up, at the
// third failure in a row, with the words of that failure: one or two
// failures show nothing (and no line under the prompt either). The
// second is written where the window was raised. Both stand after the
// group of tool calls they happened in ("Ran 5 shell commands", then
// the row): they do not cut it in two. They are built from the stored
// events session.compaction_failed and session.context_window_raised,
// so a resumed session shows them again.
const itemCompactionNotice = "compaction_notice"

// compactionGivenUp is the number of failures in a row after which
// Claude Code stops compacting and says so (its G6r, history's
// maxAutoFailures).
const compactionGivenUp = 3

func init() {
	state.Register("session.compaction_failed", func(s *state.Session, e state.Event) state.Change {
		var p struct {
			TurnID    string `json:"turn_id"`
			Automatic bool   `json:"automatic"`
			ErrorCode string `json:"error_code"`
			Reactive  bool   `json:"reactive"`
			Failures  *int   `json:"failures"`
		}
		if e.Decode(&p) != nil || !p.Automatic || p.ErrorCode == "" {
			return state.Change{}
		}
		if p.Reactive && p.Failures == nil {
			// Made for a refused request: never counted, by any daemon.
			return state.Change{}
		}
		n := countFailure(s, e, p.TurnID)
		if p.Failures != nil {
			n = *p.Failures
		}
		if n != compactionGivenUp {
			return state.Change{}
		}
		return putCompactionNotice(s, e, p.TurnID, "Could not compact \u00b7 "+p.ErrorCode)
	})
	state.Register("session.context_window_raised", func(s *state.Session, e state.Event) state.Change {
		var p struct {
			TurnID string `json:"turn_id"`
			From   int64  `json:"from_window"`
			To     int64  `json:"to_window"`
		}
		if e.Decode(&p) != nil || p.To <= p.From {
			return state.Change{}
		}
		return putCompactionNotice(s, e, p.TurnID, "Raised this conversation's auto-compact window from "+anim.FormatTokens(p.From)+
			" to "+anim.FormatTokens(p.To)+" tokens \u00b7 /context to see why")
	})
	transcript.RegisterItemRenderer(itemCompactionNotice, func(it *state.Item, c transcript.RenderCtx) []string {
		var n daemonlink.ModsNotice
		if json.Unmarshal(it.Content, &n) != nil {
			return nil
		}
		return transcript.NoticeRow(n.Text, c)
	})
	transcript.RegisterAfterGroup(itemCompactionNotice)
	// The rows stay in the conversation: both events are durable and
	// read back on every attach (resume, reconnect, a switch).
	RegisterAttachHook(func(m *Model) tea.Cmd {
		if !m.gate(gateCompactionRows) || m.sid() == "" {
			return nil
		}
		return m.replayTypes(m.sid(), 0, compactionRowEvents)
	})
}

// extCompactionFailures (map[string]compactionFailure, by event id) are
// the stored failures seen so far. A daemon that stores the failure
// without its count (before the field "failures") leaves the counting
// to the client; without it such a daemon's failures showed nothing at
// all, for the live event says that they are stored.
const extCompactionFailures = "compaction_failures"

type compactionFailure struct {
	turnID string
	at     time.Time
}

// countFailure notes a failure and returns how many of its turn there
// are up to it since the turn's last compaction. An event read back
// again on an attach is counted once.
func countFailure(s *state.Session, e state.Event, turnID string) int {
	seen, _ := s.Ext(extCompactionFailures).(map[string]compactionFailure)
	if seen == nil {
		seen = map[string]compactionFailure{}
		s.SetExt(extCompactionFailures, seen)
	}
	seen[e.ID] = compactionFailure{turnID: turnID, at: e.OccurredAt}
	var since time.Time
	for _, it := range s.Items() {
		if it.Type == ItemCompaction && it.TurnID == turnID && it.CreatedAt.After(since) && !it.CreatedAt.After(e.OccurredAt) {
			since = it.CreatedAt
		}
	}
	n := 0
	for _, f := range seen {
		if f.turnID == turnID && !f.at.Before(since) && !f.at.After(e.OccurredAt) {
			n++
		}
	}
	return n
}

// gateCompactionRows is the daemon's feature for the stored failure.
const gateCompactionRows = "compaction_failed_event"

var compactionRowEvents = []string{"session.compaction_failed", "session.context_window_raised"}

func putCompactionNotice(s *state.Session, e state.Event, turnID, text string) state.Change {
	content, _ := json.Marshal(daemonlink.ModsNotice{Text: text})
	it := state.Item{ID: "compaction-notice-" + e.ID, SessionID: s.Info().ID, TurnID: turnID, Type: itemCompactionNotice,
		Content: content, Seq: seqAt(s, turnID, e.OccurredAt), CreatedAt: e.OccurredAt}
	return s.PutLocalItem(&it)
}
