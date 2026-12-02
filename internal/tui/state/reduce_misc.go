package state

// Usage, workers and events the TUI records but does not render.

func init() {
	Register("usage.recorded", reduceUsage)
	for _, typ := range []string{"worker.started", "worker.stopped", "worker.failed", "worker.recovered"} {
		Register(typ, reduceWorker)
	}
	// Known durable events with nothing to mirror (explicit ignore list for
	// the contract test).
	for _, typ := range []string{"checkpoint.taken", "artifact.stored", "worker.heartbeat", "process.output"} {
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
	return Change{Usage: true, Turns: true}
}

// reduceWorker handles worker.* {worker_id|id, status, current_execution}.
func reduceWorker(s *Session, e Event) Change {
	var p struct {
		WorkerID         string `json:"worker_id"`
		ID               string `json:"id"`
		Type             string `json:"type"`
		Status           string `json:"status"`
		CurrentExecution string `json:"current_execution"`
		Error            string `json:"error"`
	}
	_ = e.Decode(&p)
	id := p.WorkerID
	if id == "" {
		id = p.ID
	}
	if id == "" {
		return Change{}
	}
	w := s.workers[id]
	if w == nil {
		w = &Worker{ID: id, CreatedAt: e.At()}
		s.workers[id] = w
	}
	if p.Type != "" {
		w.Type = p.Type
	}
	if p.Status != "" {
		w.Status = p.Status
	}
	w.CurrentExecution = p.CurrentExecution
	if p.Error != "" {
		w.LastError = p.Error
	}
	w.UpdatedAt = e.At()
	return Change{Workers: true}
}
