package application

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/sxh-io/sxh/internal/ccprompt"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/permissions"
	"github.com/sxh-io/sxh/internal/runtime/agent"
)

// The user's own words, copied to the subagents of a session in auto
// mode (Claude Code 2.1.354, live, captures cc-2.1.354/told/forwarded-words;
// readable source: 2.1.337's ct): the first prompt of every subagent
// but a fork opens with one reminder per message typed in the
// conversation since its last compaction, oldest first: the newest
// forwardMax of them, up to forwardMaxChars characters together. In a
// terminal session they are "What the user said to the coordinator
// session …"; under -p nobody knows who wrote the prompt, and the frame
// says so. A message the main conversation sends an agent, and a notice
// that starts one again, bring them up to date.
const (
	forwardMax      = 8
	forwardMaxChars = 6000
)

// typedLine is a message as the user typed it.
func typedLine(text, command, args string) string {
	if command != "" {
		return strings.TrimSpace("/" + command + " " + args)
	}
	return strings.TrimSpace(text)
}

// typedWord is one message a person typed in a main conversation; key
// tells two alike apart.
type typedWord struct{ key, text string }

// What starts or continues the subagent that reads the words.
const (
	wordsSpawn    = "spawn"    // its first prompt: all of them
	wordsWorkflow = "workflow" // the first prompt of a workflow's agent
	wordsResume   = "resume"   // SendMessage or a notice starts it again: all of them again
	wordsLive     = "live"     // SendMessage while it runs: from the first it does not have
)

// forwardedWords are the reminders subagent childID of parent reads now.
// started is the line that starts it and is not recorded yet (a typed
// "context: fork" skill), "" otherwise.
func (m *AgentsModule) forwardedWords(ctx context.Context, parent *session.Session, childID, when, started string) (blocks []string) {
	if mode, _, err := m.s.PermissionMode(ctx, parent.ID); err != nil || mode != permissions.ModeAuto {
		return nil
	}
	root := parent
	if parent.Kind == session.KindSubagent {
		r, err := m.s.SessionGet(ctx, m.rootOf(ctx, parent.ID))
		if err != nil {
			return nil
		}
		root = r
	}
	unknown := m.headlessTree(ctx, root) || when == wordsWorkflow
	if when == wordsWorkflow {
		when = wordsSpawn
	}
	if parent.Kind == session.KindSubagent && when != wordsSpawn {
		unknown = true // the words reach it through another agent
	}
	words, cut := m.typedWords(ctx, root.ID, started)
	if parent.Kind == session.KindSubagent && when == wordsSpawn {
		// It hands on what it has been given itself.
		given := m.wordsOf(parent.ID)
		words = slices.DeleteFunc(words, func(w typedWord) bool { return !given[w.key] })
	}
	if when != wordsSpawn && len(words) > 0 {
		given := m.wordsOf(childID)
		first := slices.IndexFunc(words, func(w typedWord) bool { return !given[w.key] })
		switch {
		case when == wordsResume && !unknown:
		case first < 0:
			return nil
		default:
			words, cut = words[first:], cut && first == 0
		}
	}
	if len(words) == 0 {
		return nil
	}
	frame := ccprompt.ForwardedUserWords
	if unknown {
		frame = ccprompt.ForwardedUnknownWords
	}
	if cut {
		blocks = append(blocks, ccprompt.ForwardedWords(newReminderID(), ccprompt.ForwardedUnknownWords, ccprompt.ForwardedWordsCut)+"\n")
	}
	var keys []string
	for _, w := range words {
		blocks = append(blocks, ccprompt.ForwardedWords(newReminderID(), frame, w.text)+"\n")
		keys = append(keys, w.key)
	}
	m.noteWords(childID, keys)
	return blocks
}

// wordsForNotice are the words before a notice that starts subagent
// sessionID again; nil for a main session.
func (m *AgentsModule) wordsForNotice(ctx context.Context, sessionID string) []string {
	parentID := m.subagentParent(ctx, sessionID)
	if parentID == "" {
		return nil
	}
	parent, err := m.s.SessionGet(ctx, parentID)
	if err != nil {
		return nil
	}
	return m.forwardedWords(ctx, parent, sessionID, wordsResume, "")
}

// withWords puts wordsForNotice before the texts of a notice, which
// then has its frame of its own.
func (m *AgentsModule) withWords(ctx context.Context, sessionID string, notice []string) []string {
	words := m.wordsForNotice(ctx, sessionID)
	if len(words) == 0 {
		return notice
	}
	if last := len(notice) - 1; agent.IsTaskNotification(notice[last]) {
		notice[last] = agent.TaskNotificationText(notice[last])
	}
	return append(words, notice...)
}

// wordsOf are the keys of the words a subagent has been given.
func (m *AgentsModule) wordsOf(childID string) map[string]bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.wordsGiven[childID])
}

// noteWords records the words a subagent has been given.
func (m *AgentsModule) noteWords(childID string, keys []string) {
	if childID == "" || len(keys) == 0 {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.wordsGiven == nil {
		m.wordsGiven = map[string]map[string]bool{}
	}
	if m.wordsGiven[childID] == nil {
		m.wordsGiven[childID] = map[string]bool{}
	}
	for _, k := range keys {
		m.wordsGiven[childID][k] = true
	}
}

// typedWords are the newest messages typed in a conversation, oldest
// first, and whether older ones were left out for their number or
// length.
func (m *AgentsModule) typedWords(ctx context.Context, sessionID, started string) (words []typedWord, cut bool) {
	total := 0
	add := func(w typedWord) bool {
		if w.text == "" {
			return true
		}
		n := utf8.RuneCountInString(w.text)
		if len(words) >= forwardMax || total+n > forwardMaxChars {
			cut = true
			return false
		}
		words, total = append(words, w), total+n
		return true
	}
	if started = strings.TrimSpace(started); add(typedWord{key: started, text: started}) {
		m.eachTyped(ctx, sessionID, add)
	}
	slices.Reverse(words)
	return words, cut
}

// eachTyped calls add with the messages typed in a conversation, newest
// first, until it answers false or the last compaction is reached.
func (m *AgentsModule) eachTyped(ctx context.Context, sessionID string, add func(typedWord) bool) {
	var maxSeq int64
	if err := m.s.db.SQL().QueryRowContext(ctx,
		`SELECT COALESCE(MAX(seq), 0) FROM conversation_items WHERE session_id=?`, sessionID).Scan(&maxSeq); err != nil {
		return
	}
	const page = 400
	for before := maxSeq; before > 0; before -= page {
		items, err := m.s.ConversationList(ctx, sessionID, max(before-page, 0), page)
		if err != nil {
			return
		}
		for i := len(items) - 1; i >= 0; i-- {
			it := items[i]
			if it.Seq > before {
				continue
			}
			if it.Type == "compaction" {
				return
			}
			w := typedWord{key: it.ID, text: m.typedText(ctx, it)}
			if it.Type == ItemLocalCommand {
				w.key = w.text // given before its record was made
			}
			if !add(w) {
				return
			}
		}
	}
}

// typedText is the line a person typed that an item records: a prompt,
// a command that prompts the model or a skill started in a subagent; ""
// for anything else.
func (m *AgentsModule) typedText(ctx context.Context, it *conversation.Item) string {
	switch it.Type {
	case ItemLocalCommand:
		var c localCommandContent
		if json.Unmarshal(it.Content, &c) == nil && c.forkLaunch() != "" {
			return typedLine("", c.Command, c.Args)
		}
	case conversation.UserMessage:
		var c struct {
			Text    string `json:"text"`
			Source  string `json:"source"`
			Command *struct {
				Name string `json:"name"`
				Args string `json:"args"`
			} `json:"slash_command"`
		}
		if json.Unmarshal(it.Content, &c) != nil {
			return ""
		}
		src := c.Source
		if src == "" && it.TurnID != "" {
			if tr, err := m.s.repos.Turns.GetTx(ctx, m.s.db.SQL(), it.TurnID); err == nil {
				src = tr.Metadata[turn.MetaSource]
			}
		}
		if src != "" && src != SourceUser {
			return ""
		}
		if c.Command != nil {
			return typedLine(c.Text, c.Command.Name, c.Command.Args)
		}
		return typedLine(c.Text, "", "")
	}
	return ""
}

func newReminderID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}
