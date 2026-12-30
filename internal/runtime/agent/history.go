package agent

import (
	"encoding/json"
	"strings"
	"sync"

	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/providers"
	"github.com/sxh-io/sxh/internal/toolnames"
	"github.com/sxh-io/sxh/internal/tools"
)

// HistoryToMessages maps durable conversation items onto provider messages
// with the built-in mappings only. See HistoryToMessagesWith.
func HistoryToMessages(items []conversation.Item) []providers.Message {
	return HistoryToMessagesWith(items, nil)
}

// HistoryToMessagesWith rebuilds the provider message sequence the loop
// produced live:
//
//   - user_message -> one user text message (a queued prompt delivered
//     mid-turn, "delivered": "mid_turn", is wrapped by MidTurnText; a
//     task notification taken mid-turn, which carries a "source" other
//     than user, is not; a background task's <task-notification> from
//     the daemon goes in Claude Code's system notification frame,
//     TaskNotificationText; a command the user ran, "slash_command": {name,
//     args}, goes as Claude Code's command tags, CommandText, and the
//     context item after it adds the command's prompt as a second text
//     block);
//   - assistant_message plus the tool_call items of the same model
//     response -> ONE assistant message (text first, then tool uses);
//     tool_call items are tied to their response by "response_id" (the
//     assistant item id), falling back to adjacency for older rows;
//   - consecutive tool_result items -> ONE tool message; a stored error
//     result without text that holds an exit code (a command) gets its
//     text from the stored exit_code, timed_out and timeout_ms, "Exit
//     code 143" (tools.FailedCommandText); the adapters give the others
//     a text (providers.ToolResultBlock.ModelText);
//   - api_system items -> a system message (consecutive ones fold into
//     one, their texts a blank line apart: Claude Code's mid-conversation
//     system message);
//   - the signed thinking blocks the first item of a response stores
//     ("thinking_replay") go back on its assistant message
//     (providers.Message.Thinking), for the provider to replay;
//   - system and reasoning items are skipped;
//   - any other type goes through mappers (a mapper also overrides a
//     built-in type); unmapped unknown types are skipped;
//   - a tool call still without a result when the conversation moves on
//     (a user message, context, a new model response or mapped messages)
//     gets an error result saying it was not executed. Providers reject a
//     tool use without a result, which would fail every later turn; a
//     turn cancelled at an approval or a daemon crash mid-tool can leave
//     one. Calls at the very end of the history are left alone (their
//     turn may still be running).
func HistoryToMessagesWith(items []conversation.Item, mappers map[conversation.ItemType]ItemMapper) []providers.Message {
	items = dateAfterCompaction(items)
	m := newHistoryMapper(mappers, len(items))
	for _, it := range items {
		m.add(it)
	}
	// Pictures and documents the API refused stay out (mediastrip.go).
	return applyRemovals(m.removed, m.out)
}

// dateAfterCompaction puts the date told again after a compaction right
// behind the summary: Claude Code 2.1.358 has "Today's date is …" as a
// system message of its own there, before the model's messages that
// follow the summary, and tells the listings (tools, agents, skills, the
// environment) after the last tool result or the new prompt (live:
// claude-opus-5-6, probes r3 and r7 of 2026-12-29, kow and kok of
// 2026-12-30; on claude-sonnet-4-6, which reads it as a reminder, it
// opens the summary's message, parity run autocompact/kept, probes ksk
// and ksw). When a prompt follows the summary of a compaction the user
// asked for, the date is told with the listings, after the prompt, and
// nothing moves (probes koc and ksc). It moves neither when nothing but
// what is told again follows the summary.
//
// A compaction made because the provider refused a prompt's request
// follows the tokens left that were told with that prompt; they are told
// again after it, and the first ones go (probes ksr and kor).
//
// items is not modified.
func dateAfterCompaction(items []conversation.Item) []conversation.Item {
	comp := -1
	for i := range items {
		if items[i].Type == conversation.Compaction {
			comp = i
		}
	}
	if comp < 0 {
		return items
	}
	var c struct {
		Automatic bool `json:"automatic"`
	}
	_ = items[comp].Decode(&c)
	date, tokens, again := -1, -1, -1
	between, prompt := false, false
scan:
	for i := comp + 1; i < len(items); i++ {
		switch items[i].Type {
		case conversation.AssistantMessage, conversation.ToolCall, conversation.ToolResult:
			if date >= 0 {
				break scan // told again before it: the rest is as stored
			}
			between, tokens = true, -1
		case conversation.System, conversation.Reasoning, conversation.Context:
			// Context (the instruction files) is no prompt: it is read
			// again after a compaction in the middle of a turn too
			// (probe rf8 of 2026-12-30).
		case conversation.APISystem:
			var n struct {
				Kind string `json:"kind"`
				Text string `json:"text"`
			}
			if items[i].Decode(&n) != nil {
				continue
			}
			switch {
			case strings.HasPrefix(n.Text, "<total_tokens>"):
				if tokens >= 0 && again < 0 {
					again = tokens
				}
				tokens = i
			case date < 0 && n.Kind == dateNoticeKind && strings.HasPrefix(n.Text, "Today's date is "):
				date = i
			}
		default:
			// A prompt, or what a module adds.
			if date >= 0 {
				break scan
			}
			prompt = true
		}
	}
	move := date >= 0 && (between && !prompt || prompt && c.Automatic)
	if !c.Automatic || !prompt || date < 0 {
		again = -1
	}
	if !move && again < 0 {
		return items
	}
	out := make([]conversation.Item, 0, len(items))
	out = append(out, items[:comp+1]...)
	if move {
		out = append(out, items[date])
	}
	for i := comp + 1; i < len(items); i++ {
		if i != again && (i != date || !move) {
			out = append(out, items[i])
		}
	}
	return out
}

// dateNoticeKind is the kind of the date's notice (application.NoticeDate).
const dateNoticeKind = "date"

// joiningTypes are the item types whose mapped user message joins the
// user message that follows it (RegisterJoiningType).
var (
	joiningMu    sync.RWMutex
	joiningTypes = map[conversation.ItemType]bool{}
)

// RegisterJoiningType makes the user message an item of type t maps to
// join the next user message (another such item's or a prompt), each
// of its text blocks ending in a newline: Claude Code 2.1.351 sends a
// local command record (its caveat, command and output messages) and
// the prompt after it as one user message (parity model/switch.tui).
func RegisterJoiningType(t conversation.ItemType) {
	joiningMu.Lock()
	defer joiningMu.Unlock()
	joiningTypes[t] = true
}

func isJoiningType(t conversation.ItemType) bool {
	joiningMu.RLock()
	defer joiningMu.RUnlock()
	return joiningTypes[t]
}

// historyMapper is the state of HistoryToMessagesWith between two items:
// mapping an item depends only on the items before it through this
// state, and changes no message but the last one, so a mapping can be
// carried on when items are appended (MessageCache, PERF-DMN-12).
type historyMapper struct {
	mappers map[conversation.ItemType]ItemMapper
	out     []providers.Message
	// openResp is the response id of the trailing assistant message when
	// tool calls may still be appended to it ("" = adjacency only).
	openAssistant bool
	// lead is the length of out right after a context message that the
	// next prompt joins (ContextSourceInstructionsReread); 0: none.
	lead     int
	openResp string
	// pending holds the calls of the open model response without a result
	// yet, in call order; synthesized marks calls given a filler result.
	pending     []string
	synthesized map[string]bool
	// removed are the pictures and documents the API refused, by hash
	// (the "media_removed" of system items, mediastrip.go).
	removed map[string]mediaRemoval
	// notices are the announcements (api_system items with a kind) and
	// compactions mapped so far, for announcedSinceCompaction.
	notices []noticeMark
	// joinNext: the last message is a joining item's user message
	// (RegisterJoiningType), which the next user message joins.
	joinNext bool
	// turns are the last turns' first messages (refusal.go).
	turns []turnMark
}

// joinable reports whether the next user message joins the last one,
// and readies the last one for it: each of its text blocks ends in a
// newline.
func (m *historyMapper) joinable() bool {
	last := len(m.out) - 1
	if !m.joinNext || last < 0 || m.out[last].Role != providers.RoleUser {
		return false
	}
	for i, b := range m.out[last].Blocks {
		if tb, ok := b.(providers.TextBlock); ok && !strings.HasSuffix(tb.Text, "\n") {
			tb.Text += "\n"
			m.out[last].Blocks[i] = tb
		}
	}
	return true
}

// noticeMark is an announcement (Kind set) or a compaction (Kind "")
// of the mapped history, in item order.
type noticeMark struct {
	seq         int64
	kind, state string
	compaction  bool
}

func newHistoryMapper(mappers map[conversation.ItemType]ItemMapper, n int) *historyMapper {
	return &historyMapper{mappers: mappers, out: make([]providers.Message, 0, n), synthesized: map[string]bool{}}
}

func (m *historyMapper) closeAssistant() { m.openAssistant, m.openResp = false, "" }

func (m *historyMapper) flush() {
	if len(m.pending) == 0 {
		return
	}
	blocks := make([]providers.ContentBlock, 0, len(m.pending))
	for _, id := range m.pending {
		blocks = append(blocks, providers.ToolResultBlock{CallID: id, Content: MissingResultText, IsError: true})
		m.synthesized[id] = true
	}
	m.pending = nil
	if last := len(m.out) - 1; last >= 0 && m.out[last].Role == providers.RoleTool {
		m.out[last].Blocks = append(m.out[last].Blocks, blocks...)
	} else {
		m.out = append(m.out, providers.Message{Role: providers.RoleTool, Blocks: blocks})
	}
}

// appendSystem is appendSystemText on the mapper's own list (in place:
// only the last message changes).
func (m *historyMapper) appendSystem(text string) {
	if n := len(m.out) - 1; n >= 0 && m.out[n].Role == providers.RoleSystem {
		m.out[n].Blocks = append(m.out[n].Blocks, providers.TextBlock{Text: text})
		return
	}
	m.out = append(m.out, providers.Message{Role: providers.RoleSystem, Blocks: []providers.ContentBlock{providers.TextBlock{Text: text}}})
}

// mark records what announcedSinceCompaction and the media removals
// need from an item, before it is mapped.
func (m *historyMapper) mark(it conversation.Item) {
	switch it.Type {
	case conversation.Compaction:
		m.notices = append(m.notices, noticeMark{seq: it.Seq, compaction: true})
	case conversation.APISystem:
		var c struct {
			Kind  string `json:"kind"`
			State string `json:"state"`
		}
		if it.Decode(&c) == nil && c.Kind != "" {
			m.notices = append(m.notices, noticeMark{seq: it.Seq, kind: c.Kind, state: c.State})
		}
	case conversation.System:
		for _, r := range mediaRemovalsOf(it) {
			if m.removed == nil {
				m.removed = map[string]mediaRemoval{}
			}
			m.removed[r.SHA256] = r
		}
		if model := imagesRefusedBy(it); model != "" && len(m.out) > 0 {
			m.out[len(m.out)-1].ImagesRefusedBy = model
		}
	}
}

// announced is announcedSinceCompaction of the items mapped so far.
func (m *historyMapper) announced() map[string]string {
	var comp int64 = -1
	for _, n := range m.notices {
		if n.compaction && n.seq > comp {
			comp = n.seq
		}
	}
	out := map[string]string{}
	for _, n := range m.notices {
		if n.compaction || comp >= 0 && n.seq <= comp {
			continue
		}
		out[n.kind] = n.state
	}
	if comp >= 0 && len(out) == 0 {
		out[afterCompactionKey] = "1"
	}
	return out
}

// add maps one more item.
func (m *historyMapper) add(it conversation.Item) {
	lead, n := m.lead, len(m.out)
	m.lead = 0
	m.addItem(it)
	switch {
	case lead == 0:
	case len(m.out) == n:
		m.lead = lead // the item mapped to nothing: still waiting
	case lead == n && it.Type == conversation.UserMessage && m.out[n].Role == providers.RoleUser && m.out[n-1].Role == providers.RoleUser:
		// The prompt joins the re-read instructions before it, in one
		// user message (Claude Code 2.1.351, capture
		// cc-2.1.351/resume-instructions).
		m.out[n-1].Blocks = append(m.out[n-1].Blocks, m.out[n].Blocks...)
		m.out = append(m.out[:n], m.out[n+1:]...)
	}
}

func (m *historyMapper) addItem(it conversation.Item) {
	m.mark(it)
	m.markTurn(it)
	if it.Type == conversation.System {
		m.withdraw(it)
	}
	if IsInnerItem(it) {
		// A REPL script's inner call: the model reads the REPL
		// call's result, not its calls (Code Mode).
		return
	}
	if f, ok := m.mappers[it.Type]; ok && f != nil {
		msgs, keep := f(it)
		if keep {
			if len(msgs) > 0 {
				m.flush()
			}
			joins := isJoiningType(it.Type) && len(msgs) == 1 && msgs[0].Role == providers.RoleUser
			if joins && m.joinable() {
				last := len(m.out) - 1
				m.out[last].Blocks = append(m.out[last].Blocks, msgs[0].Blocks...)
			} else {
				m.out = append(m.out, msgs...)
			}
			m.joinNext = joins
			m.closeAssistant()
		}
		return
	}
	joinNext := m.joinNext
	m.joinNext = false
	var content struct {
		Text      string          `json:"text"`
		CallID    string          `json:"call_id"`
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
		// CalledAs, CalledArguments: the call as the model made it,
		// when it used an older name of the tool (toolCallItem).
		CalledAs        string          `json:"called_as"`
		CalledArguments json.RawMessage `json:"called_arguments"`
		Output          json.RawMessage `json:"output"`
		IsError         bool            `json:"is_error"`
		ExitCode        *int            `json:"exit_code"`
		TimedOut        bool            `json:"timed_out"`
		TimeoutMs       int64           `json:"timeout_ms"`
		ResponseID      string          `json:"response_id"`
		// ThinkingReplay: the response's signed thinking blocks,
		// on its first item (agent.thinkingContent).
		ThinkingReplay *providers.ThinkingReplay `json:"thinking_replay"`
		// ImagesLeftOutFor: the model the images were left out for.
		ImagesLeftOutFor string `json:"images_left_out_for"`
		Delivered        string `json:"delivered"`
		// Joined: JoinedLine when the prompt continues the one
		// before it on a new line.
		Joined string `json:"joined"`
		// StopReminder: the turn started after the user's stop of the
		// turn before it (StopReminderText).
		StopReminder string `json:"stop_reminder"`
		Source       string `json:"source"`
		// Trigger: what started an automatic input ("goal_start").
		Trigger string       `json:"trigger"`
		Parts   []tools.Part `json:"parts"`
		Command *CommandRef  `json:"slash_command"`
		// Blocks: an input of several text blocks (turn.MetaInputBlocks).
		Blocks []string `json:"blocks"`
		// Attachments: what the prompt's "@" mentions name, read at
		// the turn's start; each is a text block before the prompt.
		Attachments []string `json:"attachments"`
		// LeadReminders open the prompt's own user message (the unknown
		// slash command note).
		LeadReminders []string `json:"lead_reminders"`
		// MentionImages: the images "@" mentions name (before the
		// prompt); MentionNotes: the system notes after it.
		MentionImages []struct {
			MediaType string `json:"media_type"`
			Data      string `json:"data"`
			At        int    `json:"at"` // reminder blocks before it
		} `json:"mention_images"`
		MentionNotes []string `json:"mention_notes"`
		// LongCut: the text goes cut (ContentLongCut, longcut.go).
		LongCut bool `json:"long_cut"`
		// Images: the images sent with a prompt (turn.MetaInputImages).
		Images []struct {
			MediaType string `json:"media_type"`
			Data      string `json:"data"`
			// Path: the file the image was saved to (D347-24).
			Path string `json:"path"`
			// Error: why the model gets no picture (InputImageBlock).
			Error string `json:"error"`
		} `json:"images"`
	}
	switch it.Type {
	case conversation.UserMessage, conversation.AssistantMessage, conversation.ToolCall, conversation.ToolResult,
		conversation.Context, conversation.APISystem:
		if err := it.Decode(&content); err != nil {
			return
		}
	default:
		return // system, reasoning, unmapped extension types
	}
	if it.Type == conversation.UserMessage && content.LongCut && content.Command == nil {
		// A message too long for the model goes as its two ends after
		// Claude Code's reminder (2.1.353, D352-21).
		if cut, total, left, ok := CutLongText(content.Text); ok {
			content.Text = cut
			content.LeadReminders = append([]string{LongCutReminder(total, left)}, content.LeadReminders...)
		}
	}
	// fromUser: a message the user sent, which a running turn takes as
	// one sent while the model worked. A goal's "Goal set: <condition>"
	// taken mid-turn is one (Claude Code 2.1.351); an older goal start
	// ("Work toward this goal …") went as its own text.
	fromUser := func() bool {
		return content.Source == "" || content.Source == "user" ||
			content.Trigger == "goal_start" && strings.HasPrefix(content.Text, "Goal set: ")
	}
	switch it.Type {
	case conversation.APISystem:
		if strings.TrimSpace(content.Text) == "" {
			return
		}
		m.flush()
		m.appendSystem(content.Text)
		m.closeAssistant()
	case conversation.Context:
		// Extra turn context joins the preceding user message (no
		// back-to-back user messages); otherwise it stands alone.
		if content.Text == "" {
			return
		}
		m.flush()
		if last := len(m.out) - 1; last >= 0 && (m.out[last].Role == providers.RoleUser ||
			(content.Source == ContextSourceInterrupt || content.Source == ContextSourceFollowup || content.Source == ContextSourceOutputLimit || content.Source == ContextSourceRefusal || content.Source == ContextSourceApprovalNote || content.Source == ContextSourceResume) && m.out[last].Role == providers.RoleTool) {
			if content.Source == ContextSourceCommand || content.Source == ContextSourcePromptHook {
				// Claude Code joins the command message and its prompt
				// message with a newline after the tags, and so each
				// text of the messages joined before them (2.1.358,
				// live, auto-tui-goal: a "/goal clear" record and its
				// output before "/loop", each ending in a newline).
				for n, b := range m.out[last].Blocks {
					if tb, ok := b.(providers.TextBlock); ok && !strings.HasSuffix(tb.Text, "\n") {
						tb.Text += "\n"
						m.out[last].Blocks[n] = tb
					}
				}
			}
			m.out[last].Blocks = append(m.out[last].Blocks, providers.TextBlock{Text: content.Text})
		} else {
			m.out = append(m.out, providers.Message{Role: providers.RoleUser,
				Blocks: []providers.ContentBlock{providers.TextBlock{Text: content.Text}}})
			if content.Source == ContextSourceInstructionsReread {
				m.lead = len(m.out)
			}
		}
		m.closeAssistant()
	case conversation.UserMessage:
		m.flush()
		midTurn := content.Command == nil && content.Delivered == DeliveredMidTurn && fromUser()
		var savedNote string
		images := func() {
			// The images of the prompt follow its text, in the same
			// user message, then the files they were saved to: a
			// "[Image: source: …]" block each, or, for a prompt taken
			// mid-turn, a system message after it (Claude Code 2.1.351,
			// D347-24).
			last := len(m.out) - 1
			if last < 0 {
				return
			}
			var paths []string
			var sources []providers.ContentBlock
			for _, im := range content.Images {
				if im.Data == "" && im.Error == "" {
					continue
				}
				m.out[last].Blocks = append(m.out[last].Blocks, InputImageBlock(im.MediaType, im.Data, im.Error))
				if im.Path != "" {
					sources = append(sources, providers.TextBlock{Text: InputImageSource(im.Path, im.Error)})
					if im.Error == "" {
						paths = append(paths, im.Path)
					}
				}
			}
			if midTurn {
				savedNote = ImagesSavedNote(paths)
				return
			}
			m.out[last].Blocks = append(m.out[last].Blocks, sources...)
		}
		// What the prompt's "@" mentions name comes before its text:
		// the reminders, then the mentioned images; the notes follow
		// it in a system message (folded prompts: reminders in the
		// same user message).
		// pre: the reminders with the mentioned images among them
		// (mention order).
		var pre []providers.ContentBlock
		// A command's own mentions (its file's "@path", or one among
		// its arguments) are read the same way and open the message
		// that holds its tags (Claude Code 2.1.358, live).
		{
			img := 0
			for i := 0; i <= len(content.Attachments); i++ {
				for ; img < len(content.MentionImages) && content.MentionImages[img].At <= i; img++ {
					if im := content.MentionImages[img]; im.Data != "" {
						pre = append(pre, providers.ImageBlock{MediaType: im.MediaType, Data: im.Data})
					}
				}
				if i < len(content.Attachments) {
					pre = append(pre, providers.TextBlock{Text: content.Attachments[i]})
				}
			}
		}
		folded := func() []providers.ContentBlock {
			fo := append([]providers.ContentBlock(nil), pre...)
			if content.Command == nil {
				for _, n := range content.MentionNotes {
					fo = append(fo, providers.TextBlock{Text: "<system-reminder>\n" + n + "\n</system-reminder>"})
				}
			}
			return fo
		}
		notes := false
		if content.Command != nil && content.Command.Name != "" {
			m.out = append(m.out, providers.Message{Role: providers.RoleUser,
				Blocks: append(pre, providers.TextBlock{Text: CommandText(content.Command.Name, content.Command.Args)})})
		} else if content.Delivered == DeliveredMidTurn && fromUser() {
			mm := MidTurnMessage(content.Text)
			mm.Blocks = append(folded(), mm.Blocks...)
			m.out = append(m.out, mm)
		} else if last := len(m.out) - 1; last >= 0 && (endsInterrupted(m.out[last]) ||
			m.out[last].Role == providers.RoleTool && strings.HasPrefix(content.Text, "<fork-boilerplate>")) {
			// The prompt after a refusal that ended the turn, and a
			// fork's directive after the forking call's results, join
			// the message before them, as in Claude Code's requests.
			m.out[last].Blocks = append(append(m.out[last].Blocks, folded()...), userBlocks(content.Source, content.Text, content.Blocks)...)
		} else if joinLine(m.out, content.Joined, content.Blocks, folded()) {
			// A print session's queued prompts start a turn as one
			// text, a line each (Claude Code 2.1.351 -p).
			last := &m.out[len(m.out)-1]
			tb := last.Blocks[len(last.Blocks)-1].(providers.TextBlock)
			tb.Text += "\n" + noticeText(content.Source, content.Text)
			last.Blocks = append(append([]providers.ContentBlock(nil), last.Blocks[:len(last.Blocks)-1]...), tb)
		} else if content.Delivered != "" {
			m.out = append(m.out, providers.Message{Role: providers.RoleUser, Blocks: append(folded(), userBlocks(content.Source, content.Text, content.Blocks)...)})
		} else {
			// Claude Code 2.1.339: the first reminder is a user
			// message of its own; the other reminders and the
			// mentioned images follow in the next one, then the
			// prompt, a reminder followed by text ending in a newline.
			if len(pre) > 0 && !joinNext {
				if _, ok := pre[0].(providers.TextBlock); ok {
					m.out = append(m.out, providers.Message{Role: providers.RoleUser, Blocks: pre[:1], Apart: true})
					pre = pre[1:]
				}
			}
			blocks := append(append([]providers.ContentBlock(nil), pre...), userBlocks(content.Source, content.Text, content.Blocks)...)
			for i := 0; i < len(pre); i++ {
				tb, ok := blocks[i].(providers.TextBlock)
				if _, next := blocks[i+1].(providers.TextBlock); ok && next {
					tb.Text += "\n"
					blocks[i] = tb
				}
			}
			if content.Command == nil && len(content.LeadReminders) > 0 {
				lead := make([]providers.ContentBlock, 0, len(content.LeadReminders)+len(blocks))
				for _, t := range content.LeadReminders {
					lead = append(lead, providers.TextBlock{Text: t})
				}
				blocks = append(lead, blocks...)
			}
			m.joinNext = joinNext
			if m.joinable() {
				// The prompt after a local command record joins its
				// message (Claude Code 2.1.351).
				last := len(m.out) - 1
				m.out[last].Blocks = append(m.out[last].Blocks, blocks...)
			} else {
				m.out = append(m.out, providers.Message{Role: providers.RoleUser, Blocks: blocks})
			}
			m.joinNext = false
			notes = content.Command == nil && len(content.MentionNotes) > 0
		}
		images()
		if r := StopReminderText(content.StopReminder); r != "" {
			// After the message. Every text of that user message then
			// ends in a newline: the stopped prompt, the interrupt
			// record and each queued prompt (Claude Code 2.1.353, live:
			// captures cc-2.1.353/stop-reminders p13a and p20).
			// Queued prompts that started the turn together are user
			// messages of their own here (the API joins adjacent user
			// messages): their texts end in a newline too.
			if last := len(m.out) - 1; last >= 0 && m.out[last].Role == providers.RoleUser {
				for i := last; i >= 0 && m.out[i].Role == providers.RoleUser; i-- {
					bl := append([]providers.ContentBlock(nil), m.out[i].Blocks...)
					for n := range bl {
						if tb, ok := bl[n].(providers.TextBlock); ok && !strings.HasSuffix(tb.Text, "\n") {
							tb.Text += "\n"
							bl[n] = tb
						}
					}
					m.out[i].Blocks = bl
				}
				m.out[last].Blocks = append(m.out[last].Blocks, providers.TextBlock{Text: r})
			}
		}
		if notes {
			m.appendSystem(strings.Join(content.MentionNotes, "\n\n"))
		}
		if savedNote != "" {
			m.appendSystem(savedNote)
		}
		m.closeAssistant()
	case conversation.AssistantMessage:
		m.flush()
		m.out = append(m.out, providers.Message{Role: providers.RoleAssistant,
			Blocks:   []providers.ContentBlock{providers.TextBlock{Text: content.Text}},
			Thinking: content.ThinkingReplay, ImagesLeftOutFor: content.ImagesLeftOutFor})
		m.openAssistant, m.openResp = true, it.ID
	case conversation.ToolCall:
		use := providers.ToolUseBlock{CallID: content.CallID, Name: toolnames.Current(content.Name), Input: toolnames.CurrentInput(content.Name, content.Arguments)}
		if content.CalledAs != "" {
			use.Name = content.CalledAs
			if len(content.CalledArguments) > 0 {
				use.Input = content.CalledArguments
			}
		}
		last := len(m.out) - 1
		sameResponse := m.openAssistant && last >= 0 && m.out[last].Role == providers.RoleAssistant &&
			(content.ResponseID == "" || m.openResp == "" || content.ResponseID == m.openResp)
		if sameResponse {
			m.out[last].Blocks = append(m.out[last].Blocks, use)
			if m.out[last].Thinking == nil {
				m.out[last].Thinking = content.ThinkingReplay
			}
			if m.openResp == "" {
				m.openResp = content.ResponseID
			}
		} else {
			m.flush()
			m.out = append(m.out, providers.Message{Role: providers.RoleAssistant, Blocks: []providers.ContentBlock{use}, Thinking: content.ThinkingReplay, ImagesLeftOutFor: content.ImagesLeftOutFor})
			m.openAssistant, m.openResp = true, content.ResponseID
		}
		m.pending = append(m.pending, content.CallID)
	case conversation.ToolResult:
		if m.synthesized[content.CallID] {
			return // a late result for a call already closed above
		}
		for i, id := range m.pending {
			if id == content.CallID {
				m.pending = append(m.pending[:i], m.pending[i+1:]...)
				break
			}
		}
		block := providers.ToolResultBlock{CallID: content.CallID, Content: resultText(content.Output), IsError: content.IsError, Parts: resultParts(content.Parts)}
		if block.IsError && strings.TrimSpace(block.Content) == "" && !block.HasMedia() && content.ExitCode != nil {
			// A command that failed without output, stored before
			// failed results carried their exit code in the text:
			// the empty error result made every later request fail.
			// Its text is rebuilt from the stored fields.
			block.Content = tools.FailedCommandText(*content.ExitCode, content.TimedOut, content.TimeoutMs, "")
		}
		if last := len(m.out) - 1; last >= 0 && m.out[last].Role == providers.RoleTool {
			m.out[last].Blocks = append(m.out[last].Blocks, block)
		} else {
			m.out = append(m.out, providers.Message{Role: providers.RoleTool, Blocks: []providers.ContentBlock{block}})
		}
		m.closeAssistant()
	}
}

// MissingResultText is the error result given to a stored tool call that
// has no result when the conversation moves on (see HistoryToMessagesWith):
// Claude Code's text for a call whose result was never recorded
// (SessionEndedText; 2.1.353 live, a session killed during a call and
// continued).
const MissingResultText = SessionEndedText

// resultText recovers the model-visible tool output from a stored
// tool_result "output" field: the loop stores {"output": text,
// "is_error": bool}; other writers may store a JSON string or any JSON.
func resultText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	var wrapped struct {
		Output *string `json:"output"`
	}
	if json.Unmarshal(raw, &wrapped) == nil && wrapped.Output != nil {
		return *wrapped.Output
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	return string(raw)
}

// ToolDefs maps the registry onto provider tool definitions.
func ToolDefs(reg *tools.Registry) []providers.ToolDef {
	if reg == nil {
		return nil
	}
	return toProviderDefs(reg.List())
}

func toProviderDefs(defs []tools.Definition) []providers.ToolDef {
	out := make([]providers.ToolDef, 0, len(defs))
	for _, d := range defs {
		out = append(out, providers.ToolDef{
			Name: d.Name, Description: d.Description, InputSchema: d.InputSchema, Deferred: d.Deferred,
		})
	}
	return out
}

// endsInterrupted reports whether m ends with the record of a refusal
// or a stop that ended the turn.
func endsInterrupted(m providers.Message) bool {
	if m.Role != providers.RoleTool && m.Role != providers.RoleUser || len(m.Blocks) == 0 {
		return false
	}
	tb, ok := m.Blocks[len(m.Blocks)-1].(providers.TextBlock)
	return ok && (tb.Text == tools.InterruptedForToolUse || tb.Text == tools.InterruptedByUser)
}

// userBlocks is a user message's content: one text block, or one per
// block of a multi-block input.
// JoinedLine is the "joined" value of a user_message item whose text
// continues the prompt before it on a new line: the queued prompts that
// start a print session's turn together are one text for the model.
const JoinedLine = "line"

// joinLine reports whether a prompt marked joined continues the last
// message: a user message that ends in text, and a prompt that is plain
// text (no blocks of its own, nothing read for it).
func joinLine(out []providers.Message, joined string, blocks []string, pre []providers.ContentBlock) bool {
	if joined != JoinedLine || len(blocks) > 1 || len(pre) > 0 || len(out) == 0 {
		return false
	}
	last := out[len(out)-1]
	if last.Role != providers.RoleUser || len(last.Blocks) == 0 {
		return false
	}
	_, ok := last.Blocks[len(last.Blocks)-1].(providers.TextBlock)
	return ok
}

func userBlocks(source, text string, blocks []string) []providers.ContentBlock {
	if len(blocks) < 2 {
		return []providers.ContentBlock{providers.TextBlock{Text: noticeText(source, text)}}
	}
	out := make([]providers.ContentBlock, 0, len(blocks))
	for _, b := range blocks {
		out = append(out, providers.TextBlock{Text: b})
	}
	return out
}
