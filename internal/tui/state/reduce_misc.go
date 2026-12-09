package state

import "time"

// Usage and events the TUI records but does not render.

func init() {
	Register("usage.recorded", reduceUsage)
	Register("usage.estimated", reduceUsageEstimated)
	Register("provider.retrying", reduceProviderRetrying)
	// Known durable events with nothing to mirror (explicit ignore list for
	// the contract test).
	for _, typ := range []string{"checkpoint.taken", "artifact.stored", "process.output"} {
		Register(typ, reduceNoop)
	}
}

// reduceUsage handles usage.recorded {turn_id, provider, model,
// input_tokens, output_tokens, cache_read_tokens, cache_write_tokens,
// duration_ms}. Totals come only from these records (plan D19).
func reduceUsage(s *Session, e Event) Change {
	var r UsageRecord
	if err := e.Decode(&r); err != nil {
		return Change{}
	}
	s.usage.Add(r)
	if r.Purpose == UsagePurposeAutoMode {
		// The classifier's tokens count in the session's totals only:
		// the session's model and the turn's own count stay.
		return Change{Usage: true}
	}
	if r.Model != "" {
		s.model = r.Model
	}
	if r.Provider != "" {
		s.provider = r.Provider
	}
	if t := s.turns[r.TurnID]; t != nil {
		t.Usage.Add(r)
		if r.Model != "" {
			t.Model = r.Model
		}
		t.Rev = s.nextRev()
	}
	// The record replaces the estimate of the call it reports.
	if st := s.streams[r.TurnID]; st != nil && st.EstTokens != 0 {
		st.EstTokens = 0
		st.Rev = s.nextRev()
	}
	return Change{Usage: true, Turns: true}
}

// reduceUsageEstimated handles ephemeral usage.estimated {turn_id,
// output_tokens, approximate}: the output of the model call streaming
// now, as the daemon estimates it (plan D19: the figure is the daemon's).
func reduceUsageEstimated(s *Session, e Event) Change {
	var p struct {
		TurnID       string `json:"turn_id"`
		OutputTokens int64  `json:"output_tokens"`
	}
	_ = e.Decode(&p)
	if p.TurnID == "" || p.OutputTokens <= 0 {
		return Change{}
	}
	if t := s.turns[p.TurnID]; t != nil && IsTerminalTurn(t.Status) {
		return Change{}
	}
	st := s.stream(p.TurnID)
	st.EstTokens = p.OutputTokens
	st.Retry = nil
	st.Rev = s.nextRev()
	return Change{Stream: true}
}

// reduceProviderRetrying handles ephemeral provider.retrying {turn_id,
// attempt, max_attempts, delay_ms, kind, error}.
func reduceProviderRetrying(s *Session, e Event) Change {
	var p struct {
		TurnID  string `json:"turn_id"`
		Attempt int    `json:"attempt"`
		Max     int    `json:"max_attempts"`
		DelayMs int64  `json:"delay_ms"`
		Kind    string `json:"kind"`
		Error   string `json:"error"`
	}
	_ = e.Decode(&p)
	if p.TurnID == "" {
		return Change{}
	}
	if t := s.turns[p.TurnID]; t != nil && IsTerminalTurn(t.Status) {
		return Change{}
	}
	st := s.stream(p.TurnID)
	// The failed attempt's partial output is void.
	st.EstTokens = 0
	st.Retry = &Retry{Attempt: p.Attempt, Max: p.Max, Delay: time.Duration(p.DelayMs) * time.Millisecond, Kind: p.Kind, Error: p.Error, At: e.At()}
	st.Rev = s.nextRev()
	return Change{Stream: true}
}
