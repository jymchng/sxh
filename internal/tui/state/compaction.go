package state

import "time"

// Compaction state (BE-B, docs/protocol/history.md §1): the ephemeral
// session.compacting phase and the durable session.compacted result.
//
// Ext keys:
//   - "compacting" (*Compacting): an automatic or manual compaction in
//     progress, or the last failure (shown briefly in the footer).
const ExtCompacting = "compacting"

// Compacting is the live compaction state.
type Compacting struct {
	Active    bool
	Automatic bool
	TurnID    string
	Error     string    // last failure (phase "failed")
	Worded    bool      // Error is Claude Code's own word for the failure (error_code)
	Stored    bool      // the failure is also a stored event (session.compaction_failed)
	At        time.Time // when the phase was received
}

// CompactionContent is the content of a `compaction` item.
type CompactionContent struct {
	Summary         string `json:"summary"`
	FromSeq         int64  `json:"from_seq"`
	ThroughSeq      int64  `json:"through_seq"`
	TokensBefore    int64  `json:"tokens_before"`
	TokensAfter     int64  `json:"tokens_after"`
	TokensEstimated bool   `json:"tokens_estimated"`
	Automatic       bool   `json:"automatic"`
	Scope           string `json:"scope"`
	AnchorTurnID    string `json:"anchor_turn_id,omitempty"`
	Instructions    string `json:"instructions,omitempty"`
	Provider        string `json:"provider,omitempty"`
	Model           string `json:"model,omitempty"`
	// Kept: messages from before the compaction follow the summary.
	Kept bool `json:"kept,omitempty"`
	// TranscriptPath, NoResume, Trigger and Truncated word the text the
	// model reads with the summary (history.SummaryText).
	TranscriptPath string `json:"transcript_path,omitempty"`
	NoResume       bool   `json:"no_resume,omitempty"`
	Trigger        string `json:"trigger,omitempty"`
	Truncated      bool   `json:"truncated,omitempty"`
}

func init() {
	Register("session.compacting", reduceCompacting)
	Register("session.compacted", reduceCompacted)
	for _, t := range []string{"turn.completed", "turn.failed", "turn.cancelled", "turn.interrupted"} {
		Register(t, reduceCompactionTurnEnd)
	}
}

// CompactingState returns the live compaction state (nil when none).
func CompactingState(s *Session) *Compacting {
	c, _ := s.Ext(ExtCompacting).(*Compacting)
	return c
}

func reduceCompacting(s *Session, e Event) Change {
	var p struct {
		TurnID    string `json:"turn_id"`
		Automatic bool   `json:"automatic"`
		Phase     string `json:"phase"`
		Error     string `json:"error"`
		ErrorCode string `json:"error_code"`
		Stored    bool   `json:"stored"`
	}
	if err := e.Decode(&p); err != nil {
		return Change{}
	}
	c := &Compacting{Automatic: p.Automatic, TurnID: p.TurnID, At: e.Received, Stored: p.Stored}
	switch p.Phase {
	case "started":
		c.Active = true
	case "failed":
		c.Error = p.Error
		if p.Automatic && p.ErrorCode != "" {
			// Claude Code's own words for the failure (feature
			// compacting_error_code).
			c.Error, c.Worded = p.ErrorCode, true
		}
		if c.Error == "" {
			c.Error = "compaction failed"
		}
	default:
		return Change{}
	}
	s.SetExt(ExtCompacting, c)
	return Change{Session: true}
}

func reduceCompacted(s *Session, e Event) Change {
	if c := CompactingState(s); c != nil {
		s.SetExt(ExtCompacting, nil)
	}
	return Change{Session: true}
}

// reduceCompactionTurnEnd clears a compaction left active by a turn that
// ended (a manual compaction turn, or a running turn after an inline one).
func reduceCompactionTurnEnd(s *Session, e Event) Change {
	var p struct {
		Status string `json:"status"`
	}
	_ = e.Decode(&p)
	if p.Status == TurnRunning || p.Status == TurnWaitingForApproval {
		return Change{} // approval-window transitions, not an end
	}
	if c := CompactingState(s); c != nil && c.Active {
		s.SetExt(ExtCompacting, nil)
		return Change{Session: true}
	}
	return Change{}
}
