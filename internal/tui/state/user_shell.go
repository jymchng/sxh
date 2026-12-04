package state

import (
	"encoding/json"
	"strings"
	"time"
)

// "!" shell commands (BE-D1 session.shell). While a command runs, the
// daemon streams ephemeral process.output events: {shell_id, command,
// started:true} once, then {shell_id, stream, chunk}. The finished command
// lands as a durable user_shell item ({shell_id, command, stdout, stderr,
// exit_code, truncated, timed_out, duration_ms}); a command run while a
// turn is active is deferred (user_shell.deferred) and its item appended
// when the turn ends. The live overlay is kept in Ext and dropped when
// the item arrives.

// ItemUserShell is the item type of a user "!" command.
const ItemUserShell = "user_shell"

// LiveShell is a "!" command whose output is streaming.
type LiveShell struct {
	ID       string
	Command  string
	Started  time.Time
	Output   string // the newest liveShellMax bytes of stdout and stderr, in arrival order
	Deferred bool   // the item waits for the active turn to end
	Rev      int64
}

const (
	extLiveShells = "user_shell.live"
	liveShellMax  = 16 << 10
)

func init() {
	Register("process.output", reduceShellOutput)
	Register("user_shell.deferred", reduceShellDeferred)
	Register("message.created", reduceShellItem)
}

func liveShells(s *Session) map[string]*LiveShell {
	m, _ := s.Ext(extLiveShells).(map[string]*LiveShell)
	if m == nil {
		m = map[string]*LiveShell{}
		s.SetExt(extLiveShells, m)
	}
	return m
}

// LiveShells returns the running "!" commands, oldest first.
func (s *Session) LiveShells() []*LiveShell {
	m, _ := s.Ext(extLiveShells).(map[string]*LiveShell)
	out := make([]*LiveShell, 0, len(m))
	for _, l := range m {
		out = append(out, l)
	}
	for i := 1; i < len(out); i++ { // tiny: insertion sort by start, then id
		for j := i; j > 0 && (out[j].Started.Before(out[j-1].Started) || (out[j].Started.Equal(out[j-1].Started) && out[j].ID < out[j-1].ID)); j-- {
			out[j], out[j-1] = out[j-1], out[j]
		}
	}
	return out
}

// LiveShell returns the running command with this shell id (nil if none).
func (s *Session) LiveShell(id string) *LiveShell {
	m, _ := s.Ext(extLiveShells).(map[string]*LiveShell)
	return m[id]
}

// reduceShellOutput handles process.output for "!" commands; events
// without a shell_id (other processes) change nothing.
func reduceShellOutput(s *Session, e Event) Change {
	var p struct {
		ShellID string `json:"shell_id"`
		Command string `json:"command"`
		Started bool   `json:"started"`
		Ended   bool   `json:"ended"`
		Chunk   string `json:"chunk"`
	}
	if err := e.Decode(&p); err != nil || p.ShellID == "" {
		return Change{}
	}
	if p.Ended {
		// Interrupted (session.shell_cancel): no item follows.
		if m, _ := s.Ext(extLiveShells).(map[string]*LiveShell); m[p.ShellID] != nil {
			delete(m, p.ShellID)
			s.nextRev()
			return Change{Stream: true}
		}
		return Change{}
	}
	if s.hasShellItem(p.ShellID) {
		return Change{} // late chunk after the item landed
	}
	m := liveShells(s)
	l := m[p.ShellID]
	if l == nil {
		l = &LiveShell{ID: p.ShellID, Started: e.At()}
		m[p.ShellID] = l
	}
	if p.Command != "" {
		l.Command = p.Command
	}
	if p.Chunk != "" {
		l.Output += p.Chunk
		if len(l.Output) > liveShellMax {
			cut := len(l.Output) - liveShellMax
			if i := strings.IndexByte(l.Output[cut:], '\n'); i >= 0 {
				cut += i + 1
			}
			l.Output = l.Output[cut:]
		}
	}
	l.Rev = s.nextRev()
	return Change{Stream: true}
}

// reduceShellDeferred handles user_shell.deferred {shell_id, ...}.
func reduceShellDeferred(s *Session, e Event) Change {
	var p struct {
		ShellID string `json:"shell_id"`
		Command string `json:"command"`
	}
	if err := e.Decode(&p); err != nil || p.ShellID == "" {
		return Change{}
	}
	if s.hasShellItem(p.ShellID) {
		return Change{}
	}
	m := liveShells(s)
	l := m[p.ShellID]
	if l == nil {
		l = &LiveShell{ID: p.ShellID, Command: p.Command, Started: e.At()}
		m[p.ShellID] = l
	}
	l.Deferred = true
	l.Rev = s.nextRev()
	return Change{Stream: true}
}

// reduceShellItem drops the live overlay when the user_shell item lands.
func reduceShellItem(s *Session, e Event) Change {
	if e.Item == nil || e.Item.Type != ItemUserShell {
		return Change{}
	}
	id := shellIDOf(e.Item)
	m, _ := s.Ext(extLiveShells).(map[string]*LiveShell)
	if _, ok := m[id]; !ok {
		return Change{}
	}
	delete(m, id)
	return Change{Stream: true}
}

func (s *Session) hasShellItem(id string) bool {
	for i := len(s.items) - 1; i >= 0 && i >= len(s.items)-50; i-- {
		if it := s.items[i]; it.Type == ItemUserShell && shellIDOf(it) == id {
			return true
		}
	}
	return false
}

func shellIDOf(it *Item) string {
	var c struct {
		ShellID string `json:"shell_id"`
	}
	_ = json.Unmarshal(it.Content, &c)
	return c.ShellID
}
