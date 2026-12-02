// Package lifecycle defines the explicit actor lifecycle state machine.
// Transitions are validated centrally so every actor moves through the
// same observable, tested set of states.
package lifecycle

import "fmt"

// State enumerates actor lifecycle states.
type State int

const (
	// Created is the initial state after Spawn allocates the entry.
	Created State = iota
	// Starting covers OnStart hook execution.
	Starting
	// Running is the normal processing state.
	Running
	// Stopping begins graceful shutdown; the mailbox no longer accepts
	// new messages but queued work still completes.
	Stopping
	// Stopped is the terminal success state.
	Stopped
	// Failed is the terminal (or pre-restart) failure state.
	Failed
	// Restarting indicates the supervisor recreated the actor instance
	// after a failure; the mailbox is retained.
	Restarting
)

var names = map[State]string{
	Created:    "CREATED",
	Starting:   "STARTING",
	Running:    "RUNNING",
	Stopping:   "STOPPING",
	Stopped:    "STOPPED",
	Failed:     "FAILED",
	Restarting: "RESTARTING",
}

// String renders the state name.
func (s State) String() string {
	if n, ok := names[s]; ok {
		return n
	}
	return fmt.Sprintf("State(%d)", int(s))
}

// ParseState converts a state name back into a State.
func ParseState(s string) (State, error) {
	for st, name := range names {
		if name == s {
			return st, nil
		}
	}
	return Created, fmt.Errorf("lifecycle: unknown state %q", s)
}

var transitions = map[State][]State{
	Created:    {Starting, Failed, Stopping},
	Starting:   {Running, Failed, Stopping},
	Running:    {Stopping, Failed, Restarting},
	Restarting: {Running, Failed, Stopping},
	Stopping:   {Stopped, Failed},
	Stopped:    {},
	Failed:     {Restarting, Stopping, Stopped},
}

// CanTransition reports whether from may move directly to to.
func CanTransition(from, to State) bool {
	for _, t := range transitions[from] {
		if t == to {
			return true
		}
	}
	return false
}

// Terminal reports whether the state is final.
func (s State) Terminal() bool { return s == Stopped || s == Failed }

// TransitionsFrom returns the allowed target states (for docs/tests).
func TransitionsFrom(from State) []State {
	out := make([]State, len(transitions[from]))
	copy(out, transitions[from])
	return out
}

// Transition describes one observed state change.
type Transition struct {
	ActorID   string
	From, To  State
	Reason    string
	Timestamp int64 // unix nanos, UTC
}

// Observer receives lifecycle transitions; it must not block.
type Observer func(Transition)
