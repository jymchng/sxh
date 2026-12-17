package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/term"
)

// Claude Code's resume options, on session.rewind (a message id is a
// conversation item id, or a turn id):
//   --resume-session-at <id>  keep the conversation up to and including
//                             that message, hide what follows (a tool
//                             call keeps its result)
//   --resume-drops-turn <id>  hide the turn of that message and what follows
//   --rewind-files <id>       restore the files to their state before the
//                             turn of that user message, then exit
//   --reply-on-resume         a resumed session whose last message is the
//                             user's, unanswered, gets its reply now

// turnOfMessage resolves a message id (item or turn id) to its turn.
func turnOfMessage(ctx context.Context, link daemonlink.Link, sid, id string) (string, error) {
	if strings.HasPrefix(id, "trn_") {
		return id, nil
	}
	var it struct {
		TurnID    string `json:"turn_id"`
		SessionID string `json:"session_id"`
	}
	if err := link.Call(ctx, "conversation.get", map[string]any{"item_id": id}, &it); err != nil {
		return "", fmt.Errorf("message %s: %v", id, err)
	}
	if it.SessionID != sid || it.TurnID == "" {
		return "", fmt.Errorf("message %s is not in this session", id)
	}
	return it.TurnID, nil
}

// rewindTo calls session.rewind for the turn of a message.
func rewindTo(ctx context.Context, link daemonlink.Link, sid, msg, mode, position string) (map[string]any, error) {
	turn, err := turnOfMessage(ctx, link, sid, msg)
	if err != nil {
		return nil, err
	}
	return rewindCall(ctx, link, map[string]any{"session_id": sid, "to_turn_id": turn, "mode": mode, "position": position})
}

// rewindAtMessage keeps the conversation through one message (feature
// rewind_to_item); a turn id, or a daemon without the feature, keeps
// through the message's turn.
func rewindAtMessage(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid, msg string) (map[string]any, error) {
	if strings.HasPrefix(msg, "trn_") || !caps.Features["rewind_to_item"] {
		return rewindTo(ctx, link, sid, msg, "conversation", "after")
	}
	if _, err := turnOfMessage(ctx, link, sid, msg); err != nil {
		return nil, err
	}
	return rewindCall(ctx, link, map[string]any{"session_id": sid, "to_item_id": msg, "mode": "conversation", "position": "after"})
}

func rewindCall(ctx context.Context, link daemonlink.Link, params map[string]any) (map[string]any, error) {
	if err := daemonlink.AttachOnly(ctx, link, params["session_id"].(string), daemonlink.RoleController); err != nil {
		return nil, err
	}
	var res map[string]any
	err := link.Call(ctx, "session.rewind", params, &res)
	return res, err
}

// applyResumeAt applies --resume-session-at, --resume-drops-turn and
// --rewind-files. done reports that the run ends here (--rewind-files).
func applyResumeAt(ctx context.Context, link daemonlink.Link, caps daemonlink.Capabilities, sid string, o *options, out, errw io.Writer) (code int, done bool) {
	if o.rewindFiles != "" {
		res, err := rewindTo(ctx, link, sid, o.rewindFiles, "code", "before")
		if err != nil {
			fmt.Fprintln(errw, "Error: --rewind-files:", err)
			return exitError, true
		}
		files, _ := res["files"].([]any)
		restored, failed, nobackup := 0, 0, 0
		var notes, paths []string
		for _, f := range files {
			fm, _ := f.(map[string]any)
			switch fm["action"] {
			case "restored", "deleted":
				restored++
			case "conflict", "failed":
				failed++
				notes = append(notes, fmt.Sprintf("%s: %v %v", term.Sanitize(fmt.Sprint(fm["path"]), term.Inline), fm["action"], fm["reason"]))
			case "skipped":
				// No pre-image was kept: the backup failed when the
				// file was changed.
				nobackup++
				paths = append(paths, term.Sanitize(fmt.Sprint(fm["path"]), term.Inline))
			}
		}
		for _, p := range paths {
			o.debug.logf("rewind", "--rewind-files: %s left unchanged because a backup failed", p)
		}
		if restored == 0 && failed+nobackup > 0 {
			// Claude Code 2.1.347 (D347-19; live 2.1.351): nothing
			// restored is an error, exit 1.
			fmt.Fprintln(errw, rewindNothingRestored(failed, nobackup))
			return exitError, true
		}
		for _, n := range notes {
			fmt.Fprintln(errw, n)
		}
		if nobackup > 0 {
			fmt.Fprintln(errw, rewindBackupFailed(nobackup))
		}
		// Claude Code 2.1.351's line (live).
		fmt.Fprintf(out, "Files rewound to state at message %s\n", term.Sanitize(o.rewindFiles, term.Inline))
		return exitOK, true
	}
	if o.resumeAt != "" {
		if _, err := rewindAtMessage(ctx, link, caps, sid, o.resumeAt); err != nil && !nothingToRewind(err) {
			fmt.Fprintln(errw, "Error: --resume-session-at:", err)
			return exitError, true
		}
	}
	if o.resumeDrops != "" {
		if _, err := rewindTo(ctx, link, sid, o.resumeDrops, "conversation", "before"); err != nil {
			fmt.Fprintln(errw, "Error: --resume-drops-turn:", err)
			return exitError, true
		}
	}
	return 0, false
}

// rewindNothingRestored is Claude Code 2.1.351's error when
// --rewind-files restored no file (live: one file whose folder was
// read-only; one file whose backup had failed, file-history unwritable).
func rewindNothingRestored(failed, nobackup int) string {
	var parts []string
	if failed > 0 {
		parts = append(parts, fmt.Sprintf("%d %s failed (backup missing, or the file could not be updated)", failed, plural(failed, "file", "files")))
	}
	if nobackup > 0 {
		parts = append(parts, rewindBackupFailed(nobackup))
	}
	return "Error: Failed to rewind: No files were restored: " + strings.Join(parts, "; ")
}

// rewindBackupFailed is Claude Code 2.1.351's count of the files a
// rewind leaves as they are because their backup failed (live).
func rewindBackupFailed(n int) string {
	return fmt.Sprintf("%d %s left unchanged because a backup failed. Run with --debug for the paths.", n, plural(n, "file", "files"))
}

func plural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// nothingToRewind: the message is in the last turn, so nothing follows.
func nothingToRewind(err error) bool {
	return err != nil && strings.Contains(err.Error(), "nothing to rewind")
}

// replyPrompt is --reply-on-resume: when the session's last user
// message has no answer, its turn is rewound (the message is taken back)
// and its text returned, to be submitted again; "" otherwise.
func replyPrompt(ctx context.Context, link daemonlink.Link, sid string) string {
	var out struct {
		Items []struct {
			Type    string          `json:"type"`
			TurnID  string          `json:"turn_id"`
			Content json.RawMessage `json:"content"`
		} `json:"items"`
	}
	if err := link.Call(ctx, "conversation.list", map[string]any{"session_id": sid, "after_seq": 0}, &out); err != nil {
		return ""
	}
	for i := len(out.Items) - 1; i >= 0; i-- {
		switch out.Items[i].Type {
		case "user_message":
			var c struct {
				Text string `json:"text"`
			}
			_ = json.Unmarshal(out.Items[i].Content, &c)
			text := strings.TrimSpace(c.Text)
			if text == "" {
				return ""
			}
			if _, err := rewindTo(ctx, link, sid, out.Items[i].TurnID, "conversation", "before"); err != nil {
				return ""
			}
			return text
		case "assistant_message", "tool_call", "tool_result":
			return ""
		}
	}
	return ""
}

// resumeOptionsError checks that the resume options come with --resume
// or --continue.
func resumeOptionsError(o *options) string {
	if o.resume.set || o.cont {
		return ""
	}
	for _, f := range []struct {
		set  bool
		name string
	}{
		{o.rewindFiles != "", "--rewind-files"}, {o.resumeAt != "", "--resume-session-at"},
		{o.resumeDrops != "", "--resume-drops-turn"},
	} {
		if f.set {
			return "Error: " + f.name + " requires --resume"
		}
	}
	return ""
}
