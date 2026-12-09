package application

import (
	"strconv"
	"strings"
)

// Claude Code's lastToolInfo for a running subagent (the spawn block's
// `⎿  …` line): when its last ended calls are two or more searches and
// reads, "Searching for N patterns, reading M files…"; otherwise the
// last ended call as "<tool>: <summary>".

// toolCallMark is one tool call of a running subagent turn.
type toolCallMark struct {
	kind  byte // 's' search, 'r' read, 0 other
	label string
}

// noteToolCall records that a session's turn started a tool call: the
// call before it has ended.
func (m *AgentsModule) noteToolCall(sessionID, turnID, tool, summary, command string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	a := m.activity[sessionID]
	if a.turn != turnID {
		a.turn, a.calls = turnID, nil
	}
	a.calls = append(a.calls, toolCallMark{kind: searchOrRead(tool, command), label: toolLabel(tool, summary)})
	if len(a.calls) > 64 {
		a.calls = a.calls[len(a.calls)-64:]
	}
	a.lastInfo = lastToolInfo(a.calls[:len(a.calls)-1])
	m.activity[sessionID] = a
}

func (m *AgentsModule) lastToolInfo(sessionID string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.activity[sessionID].lastInfo
}

// lastToolInfo is Claude Code's R1r over ended calls.
func lastToolInfo(done []toolCallMark) string {
	searches, reads := 0, 0
	for i := len(done) - 1; i >= 0; i-- {
		switch done[i].kind {
		case 's':
			searches++
		case 'r':
			reads++
		default:
			i = -1
		}
	}
	if searches+reads >= 2 {
		return searchReadText(searches, reads)
	}
	if n := len(done); n > 0 {
		return done[n-1].label
	}
	return ""
}

// searchReadText is Claude Code's xqs in the active form.
func searchReadText(searches, reads int) string {
	var parts []string
	if searches > 0 {
		w := "patterns"
		if searches == 1 {
			w = "pattern"
		}
		parts = append(parts, "Searching for "+strconv.Itoa(searches)+" "+w)
	}
	if reads > 0 {
		verb := "reading"
		if len(parts) == 0 {
			verb = "Reading"
		}
		w := "files"
		if reads == 1 {
			w = "file"
		}
		parts = append(parts, verb+" "+strconv.Itoa(reads)+" "+w)
	}
	return strings.Join(parts, ", ") + "…"
}

// searchOrRead classifies a call as Claude Code's isSearch / isRead.
func searchOrRead(tool, command string) byte {
	switch tool {
	case "Grep", "Glob", "ToolSearch":
		return 's'
	case "Read":
		return 'r'
	case "Bash":
		f := strings.Fields(command)
		if len(f) == 0 {
			return 0
		}
		switch f[0] {
		case "grep", "rg", "egrep", "fgrep", "ag", "ack", "find", "fd", "locate":
			return 's'
		case "cat", "head", "tail", "less", "more", "bat":
			return 'r'
		}
	}
	return 0
}

// toolLabel is "<tool>: <summary>" with Claude Code's user-facing tool
// names.
func toolLabel(tool, summary string) string {
	name := tool
	switch tool {
	case "Edit":
		name = "Update"
	}
	if summary == "" {
		return name
	}
	return name + ": " + summary
}
