package homestore

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/server"
)

// A transcript that cannot be written is told to the clients (Claude Code
// 2.1.354, D354-32; captures cc-2.1.354/transcript-unsaved), not only to
// the daemon's log. The conversation itself is in the database and is not
// lost: the file is written whole once its place is free again.

// EventTranscriptHealth (ephemeral) says whether a session's transcript
// file can be written: TranscriptHealth. It comes when that changes, and
// at each turn's end while it cannot.
const EventTranscriptHealth = "session.transcript_health"

// FeatureTranscriptHealth advertises EventTranscriptHealth.
const FeatureTranscriptHealth = "transcript_health"

// States of a TranscriptHealth.
const (
	transcriptOK      = "ok"
	transcriptBlocked = "blocked" // a file or a broken link is in the way
	transcriptFailing = "failing" // Reason: "permission denied", Code: "EACCES"
)

// TranscriptHealth is the payload of EventTranscriptHealth.
type TranscriptHealth struct {
	State string `json:"state"`
	// Dir is the project folder the file belongs in, "~" for the home
	// directory; Root the daemon's directory.
	Dir    string `json:"dir,omitempty"`
	Root   string `json:"root,omitempty"`
	Reason string `json:"reason,omitempty"`
	Code   string `json:"code,omitempty"`
}

func init() {
	event.RegisterEphemeral(EventTranscriptHealth)
	server.RegisterFeatures(FeatureTranscriptHealth)
}

// transcriptHealthOf is what err, of writing a file of dir, says.
func transcriptHealthOf(err error, dir, root string) TranscriptHealth {
	if err == nil {
		return TranscriptHealth{State: transcriptOK}
	}
	h := TranscriptHealth{State: transcriptFailing, Dir: homePath(dir), Root: root, Reason: err.Error()}
	var no syscall.Errno
	if !errors.As(err, &no) {
		return h
	}
	switch no {
	case syscall.ENOTDIR, syscall.EEXIST, syscall.ENOENT, syscall.EISDIR, syscall.ELOOP:
		h.State, h.Reason = transcriptBlocked, ""
		return h
	}
	h.Reason = no.Error()
	for code, name := range map[syscall.Errno]string{syscall.EACCES: "EACCES", syscall.EPERM: "EPERM", syscall.ENOSPC: "ENOSPC",
		syscall.EDQUOT: "EDQUOT", syscall.EROFS: "EROFS", syscall.EIO: "EIO", syscall.EMFILE: "EMFILE", syscall.ENAMETOOLONG: "ENAMETOOLONG"} {
		if no == code {
			h.Code = name
		}
	}
	return h
}

// homePath is path with the home directory as "~".
func homePath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		if rest, ok := strings.CutPrefix(path, home+string(filepath.Separator)); ok {
			return "~" + string(filepath.Separator) + rest
		}
	}
	return path
}

// noteHealth tells the session's clients how the write of its transcript
// went (under mu).
func (m *Module) noteHealth(ctx context.Context, sessionID string, err error, turnEnded bool) {
	was := m.unsaved[sessionID]
	if err == nil && !was {
		return
	}
	if err != nil && was && !turnEnded {
		return
	}
	dir := ""
	if sess, gerr := m.app.SessionGet(ctx, sessionID); gerr == nil && sess != nil {
		path, _ := m.placeIn(ctx, m.view, sess)
		dir = filepath.Dir(path)
	}
	if err == nil {
		delete(m.unsaved, sessionID)
	} else {
		if m.unsaved == nil {
			m.unsaved = map[string]bool{}
		}
		m.unsaved[sessionID] = true
	}
	h := transcriptHealthOf(err, dir, m.layout.Root)
	m.app.Events().Ephemeral(ctx, sessionID, EventTranscriptHealth, map[string]any{
		"state": h.State, "dir": h.Dir, "root": h.Root, "reason": h.Reason, "code": h.Code,
	})
}
