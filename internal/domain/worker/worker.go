// Package worker defines the worker aggregate: an execution capacity that
// is assigned tasks by the control plane. Authoritative mutation of
// session state remains with the control plane; workers hold leases and
// fencing tokens (see internal/workers) so stale workers can never modify
// durable state.
package worker

import (
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/domain"
)

// Status enumerates worker lifecycle states.
type Status string

const (
	Starting Status = "STARTING"
	Idle     Status = "IDLE"
	Busy     Status = "BUSY"
	Stopping Status = "STOPPING"
	Stopped  Status = "STOPPED"
	Failed   Status = "FAILED"
)

func (s Status) String() string { return string(s) }

// Terminal reports whether the worker reached a final state.
func (s Status) Terminal() bool { return s == Stopped || s == Failed }

var transitions = map[Status][]Status{
	Starting: {Idle, Busy, Failed, Stopping},
	Idle:     {Busy, Stopping, Failed},
	Busy:     {Idle, Failed, Stopping},
	Stopping: {Stopped, Failed},
	Stopped:  {},
	Failed:   {},
}

// CanTransition reports whether from may move directly to to.
func CanTransition(from, to Status) bool {
	for _, t := range transitions[from] {
		if t == to {
			return true
		}
	}
	return false
}

// TransitionsFrom lists the allowed successors of from (for docs/tests).
func TransitionsFrom(from Status) []Status {
	out := make([]Status, len(transitions[from]))
	copy(out, transitions[from])
	return out
}

// Worker is the durable worker record.
type Worker struct {
	ID               string
	Type             string // embedded | process
	Status           Status
	CurrentExecution string
	LastHeartbeat    *time.Time
	LastError        string
	Metadata         map[string]string
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// New creates a worker in the STARTING state.
func New(typ string) *Worker {
	now := time.Now().UTC()
	return &Worker{
		ID:        domain.NewWorkerID(),
		Type:      typ,
		Status:    Starting,
		Metadata:  map[string]string{},
		CreatedAt: now,
		UpdatedAt: now,
	}
}

// Transition applies the worker state machine.
func (w *Worker) Transition(to Status) error {
	if !CanTransition(w.Status, to) {
		return fmt.Errorf("worker: invalid transition %s -> %s", w.Status, to)
	}
	w.Status = to
	w.UpdatedAt = time.Now().UTC()
	if to.Terminal() {
		w.CurrentExecution = ""
	}
	return nil
}

// Heartbeat records a liveness signal.
func (w *Worker) Heartbeat() {
	now := time.Now().UTC()
	w.LastHeartbeat = &now
	w.UpdatedAt = now
}

// Assign binds an execution to the worker.
func (w *Worker) Assign(executionID string) error {
	if w.Status != Idle {
		return fmt.Errorf("worker: cannot assign execution to worker in state %s", w.Status)
	}
	if err := w.Transition(Busy); err != nil {
		return err
	}
	w.CurrentExecution = executionID
	return nil
}

// Release clears the execution binding (worker becomes idle again).
func (w *Worker) Release() error {
	if w.Status != Busy {
		return fmt.Errorf("worker: cannot release worker in state %s", w.Status)
	}
	w.CurrentExecution = ""
	return w.Transition(Idle)
}

// Validate checks identifier and fields.
func (w *Worker) Validate() error {
	if err := domain.ValidID(domain.PrefixWorker, w.ID); err != nil {
		return err
	}
	if w.Type == "" {
		return fmt.Errorf("worker: type is required")
	}
	return nil
}

// ParseStatus converts a protocol string into a Status.
func ParseStatus(s string) (Status, error) {
	switch Status(s) {
	case Starting, Idle, Busy, Stopping, Stopped, Failed:
		return Status(s), nil
	}
	return "", fmt.Errorf("worker: unknown status %q", s)
}
