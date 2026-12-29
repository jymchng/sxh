package app

import (
	"encoding/json"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/tui/state"
)

// model.fallback (feature model_fallback): the turn's model stayed
// overloaded or is not available, and the rest of the turn runs on the
// fallback model. Claude Code 2.1.337 puts its notice in the conversation
// as a warning system line at that point of the turn ("Switched to X due
// to high demand for Y", "Switched to X because Y is not available"); the
// daemon sends that text as `notice`. An older daemon without it gets the
// same words built from from/to and the reason.
func init() {
	state.Register("model.fallback", func(s *state.Session, e state.Event) state.Change {
		var p struct {
			TurnID string `json:"turn_id"`
			From   struct {
				Model string `json:"model"`
			} `json:"from"`
			To struct {
				Model string `json:"model"`
			} `json:"to"`
			Reason         string `json:"reason"`
			FallbackReason string `json:"fallback_reason"`
			ErrorKind      string `json:"error_kind"`
			Notice         string `json:"notice"`
		}
		if e.Decode(&p) != nil {
			return state.Change{}
		}
		text := strings.TrimSpace(p.Notice)
		if text == "" {
			text = fallbackNotice(firstNonEmpty(p.FallbackReason, p.ErrorKind, p.Reason), p.From.Model, p.To.Model)
		}
		if text == "" {
			return state.Change{}
		}
		content, _ := json.Marshal(map[string]string{"text": text, "level": "warning", "subtype": "model_fallback"})
		it := state.Item{ID: "model-fallback-" + e.ID, SessionID: s.Info().ID, TurnID: p.TurnID,
			Type: state.ItemSystem, Content: content, Seq: seqAt(s, p.TurnID, e.OccurredAt), CreatedAt: e.OccurredAt}
		return s.PutLocalItem(&it)
	})
	// The line stays in the conversation as Claude Code keeps it in its
	// transcript: model.fallback is a durable event of the session's
	// log, read back on every attach (resume, reconnect, a switch).
	RegisterAttachHook(func(m *Model) tea.Cmd {
		if !m.gate("model_fallback") || m.sid() == "" {
			return nil
		}
		return m.replayTypes(m.sid(), 0, []string{"model.fallback"})
	})
}

// seqAt is the conversation seq a row built from an event of a turn
// takes so that it stands at the event's point of the turn: the seq of
// the turn's newest item made at or before the event (the sort is
// stable, so the row lands after it), else of the turn's prompt. Items
// sort by conversation seq; an event's sequence is another number
// space (it counts every event of the daemon's log), and a row that
// took it sorted below everything that came later in the conversation.
func seqAt(s *state.Session, turnID string, at time.Time) int64 {
	seq := promptSeq(s, turnID)
	if turnID == "" || at.IsZero() {
		return seq
	}
	for _, it := range s.Items() {
		if it.TurnID == turnID && it.Seq > seq && !it.CreatedAt.IsZero() && !it.CreatedAt.After(at) &&
			!strings.HasPrefix(it.ID, "model-fallback-") && !strings.HasPrefix(it.ID, "compaction-notice-") {
			seq = it.Seq
		}
	}
	return seq
}

// fallbackPage is the events.replay page size for replayTypes.
const fallbackPage = 500

// replayTypes reads the session's events of the given types after seq
// (model.fallback, skills.announced, …) and applies them as a replay
// (no new-item counters, no hooks).
func (m *Model) replayTypes(sid string, after int64, types []string) tea.Cmd {
	params := map[string]any{"session_id": sid, "after": after, "limit": fallbackPage, "types": types}
	type page struct {
		Events []events.Envelope `json:"events"`
	}
	return call(m, "events.replay", params, func(m *Model, p page, err error) tea.Cmd {
		if err != nil || len(p.Events) == 0 {
			return nil
		}
		if sid != m.sid() {
			return nil
		}
		// The events are at or below the snapshot's cursor: Apply would
		// drop them as duplicates (and a filtered page must not move the
		// cursor), so they go straight to their reducers, which put their
		// rows by id (reading twice adds nothing).
		var ch state.Change
		last := after
		for _, env := range p.Events {
			ch = ch.Merge(m.s.ApplyEphemeral(state.Event{Envelope: env, Received: time.Now()}))
			last = max(last, env.Sequence)
		}
		ch.NewItems = 0
		m.tr.Sync(m.s, ch)
		var cmd tea.Cmd
		if len(p.Events) >= fallbackPage && last > after {
			cmd = tea.Batch(cmd, m.replayTypes(sid, last, types))
		}
		return cmd
	})
}

// fallbackNotice is Claude Code's notice for a reason (its Av()).
func fallbackNotice(reason, from, to string) string {
	if from == "" || to == "" {
		return ""
	}
	switch reason {
	case "model_not_found", "permission_denied", "model_blocked", "unavailable", "not_found":
		return "Switched to " + to + " because " + from + " is not available"
	case "last_resort":
		return "Switched to " + to + " because " + from + " returned an error that could not be retried"
	}
	return "Switched to " + to + " due to high demand for " + from
}

func firstNonEmpty(xs ...string) string {
	for _, x := range xs {
		if x != "" {
			return x
		}
	}
	return ""
}
