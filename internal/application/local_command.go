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
	// Display is "user" (the default) or "system".
	Display        string
	IdempotencyKey string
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
	// Display "system": sent to the model without the caveat.
	Display string `json:"display,omitempty"`
}

// LocalCommandDisplaySystem is the display of a record Claude Code keeps
// as system local_command messages.
const LocalCommandDisplaySystem = "system"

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
	case opts.Display != "" && opts.Display != "user" && opts.Display != LocalCommandDisplaySystem:
		return nil, invalidParams(`display must be "user" or "system"`)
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
	if opts.Display == LocalCommandDisplaySystem {
		content.Display = LocalCommandDisplaySystem
	}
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

// harnessTags are the tags whose opening bracket escapeHarnessTags
// escapes, so that recorded text cannot open or close a frame of its own.
var harnessTags = []string{
	"command-name", "command-message", "command-args", "command-contents", "skill-format",
	"bash-input", "bash-stdout", "bash-stderr", "bash-exit-code",
	"local-command-stdout", "local-command-stderr", "local-command-caveat",
	"task-notification", "system-reminder", "persisted-output",
}

// escapeHarnessTags is a reduced Claude Code cI: "<" becomes "&lt;" where
// it opens or closes one of the harness tags (case-insensitive). Claude
// Code escapes a longer list of tag names and their Unicode lookalikes.
func escapeHarnessTags(s string) string {
	if !strings.Contains(s, "<") {
		return s
	}
	lower := strings.ToLower(s)
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '<' {
			rest := lower[i+1:]
			rest = strings.TrimPrefix(rest, "/")
			hit := false
			for _, t := range harnessTags {
				if strings.HasPrefix(rest, t) {
					if len(rest) == len(t) || !isTagNameByte(rest[len(t)]) {
						hit = true
						break
					}
				}
			}
			if hit {
				b.WriteString("&lt;")
				continue
			}
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func isTagNameByte(c byte) bool {
	return c == '-' || c == '_' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9'
}
