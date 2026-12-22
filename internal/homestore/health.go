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

// unsavedTranscript is a session whose transcript cannot be written: why,
// and the turn its clients were last told in.
type unsavedTranscript struct {
	turn   string
	health TranscriptHealth
}

// transcriptHealth is the health of a session's transcript when it cannot
// be written (nil when it can), for storage.status.
func (m *Module) transcriptHealth(sessionID string) *TranscriptHealth {
	m.mu.Lock()
	defer m.mu.Unlock()
	if u, ok := m.unsaved[sessionID]; ok {
		return &u.health
	}
	return nil
}

// tellAgain reports whether a failure last told in the turn told is told
// again in turnID.
func tellAgain(told, turnID string, turnEnded bool) bool { return turnEnded || turnID != told }

// noteHealth tells the session's clients how the write of its transcript
// went (under mu). A failure is told again in each turn, for a client
// that attached after the first one (a print run), and at its end.
func (m *Module) noteHealth(ctx context.Context, sessionID string, err error, turnEnded bool) {
	last, was := m.unsaved[sessionID]
	if err == nil && !was {
		return
	}
	dir, turnID := "", ""
	if sess, gerr := m.app.SessionGet(ctx, sessionID); gerr == nil && sess != nil {
		if turnID = sess.CurrentTurnID; err != nil && was && !tellAgain(last.turn, turnID, turnEnded) {
			return
		}
		path, _ := m.placeIn(ctx, m.view, sess)
		dir = filepath.Dir(path)
	}
	h := transcriptHealthOf(err, dir, m.layout.Root)
	if err == nil {
		delete(m.unsaved, sessionID)
	} else {
		if m.unsaved == nil {
			m.unsaved = map[string]unsavedTranscript{}
		}
		m.unsaved[sessionID] = unsavedTranscript{turn: turnID, health: h}
	}
	m.app.Events().Ephemeral(ctx, sessionID, EventTranscriptHealth, map[string]any{
		"state": h.State, "dir": h.Dir, "root": h.Root, "reason": h.Reason, "code": h.Code,
	})
}
