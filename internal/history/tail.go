package history

import (
	"sync"
	"time"
)

// Tail limits.
const (
	DefaultTailBytes = 64 << 10 // kept per call
	DefaultTailCalls = 256      // calls remembered per daemon
)

// Tail is the replayable end of one tool call's live output.
type Tail struct {
	SessionID string
	TurnID    string
	CallID    string
	Tool      string
	// Data is the newest output, both streams interleaved in arrival
	// order. Offset is the position of its first byte in the whole output
	// and Total the number of bytes seen so far, so Offset > 0 means the
	// beginning was dropped.
	Data   string
	Offset int64
	Total  int64
	// Done is true once the call finished; a finished tail is kept until
	// newer calls push it out.
	Done      bool
	UpdatedAt time.Time
	// Streams maps each stream (stdout, stderr) to the stream offset just
	// past its last chunk seen: a client continuing from the tail skips
	// tool.output events of that stream with a smaller offset.
	Streams map[string]int64
}

// TailStore keeps a bounded tail of the live output of recent tool calls
// in memory, so a client that attaches mid-call can paint what was already
// streamed. It is a convenience cache: the durable record of a tool call
// is its tool_result item, and after a daemon restart the store is empty.
type TailStore struct {
	mu       sync.Mutex
	maxBytes int
	maxCalls int
	calls    map[string]*tailBuf
	order    []string // call ids, oldest first
}

type tailBuf struct {
	Tail
	buf []byte
}

// NewTailStore builds a store (non-positive limits select the defaults).
func NewTailStore(maxBytes, maxCalls int) *TailStore {
	if maxBytes <= 0 {
		maxBytes = DefaultTailBytes
	}
	if maxCalls <= 0 {
		maxCalls = DefaultTailCalls
	}
	return &TailStore{maxBytes: maxBytes, maxCalls: maxCalls, calls: map[string]*tailBuf{}}
}

// Append adds an output chunk of a call.
func (s *TailStore) Append(sessionID, turnID, callID, tool, chunk string) {
	s.AppendStream(sessionID, turnID, callID, tool, "", -1, chunk)
}

// AppendStream adds an output chunk of one stream; streamOffset is the
// chunk's offset within that stream (negative = unknown).
func (s *TailStore) AppendStream(sessionID, turnID, callID, tool, stream string, streamOffset int64, chunk string) {
	if s == nil || callID == "" || chunk == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.calls[callID]
	if t == nil {
		t = &tailBuf{Tail: Tail{SessionID: sessionID, TurnID: turnID, CallID: callID, Tool: tool}}
		s.calls[callID] = t
		s.order = append(s.order, callID)
		for len(s.order) > s.maxCalls {
			delete(s.calls, s.order[0])
			s.order = s.order[1:]
		}
	}
	if stream != "" && streamOffset >= 0 {
		if t.Streams == nil {
			t.Streams = map[string]int64{}
		}
		t.Streams[stream] = streamOffset + int64(len(chunk))
	}
	t.buf = append(t.buf, chunk...)
	t.Total += int64(len(chunk))
	if over := len(t.buf) - s.maxBytes; over > 0 {
		// Drop whole UTF-8 sequences from the front.
		for over < len(t.buf) && !utf8Start(t.buf[over]) {
			over++
		}
		t.buf = append(t.buf[:0], t.buf[over:]...)
	}
	t.Offset = t.Total - int64(len(t.buf))
	t.UpdatedAt = time.Now().UTC()
}

// Finish marks a call's output complete.
func (s *TailStore) Finish(callID string) {
	if s == nil || callID == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if t := s.calls[callID]; t != nil {
		t.Done = true
		t.UpdatedAt = time.Now().UTC()
	}
}

// Get returns the tail of a call.
func (s *TailStore) Get(callID string) (Tail, bool) {
	if s == nil {
		return Tail{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	t := s.calls[callID]
	if t == nil {
		return Tail{}, false
	}
	out := t.Tail
	out.Data = string(t.buf)
	out.Streams = copyStreams(t.Streams)
	return out, true
}

// Running returns the tails of the session's calls that have not
// finished, oldest first.
func (s *TailStore) Running(sessionID string) []Tail {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Tail
	for _, id := range s.order {
		t := s.calls[id]
		if t == nil || t.Done || t.SessionID != sessionID {
			continue
		}
		cp := t.Tail
		cp.Data = string(t.buf)
		cp.Streams = copyStreams(t.Streams)
		out = append(out, cp)
	}
	return out
}

// DropSession forgets the tails of a session.
func (s *TailStore) DropSession(sessionID string) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	kept := s.order[:0]
	for _, id := range s.order {
		if t := s.calls[id]; t != nil && t.SessionID == sessionID {
			delete(s.calls, id)
			continue
		}
		kept = append(kept, id)
	}
	s.order = kept
}

func copyStreams(m map[string]int64) map[string]int64 {
	if len(m) == 0 {
		return nil
	}
	out := make(map[string]int64, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}
