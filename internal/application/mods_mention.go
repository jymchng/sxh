package application

// prompt.mention (docs/mods/api-surface.md; d.ts PromptMentionInput):
// once per path a prompt names after an "@", a directory aside, before
// the engine reads it. next(e) reads e.path (offset, limit) and resolves
// {type}: "file", "already_read_file", or null when nothing was attached
// (no file there, too large, unreadable). A hook may rewrite what is
// read, add context blocks the model reads after the prompt, or answer
// {deny} to drop the file. A deny rule on the path a hook passed on is
// core's deny.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/jsrt"
	"github.com/sxh-io/sxh/internal/mods/host"
	modev "github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/tools"
)

// mentionContextMax bounds one context block of a prompt.mention answer;
// mentionContextTotal all of them.
const (
	mentionContextMax   = 100_000
	mentionContextTotal = 200_000
)

// modsMentionHooked reports whether a mod hooks prompt.mention for the
// session.
func (s *Services) modsMentionHooked(ctx context.Context, sessionID string) bool {
	r, _ := s.modsHooked(ctx, sessionID, "prompt.mention")
	return r != nil
}

// modsMentionFile attaches one mentioned file through prompt.mention.
func (s *Services) modsMentionFile(ctx context.Context, ex *tools.Executor, sess *session.Session, tr *turn.Turn, cwd, mention, abs string, ref mentionRef, readBefore bool, out *mentionRead) {
	r, agentID := s.modsHooked(ctx, sess.ID, "prompt.mention")
	if r == nil {
		if st, err := os.Stat(abs); err == nil && !st.IsDir() {
			s.attachFile(ctx, ex, sess.ID, tr.ID, cwd, abs, st.Size(), ref, readBefore, out)
		}
		return
	}
	read := &mentionRead{}
	res, err := r.h.Dispatch(ctx, host.Event{Name: "prompt.mention", AgentID: agentID,
		Input: modev.PromptMention(mention, abs, ref.offset, ref.limit, agentID),
		Core: func(ctx context.Context, e host.Value) (host.Value, error) {
			path := jsrt.StringField(e, "path")
			if path == "" {
				path = abs
			}
			if !filepath.IsAbs(path) {
				path = filepath.Join(cwd, path)
			}
			path = filepath.Clean(path)
			at := mentionRef{path: path, offset: intField(e, "offset"), limit: intField(e, "limit")}
			if !ex.Allowed(ctx, readCall(sess.ID, tr.ID, path)) {
				return jsrt.NewObject("deny", "a deny rule covers "+path), nil
			}
			st, err := os.Stat(path)
			if err != nil || st.IsDir() {
				return jsrt.NewObject("type", nil), nil
			}
			again := readBefore && path == abs
			s.attachFile(ctx, ex, sess.ID, tr.ID, cwd, path, st.Size(), at, again, read)
			switch {
			case len(read.texts) == 0 && len(read.images) == 0:
				return jsrt.NewObject("type", nil), nil
			case again:
				return jsrt.NewObject("type", "already_read_file"), nil
			}
			return jsrt.NewObject("type", "file"), nil
		}})
	if err != nil {
		// A hook that throws or outlasts its budget is skipped: the
		// file is read as if it were not there.
		if st, serr := os.Stat(abs); serr == nil && !st.IsDir() {
			s.attachFile(ctx, ex, sess.ID, tr.ID, cwd, abs, st.Size(), ref, readBefore, out)
		}
		return
	}
	if d, ok := jsrt.Field(res, "deny"); ok {
		if why, isStr := d.(string); isStr {
			s.log.Debug("mods: prompt.mention denied", "session", sess.ID, "mention", mention, "reason", why)
			return
		}
	}
	mergeMention(out, read)
	_, blocks := modev.Entered(res)
	total := 0
	for _, b := range blocks {
		if len(b) > mentionContextMax {
			b = b[:mentionContextMax]
		}
		if total+len(b) > mentionContextTotal {
			break
		}
		total += len(b)
		out.notes = append(out.notes, b)
	}
}

// mergeMention appends what one mention read to the prompt's reads.
func mergeMention(dst, src *mentionRead) {
	for _, im := range src.images {
		im.At += len(dst.texts)
		dst.images = append(dst.images, im)
	}
	dst.texts = append(dst.texts, src.texts...)
	dst.notes = append(dst.notes, src.notes...)
	dst.tooLarge = append(dst.tooLarge, src.tooLarge...)
	dst.resources = append(dst.resources, src.resources...)
	dst.asks = append(dst.asks, src.asks...)
	dst.rows = append(dst.rows, src.rows...)
	dst.resourceRows = append(dst.resourceRows, src.resourceRows...)
}

// readCall is the Read call a mention makes (a deny rule decides it).
func readCall(sessionID, turnID, path string) tools.Call {
	raw, _ := json.Marshal(readInput{FilePath: path})
	return tools.Call{SessionID: sessionID, TurnID: turnID, RequestedBy: "mention", Name: "Read", Input: raw}
}

// intField is a whole number field of e (0 when absent).
func intField(e host.Value, k string) int {
	v, ok := jsrt.Field(e, k)
	if !ok {
		return 0
	}
	if f, isNum := v.(float64); isNum && f > 0 {
		return int(f)
	}
	return 0
}
