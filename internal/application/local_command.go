package application

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// Local command records (feature local_commands). Claude Code 2.1.336
// keeps a slash command that runs in the client ("/export notes") and
// its output in the conversation: three user messages in its session
// file, the caveat (isMeta), the command and the output,
//
//	<local-command-caveat>The command below was run directly in Claude Code, …</local-command-caveat>
//	<command-name>/export</command-name>
//	            <command-message>export</command-message>
//	            <command-args>notes</command-args>
//	<local-command-stdout>Conversation exported to /…/notes.txt</local-command-stdout>
//
// shown in the transcript as "❯ /export notes" and "⎿  Conversation
// exported to …", kept on resume, and sent to the model with the next
// request (its API normalizer merges consecutive user messages into one).
// sxh stores the record as one local_command item, {command, args,
// stdout | stderr}, and maps it to one user message of those three text
// blocks; model-facing texts name sxh (owner decision 2026-12-06).
//
// Display "system" (feature local_command_display) is Claude Code's
// onDone({display: "system"}): the command and its output are system
// local_command messages there, which its API normalizer sends as user
// text without the caveat (dismissals, cancellations and some errors:
// "Kept model as …", "Resume cancelled"). The item keeps display, and
// the model sees the command and the output without the caveat.

// ItemLocalCommand is the item type of a local command record.
const ItemLocalCommand conversation.ItemType = "local_command"

func init() { conversation.RegisterItemType(ItemLocalCommand) }

// Limits of a record.
const (
	maxLocalCommandName   = 256
	maxLocalCommandArgs   = 64 << 10
	maxLocalCommandOutput = 256 << 10
)

// localCommandNoContent stands for an empty output (Claude Code Rf).
const localCommandNoContent = "(no content)"

// LocalCommandOptions configures SessionRecordLocalCommand. Exactly one
// of Stdout and Stderr is set.
type LocalCommandOptions struct {
	SessionID string
	Command   string // the command name, with or without the leading "/"
	Args      string
	Stdout    *string
	Stderr    *string
	// Display is "user" (the default), "system" or "displayOnly".
	Display string
	// Meta is what the model reads for a "displayOnly" record (Claude
	// Code's metaMessages; "" = nothing).
	Meta           string
	IdempotencyKey string
	// Retry makes the record a retry grant of /permissions (internal:
	// no protocol method sets it; PermissionBlockedRetry does).
	Retry *RetryGrant
}

// RetryGrant is the grant a /permissions record carries when the user
// approved blocked calls for a retry (Claude Code 2.1.337: a
// permission_retry system message for the transcript and a meta message
// for the model). The model reads Text in place of the command and its
// output; the auto mode classifier reads it as the user's word.
type RetryGrant struct {
	Calls        []string `json:"calls"`
	Text         string   `json:"text"`
	AtNextPrompt bool     `json:"at_next_prompt,omitempty"`
}

// LocalCommandResult is the outcome of SessionRecordLocalCommand.
type LocalCommandResult struct {
	ItemID string `json:"item_id"`
	// Deferred: a turn was active; the item is appended when it ends.
	Deferred bool `json:"deferred"`
}

// localCommandContent is the content of a local_command item.
type localCommandContent struct {
	Command string  `json:"command"`
	Args    string  `json:"args"`
	Stdout  *string `json:"stdout,omitempty"`
	Stderr  *string `json:"stderr,omitempty"`
	// Display "system": sent to the model without the caveat;
	// "displayOnly": shown only, the model reads Meta.
	Display string `json:"display,omitempty"`
	Meta    string `json:"meta,omitempty"`
	// Retry: a retry grant (RetryGrant); the model reads its text only.
	Retry *RetryGrant `json:"retry,omitempty"`
}

// LocalCommandDisplaySystem is the display of a record Claude Code keeps
// as system local_command messages.
const LocalCommandDisplaySystem = "system"

// LocalCommandDisplayOnly is Claude Code's onDone({display:
// "displayOnly", metaMessages}) (/context): the command and its output
// are shown in the transcript only; the model reads the meta text, as a
// user message, in their place (feature local_command_display_only).
const LocalCommandDisplayOnly = "displayOnly"

// SessionRecordLocalCommand records a slash command that ran in a client
// and its output. When a turn is active the item waits, as a deferred
// user "!" command does, and is appended when the turn ends, so it never
// lands between a tool call and its result.
func (s *Services) SessionRecordLocalCommand(ctx context.Context, opts LocalCommandOptions) (*LocalCommandResult, error) {
	m, err := s.wsModule()
	if err != nil {
		return nil, err
	}
	name := strings.TrimPrefix(strings.TrimSpace(opts.Command), "/")
	switch {
	case name == "":
		return nil, invalidParams("command is required")
	case len(name) > maxLocalCommandName:
		return nil, invalidParams("command exceeds %d bytes", maxLocalCommandName)
	case strings.IndexFunc(name, unicode.IsSpace) >= 0 || strings.ContainsAny(name, "<>"):
		return nil, invalidParams("command must be a command name without spaces or angle brackets")
	case len(opts.Args) > maxLocalCommandArgs:
		return nil, invalidParams("args exceeds %d bytes", maxLocalCommandArgs)
	case (opts.Stdout == nil) == (opts.Stderr == nil):
		return nil, invalidParams("exactly one of stdout and stderr is required")
	case opts.Display != "" && opts.Display != "user" && opts.Display != LocalCommandDisplaySystem && opts.Display != LocalCommandDisplayOnly:
		return nil, invalidParams(`display must be "user", "system" or "displayOnly"`)
	case opts.Meta != "" && opts.Display != LocalCommandDisplayOnly:
		return nil, invalidParams(`meta needs display "displayOnly"`)
	case len(opts.Meta) > maxLocalCommandOutput:
		return nil, invalidParams("meta exceeds %d bytes", maxLocalCommandOutput)
	case strings.ContainsRune(opts.Meta, 0):
		return nil, invalidParams("the record contains a NUL byte")
	}
	out := opts.Stdout
	if out == nil {
		out = opts.Stderr
	}
	if len(*out) > maxLocalCommandOutput {
		return nil, invalidParams("output exceeds %d bytes", maxLocalCommandOutput)
	}
	for _, v := range []string{name, opts.Args, *out} {
		if strings.ContainsRune(v, 0) {
			return nil, invalidParams("the record contains a NUL byte")
		}
	}
	sess, err := s.SessionGet(ctx, opts.SessionID)
	if err != nil {
		return nil, err
	}
	if sess.Status.Terminal() {
		return nil, fmt.Errorf("%w: session %s is %s", ErrConflict, sess.ID, sess.Status)
	}

	scope := "session.record_local_command:" + sess.ID
	if opts.IdempotencyKey != "" {
		if raw, ok, err := s.repos.Idempotency.GetResultTx(ctx, s.db.SQL(), scope, opts.IdempotencyKey); err == nil && ok {
			var prior LocalCommandResult
			if json.Unmarshal([]byte(raw), &prior) == nil && prior.ItemID != "" {
				return &prior, nil
			}
		}
	}

	content := localCommandContent{Command: name, Args: strings.ToValidUTF8(opts.Args, "�")}
	switch opts.Display {
	case LocalCommandDisplaySystem:
		content.Display = LocalCommandDisplaySystem
	case LocalCommandDisplayOnly:
		content.Display = LocalCommandDisplayOnly
		content.Meta = strings.ToValidUTF8(opts.Meta, "�")
	}
	content.Retry = opts.Retry
	v := strings.ToValidUTF8(*out, "�")
	if opts.Stdout != nil {
		content.Stdout = &v
	} else {
		content.Stderr = &v
	}
	raw, _ := json.Marshal(content)
	item, err := conversation.New(sess.ID, "", ItemLocalCommand, raw)
	if err != nil {
		return nil, err
	}
	res := &LocalCommandResult{ItemID: item.ID}
	recCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	_, err = s.RunInSession(recCtx, sess.ID, func(ctx context.Context) (any, error) {
		cur, err := s.repos.Sessions.GetTx(ctx, s.db.SQL(), sess.ID)
		if err != nil {
			return nil, ErrNotFound
		}
		activeTurn := ""
		if cur.CurrentTurnID != "" {
			if tr, err := s.repos.Turns.GetTx(ctx, s.db.SQL(), cur.CurrentTurnID); err == nil && tr.Status.Active() {
				activeTurn = tr.ID
			}
		}
		res.Deferred = activeTurn != ""
		idem := func(tx *sqlTx) error {
			if opts.IdempotencyKey == "" {
				return nil
			}
			stored, _ := json.Marshal(res)
			return s.repos.Idempotency.PutTx(ctx, tx, scope, opts.IdempotencyKey, string(stored), 24*time.Hour)
		}
		if res.Deferred {
			_, err := s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
				if _, err := tx.ExecContext(ctx, `INSERT INTO pending_shell_items(item_id, session_id, item_type, content, created_at) VALUES(?,?,?,?,?)`,
					item.ID, sess.ID, string(ItemLocalCommand), string(raw), item.CreatedAt.UnixNano()); err != nil {
					return err
				}
				return idem(tx)
			}, evm(event.LocalCommandDeferred, map[string]any{
				"item_id": item.ID, "turn_id": activeTurn, "command": name, "args": content.Args,
			}))
			return nil, err
		}
		// Earlier deferred items first, so the history keeps their order.
		if err := m.flushPendingShell(ctx, sess.ID); err != nil {
			return nil, err
		}
		_, err = s.events.Commit(ctx, sess.ID, func(tx *sqlTx) error {
			if err := s.repos.Items.AppendTx(ctx, tx, item); err != nil {
				return err
			}
			return idem(tx)
		}, evm(event.MessageCreated, map[string]any{"item_id": item.ID, "turn_id": "", "type": string(item.Type)}))
		return nil, err
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// mapLocalCommand renders a local_command item for the model as one user
// message: the caveat, the command and its output (LocalCommandBlocks);
// a "system" record without the caveat.
func mapLocalCommand(it conversation.Item) ([]providers.Message, bool) {
	var c localCommandContent
	if err := it.Decode(&c); err != nil || c.Command == "" {
		return nil, false
	}
	if c.Retry != nil && c.Retry.Text != "" {
		return []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: c.Retry.Text}}}}, true
	}
	if c.Display == LocalCommandDisplayOnly {
		// Shown only: the model reads the meta text, if any.
		if c.Meta == "" {
			return nil, false
		}
		return []providers.Message{{Role: providers.RoleUser, Blocks: []providers.ContentBlock{providers.TextBlock{Text: c.Meta}}}}, true
	}
	texts := LocalCommandBlocks(c.Command, c.Args, c.Stdout, c.Stderr)
	if c.Display == LocalCommandDisplaySystem {
		texts = texts[1:]
	}
	var blocks []providers.ContentBlock
	for _, t := range texts {
		blocks = append(blocks, providers.TextBlock{Text: t})
	}
	return []providers.Message{{Role: providers.RoleUser, Blocks: blocks}}, true
}

// LocalCommandBlocks are the model-facing texts of a record, as Claude
// Code 2.1.336 writes them (iqe, aqe, and the local-jsx onDone output):
// the caveat, the command with its 12-space indented continuation
// lines, and the output in <local-command-stdout> or
// <local-command-stderr> ("(no content)" when empty).
func LocalCommandBlocks(command, args string, stdout, stderr *string) []string {
	name := strings.ReplaceAll(command, "<", "&lt;")
	record := "<command-name>/" + name + "</command-name>\n" +
		"            <command-message>" + name + "</command-message>\n" +
		"            <command-args>" + escapeHarnessTags(args) + "</command-args>"
	tag, out := "local-command-stdout", ""
	switch {
	case stdout != nil:
		out = *stdout
	case stderr != nil:
		tag, out = "local-command-stderr", *stderr
	}
	if out == "" {
		out = localCommandNoContent
	}
	return []string{localCommandCaveat, record, "<" + tag + ">" + escapeHarnessTags(out) + "</" + tag + ">"}
}

// escapeHarnessTags escapes the harness tags of recorded text
// (agent.EscapeHarnessTags).
func escapeHarnessTags(s string) string { return agent.EscapeHarnessTags(s) }
