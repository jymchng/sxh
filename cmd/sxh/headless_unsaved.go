package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/sxh-io/sxh/internal/tui/term"
)

// sayUnsaved warns on stderr, once a run, that the session's transcript
// cannot be written; health is the payload of session.transcript_health.
func (r headlessRun) sayUnsaved(health json.RawMessage) {
	if r.unsavedTold == nil || *r.unsavedTold {
		return
	}
	if msg := transcriptUnsaved(health); msg != "" {
		*r.unsavedTold = true
		fmt.Fprintln(r.errw, msg)
	}
}

// tellUnsaved asks for the transcript's health at the end of the run: a
// short run can miss the event.
func (r headlessRun) tellUnsaved(ctx context.Context) {
	if !r.caps.Features["transcript_health"] || r.unsavedTold == nil || *r.unsavedTold {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
	defer cancel()
	var st struct {
		Session struct {
			Health json.RawMessage `json:"transcript_health"`
		} `json:"session"`
	}
	if r.link.Call(ctx, "storage.status", map[string]any{"session_id": r.sid}, &st) == nil && len(st.Session.Health) > 0 {
		r.sayUnsaved(st.Session.Health)
	}
}

// transcriptUnsaved is the stderr line of a print run whose transcript
// file cannot be written, "" while it can (Claude Code 2.1.354,
// D354-32, capture cc-2.1.354/transcript-unsaved). Like Claude Code it
// says nothing when a file or a link is in the way of the folder. sxh
// keeps the conversation in its database: only the file misses it.
func transcriptUnsaved(health json.RawMessage) string {
	var p struct {
		State  string `json:"state"`
		Root   string `json:"root"`
		Reason string `json:"reason"`
		Code   string `json:"code"`
	}
	if json.Unmarshal(health, &p) != nil || p.State != "failing" {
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
