package main

import (
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// transcriptUnsaved is the stderr line of a print run whose transcript
// file cannot be written, "" for another event (Claude Code 2.1.354,
// D354-32, capture cc-2.1.354/transcript-unsaved). Like Claude Code it
// says nothing when a file or a link is in the way of the folder. sxh
// keeps the conversation in its database: only the file misses it.
func transcriptUnsaved(e state.Event) string {
	var p struct {
		State  string `json:"state"`
		Root   string `json:"root"`
		Reason string `json:"reason"`
		Code   string `json:"code"`
	}
	if e.Type != "session.transcript_health" || e.Decode(&p) != nil || p.State != "failing" {
		return ""
	}
	why := p.Reason
	if p.Code != "" {
		why += ", " + p.Code
	}
	return term.Sanitize("Warning: sxh couldn't save this session's transcript under "+p.Root+" ("+why+"). "+
		"The session can be resumed, but its transcript file may miss some or all of this conversation. "+
		"Check that this system user can write to that folder and the folders and files in it. "+
		"To run without saving and without this warning, use --no-session-persistence.", term.Inline)
}
