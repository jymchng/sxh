package application

// prompt.submit: a prompt about to enter a root session. The hooks may
// rewrite its text (the transcript and the wire carry the rewrite,
// live-captures §2.9), attach context the model reads beside it, or
// drop it. Core enters the prompt: next(e) resolves once its turn
// started or was queued.

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/mods/events"
	"github.com/sxh-io/sxh/internal/mods/host"
)

// MetaModsOrigin is the turn metadata key naming the plugin whose
// $.prompt.submit made the submission (origin {kind: plugin}).
const MetaModsOrigin = "mods_origin_plugin"

// ErrPromptDropped is a prompt a prompt.submit hook dropped: its error
// text is Claude Code's "Prompt dropped by a hook: <reason>".
type ErrPromptDropped struct{ Reason string }

func (e *ErrPromptDropped) Error() string {
	if e.Reason == "" {
		return "Prompt dropped by a hook"
	}
	return "Prompt dropped by a hook: " + e.Reason
}

// promptOrigin maps a submission's source onto PromptOrigin.
func promptOrigin(opts SubmitOptions, headless bool) events.Origin {
	if p := opts.Meta[MetaModsOrigin]; p != "" {
		return events.Origin{Kind: "plugin", Name: p}
	}
	switch opts.Source {
	case SourceUser, "":
		if headless {
			return events.Origin{Kind: "sdk"}
		}
		return events.Origin{Kind: "composer"}
	case SourceSchedule:
		return events.Origin{Kind: "scheduled-trigger"}
	case SourceMessage:
		return events.Origin{Kind: "peer"}
	case SourceMonitor, SourceSystem, SourceSubagent:
		return events.Origin{Kind: "task-notification"}
	}
	return events.Origin{Kind: "unclassified"}
}

// modsPromptSubmit opens the session's mod host (session.start runs
// before the first prompt) and raises prompt.submit; done is true when
// it entered (or dropped) the prompt itself.
func (s *Services) modsPromptSubmit(ctx context.Context, sess *session.Session, opts SubmitOptions) (*turn.Turn, error, bool) {
	if opts.Source == SourceShell || opts.Meta[MetaModsSubmitted] != "" {
		return nil, nil, false
	}
	r, agentID := s.modRoot(ctx, sess.ID, true)
	if r == nil || r.h == nil || agentID != "" || !r.h.Hooked("prompt.submit") {
		return nil, nil, false
	}
	sub := events.Submit{Text: opts.Input, Origin: promptOrigin(opts, r.headless), IsMeta: opts.Source != SourceUser && opts.Source != ""}
	if opts.Command != nil {
		sub.Command = strings.TrimPrefix(opts.Command.Name, "/")
		sub.Args = opts.Command.Args
	}
	if raw := opts.Meta[turn.MetaInputImages]; raw != "" {
		var imgs []turn.InputImage
		if json.Unmarshal([]byte(raw), &imgs) == nil {
			for i, im := range imgs {
				sub.Attachments = append(sub.Attachments, events.Attachment{Type: "image", MediaType: im.MediaType, ID: fmt.Sprintf("image-%d", i+1), Data: im.Data})
			}
		}
	}
	if sess.CurrentTurnID != "" && sess.Status == session.Active {
		sub.TurnID = sess.CurrentTurnID
	}
	var entered *turn.Turn
	var enterErr error
	core := func(ctx context.Context, e host.Value) (host.Value, error) {
		o := opts
		text, context := events.Entered(e)
		if o.Command == nil {
			// A command's line is not rewritten (the person is told).
			o.Input = text
			if len(o.Blocks) > 0 && text != opts.Input {
				o.Blocks = nil
			}
		}
		if len(context) > 0 {
			raw, _ := json.Marshal(context)
			meta := make(map[string]string, len(o.Meta)+1)
			for k, v := range o.Meta {
				meta[k] = v
			}
			meta[MetaModsContext] = string(raw)
			o.Meta = meta
		}
		entered, enterErr = s.turnSubmitEnter(ctx, sess, o)
		if enterErr != nil {
			return nil, enterErr
		}
		return events.PromptSubmitCore(e), nil
	}
	// $.prompt.media reads the submission's media while it is in flight.
	settled := events.MediaInFlight(sess.ID, sub.Attachments)
	res, err := r.h.Dispatch(ctx, host.Event{Name: "prompt.submit", Input: events.PromptSubmit(sub), Core: core})
	settled()
	if entered != nil || enterErr != nil {
		return entered, enterErr, true
	}
	if err != nil {
		return nil, err, true
	}
	reason, _ := events.Dropped(res)
	return nil, fmt.Errorf("%w: %w", ErrConflict, &ErrPromptDropped{Reason: reason}), true
}
