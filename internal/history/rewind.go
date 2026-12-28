package history

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/sxh-io/sxh/internal/application"
	"github.com/sxh-io/sxh/internal/domain"
	"github.com/sxh-io/sxh/internal/domain/conversation"
	"github.com/sxh-io/sxh/internal/domain/event"
	"github.com/sxh-io/sxh/internal/domain/session"
	"github.com/sxh-io/sxh/internal/domain/turn"
	"github.com/sxh-io/sxh/internal/events"
	"github.com/sxh-io/sxh/internal/storage/sqlite"
	"github.com/sxh-io/sxh/internal/toolnames"
	"github.com/sxh-io/sxh/internal/tools"
)

// Rewind modes and positions.
const (
	ModeBoth         = "both"
	ModeConversation = "conversation"
	ModeCode         = "code"

	PositionBefore = "before"
	PositionAfter  = "after"
)

// Rewind conflict reasons (-32002 coded errors).
const (
	ReasonRewindConflict  = "rewind_conflict"
	ReasonHistoryDiverged = "history_diverged"
)

// RewindOptions is one session.rewind request.
type RewindOptions struct {
	SessionID string
	ToTurnID  string
	// ToItemID anchors the rewind at one conversation item (a message)
	// instead of a turn (feature rewind_to_item): position after keeps
	// the item, before hides it. A tool call is never separated from its
	// result.
	ToItemID string
	Mode     string // both (default), conversation, code
	Position string // before (default), after
	Force    bool
	DryRun   bool
	By       string
}

// NotRestorable is a tool call after the boundary whose side effects a
// rewind cannot undo.
type NotRestorable struct {
	TurnID  string `json:"turn_id"`
	CallID  string `json:"call_id"`
	Tool    string `json:"tool"`
	Summary string `json:"summary,omitempty"`
	Reason  string `json:"reason"`
}

// RewindResult is the session.rewind result.
type RewindResult struct {
	RewindID      string          `json:"rewind_id,omitempty"`
	SessionID     string          `json:"session_id"`
	ToTurnID      string          `json:"to_turn_id"`
	Position      string          `json:"position"`
	Mode          string          `json:"mode"`
	BoundarySeq   int64           `json:"boundary_seq"`
	ItemsHidden   int64           `json:"items_hidden"`
	Prompt        string          `json:"prompt,omitempty"`
	Files         []FileResult    `json:"files"`
	NotRestorable []NotRestorable `json:"not_restorable"`
	Forced        bool            `json:"forced"`
	DryRun        bool            `json:"dry_run"`
	// AgentsStopped are the subagents the removed messages started that
	// were still running and were stopped (Claude Code 2.1.347).
	AgentsStopped []string `json:"agents_stopped,omitempty"`
}

func normalizeRewind(o *RewindOptions) error {
	switch o.Mode {
	case "":
		o.Mode = ModeBoth
	case ModeBoth, ModeConversation, ModeCode:
	default:
		return fmt.Errorf("%w: mode must be both, conversation or code", errInvalid)
	}
	switch o.Position {
	case "":
		o.Position = PositionBefore
	case PositionBefore, PositionAfter:
	default:
		return fmt.Errorf("%w: position must be before or after", errInvalid)
	}
	if o.ToTurnID == "" && o.ToItemID == "" {
		return fmt.Errorf("%w: to_turn_id or to_item_id is required", errInvalid)
	}
	if o.ToTurnID != "" && o.ToItemID != "" {
		return fmt.Errorf("%w: give to_turn_id or to_item_id, not both", errInvalid)
	}
	return nil
}

// busyCheck rejects history operations while a turn occupies the session.
func (m *Module) busyCheck(ctx context.Context, sess *session.Session) error {
	if sess.CurrentTurnID == "" {
		return nil
	}
	if cur, err := m.svc.TurnLookup(ctx, sess.CurrentTurnID); err == nil && cur.Status.Active() {
		return application.ErrSessionBusy(cur.ID)
	}
	return nil
}

// boundary resolves the conversation sequence a turn-anchored operation
// keeps: items with seq <= boundary stay.
func (m *Module) boundary(ctx context.Context, sessionID, turnID, position string) (int64, *turn.Turn, error) {
	tr, err := m.svc.TurnLookup(ctx, turnID)
	if err != nil || tr.SessionID != sessionID {
		return 0, nil, fmt.Errorf("%w: turn %s is not a turn of session %s", errInvalid, turnID, sessionID)
	}
	first, last, ok, err := m.hist.TurnBoundsTx(ctx, m.svc.DB().SQL(), sessionID, turnID)
	if err != nil {
		return 0, nil, err
	}
	if !ok {
		return 0, nil, fmt.Errorf("%w: turn %s has no visible conversation items", errInvalid, turnID)
	}
	if position == PositionAfter {
		return last, tr, nil
	}
	return first - 1, tr, nil
}

// itemBoundary resolves the sequence a message-anchored rewind keeps:
// the item's own (after) or the one before it (before). A boundary that
// would keep a tool call without its result moves past the result
// (after) or before the call (before).
func (m *Module) itemBoundary(ctx context.Context, sessionID, itemID, position string) (int64, *turn.Turn, error) {
	items, err := m.hist.ListTx(ctx, m.svc.DB().SQL(), sessionID, 0, 0, false)
	if err != nil {
		return 0, nil, err
	}
	at := -1
	for i, it := range items {
		if it.ID == itemID {
			at = i
			break
		}
	}
	if at < 0 {
		return 0, nil, fmt.Errorf("%w: message %s is not a visible item of session %s", errInvalid, itemID, sessionID)
	}
	// A local command's record belongs to no turn (the rewind list
	// offers it as Claude Code's does): the result names no turn then.
	tr := &turn.Turn{SessionID: sessionID}
	if items[at].TurnID != "" || items[at].Type != application.ItemLocalCommand {
		if tr, err = m.svc.TurnLookup(ctx, items[at].TurnID); err != nil {
			return 0, nil, fmt.Errorf("%w: message %s has no turn", errInvalid, itemID)
		}
	}
	callOf := func(it *sqlite.HistoryItem) string {
		var c struct {
			CallID string `json:"call_id"`
		}
		_ = json.Unmarshal(it.Content, &c)
		return c.CallID
	}
	cut := at + 1 // items[:cut] stay
	if position == PositionBefore {
		cut = at
	}
	// Calls kept whose result is not: after moves the cut past the
	// results, before moves it before the first such call.
	for {
		open := map[string]int{}
		for i := 0; i < cut; i++ {
			switch items[i].Type {
			case conversation.ToolCall:
				open[callOf(items[i])] = i
			case conversation.ToolResult:
				delete(open, callOf(items[i]))
			}
		}
		if len(open) == 0 {
			break
		}
		moved := false
		if position == PositionAfter {
			for j := cut; j < len(items); j++ {
				if _, ok := open[callOf(items[j])]; ok && items[j].Type == conversation.ToolResult {
					cut, moved = j+1, true
				}
			}
		}
		if !moved {
			first := cut
			for _, i := range open {
				if i < first {
					first = i
				}
			}
			if first == cut {
				break
			}
			cut = first
		}
	}
	if cut == 0 {
		return 0, tr, nil
	}
	return items[cut-1].Seq, tr, nil
}

// Rewind restores the session to a turn boundary (plan D8: in place, the
// hidden items are retained).
func (m *Module) Rewind(ctx context.Context, opts RewindOptions) (*RewindResult, error) {
	if err := normalizeRewind(&opts); err != nil {
		return nil, err
	}
	res, err := m.svc.RunInSession(ctx, opts.SessionID, func(ctx context.Context) (any, error) {
		return m.rewind(ctx, opts)
	})
	if err != nil {
		return nil, err
	}
	return res.(*RewindResult), nil
}

func (m *Module) rewind(ctx context.Context, opts RewindOptions) (*RewindResult, error) {
	sess, err := m.svc.SessionGet(ctx, opts.SessionID)
	if err != nil {
		return nil, err
	}
	if err := m.busyCheck(ctx, sess); err != nil {
		return nil, err
	}
	var b int64
	var tr *turn.Turn
	if opts.ToItemID != "" {
		b, tr, err = m.itemBoundary(ctx, sess.ID, opts.ToItemID, opts.Position)
	} else {
		b, tr, err = m.boundary(ctx, sess.ID, opts.ToTurnID, opts.Position)
	}
	if err != nil {
		return nil, err
	}
	out := &RewindResult{
		SessionID: sess.ID, ToTurnID: tr.ID, Position: opts.Position, Mode: opts.Mode,
		BoundarySeq: b, Files: []FileResult{}, Forced: opts.Force, DryRun: opts.DryRun,
	}
	if opts.Position == PositionBefore && tr.Kind() == turn.KindAgent {
		out.Prompt = tr.Input
	}
	db := m.svc.DB().SQL()
	after, err := m.hist.ListTx(ctx, db, sess.ID, b, 0, false)
	if err != nil {
		return nil, err
	}
	out.NotRestorable = m.notRestorable(after)
	code := opts.Mode != ModeConversation
	conv := opts.Mode != ModeCode

	var ops []RestoreOp
	if code {
		snaps, err := m.snaps.ListAfterSeqTx(ctx, db, sess.ID, b)
		if err != nil {
			return nil, err
		}
		ops = PlanRestore(snaps)
		check, err := m.snap.Check(ctx, sess.WorkspacePath, ops, opts.Force)
		if err != nil {
			return nil, err
		}
		var conflicts []FileResult
		for _, f := range check {
			if f.Action == ActionConflict {
				conflicts = append(conflicts, f)
			}
		}
		if len(conflicts) > 0 && !opts.Force && !opts.DryRun {
			return nil, application.NewCodedError(codeConflict, ReasonRewindConflict, map[string]any{"files": conflicts})
		}
		if opts.DryRun {
			out.Files = check
		}
	}
	if conv {
		// The actor serializes this with every turn start: exactly these
		// items are hidden below.
		out.ItemsHidden = int64(len(after))
	}
	if opts.DryRun {
		return out, nil
	}

	if code && len(ops) > 0 {
		files, err := m.snap.Restore(ctx, sess.WorkspacePath, ops, opts.Force)
		if err != nil {
			return nil, err
		}
		out.Files = files
	}
	var consumed []string
	for i, f := range out.Files {
		if f.Applied() && i < len(ops) {
			consumed = append(consumed, ops[i].SnapshotIDs...)
		}
	}
	out.RewindID = domain.NewID("rwd")
	now := time.Now().UTC()
	payload := map[string]any{
		"session_id": sess.ID, "rewind_id": out.RewindID, "to_turn_id": tr.ID, "position": out.Position,
		"mode": out.Mode, "boundary_seq": b, "items_hidden": out.ItemsHidden, "files": out.Files,
		"not_restorable": out.NotRestorable, "forced": opts.Force, "by": opts.By,
	}
	_, err = m.svc.Events().Commit(ctx, sess.ID, func(tx *sqlite.Tx) error {
		if conv {
			if _, err := m.hist.RewindTx(ctx, tx, sess.ID, b, out.RewindID, now); err != nil {
				return err
			}
		}
		if len(consumed) > 0 {
			if err := m.snaps.MarkRestoredTx(ctx, tx, consumed, out.RewindID, now); err != nil {
				return err
			}
		}
		return nil
	}, application.NewEvent(event.SessionRewound, payload))
	if err != nil {
		return nil, err
	}
	if conv {
		// Claude Code 2.1.347 (D347-19): the agents that the removed
		// messages started are stopped.
		calls := map[string]bool{}
		for _, it := range after {
			if it.Type != conversation.ToolCall {
				continue
			}
			var c struct {
				CallID string `json:"call_id"`
			}
			if json.Unmarshal(it.Content, &c) == nil && c.CallID != "" {
				calls[c.CallID] = true
			}
		}
		out.AgentsStopped = m.svc.StopAgentsOfCalls(ctx, sess.ID, calls)
	}
	return out, nil
}

// notRestorable lists the tool calls among items whose effects a rewind
// cannot undo: shell commands, write tools whose resource is not a file
// path, and tools of unknown effects.
func (m *Module) notRestorable(items []*sqlite.HistoryItem) []NotRestorable {
	out := []NotRestorable{}
	var defs map[string]tools.Definition
	for _, it := range items {
		if it.Type != conversation.ToolCall {
			continue
		}
		if defs == nil {
			defs = map[string]tools.Definition{}
			for _, d := range m.svc.ToolsDefinitions() {
				defs[d.Name] = d
			}
		}
		var c struct {
			CallID    string          `json:"call_id"`
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
		}
		if json.Unmarshal(it.Content, &c) != nil {
			continue
		}
		d, known := defs[toolnames.Current(c.Name)]
		reason := ""
		switch {
		case !known:
			reason = "unknown tool effects"
		case hasEffect(d.Effects, tools.EffectShell):
			reason = "shell side effects are not tracked"
		case hasEffect(d.Effects, tools.EffectWrite) && !tools.IsPathResource(d.ResourceKey):
			reason = "not a file write"
		default:
			continue
		}
		out = append(out, NotRestorable{TurnID: it.TurnID, CallID: c.CallID, Tool: c.Name, Summary: argSummary(d, c.Arguments), Reason: reason})
	}
	return out
}

func argSummary(d tools.Definition, args json.RawMessage) string {
	var fields map[string]any
	if json.Unmarshal(args, &fields) != nil {
		return ""
	}
	keys := append(strings.Split(d.ResourceKey, "|"), "command", "file_path", "path", "name", "message")
	for _, k := range keys {
		if k == "" {
			continue
		}
		if v, ok := fields[k].(string); ok && v != "" {
			return Preview(v, 200)
		}
	}
	return ""
}

// Unrewind makes the items hidden by one rewind visible again.
func (m *Module) Unrewind(ctx context.Context, sessionID, rewindID, by string) (int64, error) {
	if rewindID == "" {
		return 0, fmt.Errorf("%w: rewind_id is required", errInvalid)
	}
	res, err := m.svc.RunInSession(ctx, sessionID, func(ctx context.Context) (any, error) {
		sess, err := m.svc.SessionGet(ctx, sessionID)
		if err != nil {
			return nil, err
		}
		if err := m.busyCheck(ctx, sess); err != nil {
			return nil, err
		}
		db := m.svc.DB().SQL()
		rewinds, err := m.hist.RewindsTx(ctx, db, sessionID)
		if err != nil {
			return nil, err
		}
		var found *sqlite.Rewind
		for i := range rewinds {
			if rewinds[i].ID == rewindID {
				found = &rewinds[i]
			}
		}
		if found == nil {
			return nil, application.ErrNotFound
		}
		latest, err := m.hist.LatestVisibleSeqTx(ctx, db, sessionID)
		if err != nil {
			return nil, err
		}
		if latest > found.FromSeq {
			return nil, application.NewCodedError(codeConflict, ReasonHistoryDiverged, map[string]any{
				"rewind_id": rewindID, "latest_visible_seq": latest,
			})
		}
		_, err = m.svc.Events().Commit(ctx, sessionID, func(tx *sqlite.Tx) error {
			_, err := m.hist.UnrewindTx(ctx, tx, sessionID, rewindID)
			return err
		}, application.NewEvent(event.SessionUnrewound, map[string]any{
			"session_id": sessionID, "rewind_id": rewindID, "items_restored": found.Items, "by": by,
		}))
		return found.Items, err
	})
	if err != nil {
		return 0, err
	}
	return res.(int64), nil
}

// ForkOptions is one session.fork request.
type ForkOptions struct {
	SessionID string
	AtTurnID  string
	// AtItemID anchors the fork at one conversation item instead of a
	// turn (feature fork_at_item), as session.rewind's to_item_id: after
	// keeps it, before leaves it out, a tool call never parts from its
	// result. The running turn's items up to it are copied too (a
	// plugin's $.session.load branches as a turn ends).
	AtItemID string
	Position string // after (default) or before
	Name     string
	// Untitled gives the fork the source's name as it is, not a
	// "<first prompt> (Branch)" title of its own (feature
	// session_fork_untitled): Claude Code's --fork-session writes no
	// custom title (2.1.358, live), /branch does.
	Untitled bool
	// Briefing is a note the fork's model reads after the copy (Claude
	// Code's fork note: "This conversation was forked from a session
	// that is still working in this checkout …"; feature
	// session_fork_briefing). It is model context only.
	Briefing string
}

// ForkResult describes a fork.
type ForkResult struct {
	Session     *session.Session
	ThroughSeq  int64
	ItemsCopied int
	TurnsCopied int
}

// Fork copies the session's visible conversation (through a turn, or all
// of it) into a new session of kind fork.
func (m *Module) Fork(ctx context.Context, opts ForkOptions) (*ForkResult, error) {
	if opts.Position == "" {
		opts.Position = PositionAfter
	}
	if opts.Position != PositionAfter && opts.Position != PositionBefore {
		return nil, fmt.Errorf("%w: position must be before or after", errInvalid)
	}
	src, err := m.svc.SessionGet(ctx, opts.SessionID)
	if err != nil {
		return nil, err
	}
	db := m.svc.DB().SQL()
	var active *turn.Turn
	if src.CurrentTurnID != "" {
		if cur, err := m.svc.TurnLookup(ctx, src.CurrentTurnID); err == nil && cur.Status.Active() {
			active = cur
		}
	}
	visible, err := m.hist.VisibleTx(ctx, db, src.ID)
	if err != nil {
		return nil, err
	}
	var through int64
	if opts.AtTurnID != "" && opts.AtItemID != "" {
		return nil, fmt.Errorf("%w: at_turn_id and at_item_id exclude each other", errInvalid)
	}
	if opts.AtItemID != "" {
		if through, _, err = m.itemBoundary(ctx, src.ID, opts.AtItemID, opts.Position); err != nil {
			return nil, err
		}
		active = nil // the boundary keeps no call without its result
	} else if opts.AtTurnID != "" {
		if active != nil && active.ID == opts.AtTurnID {
			return nil, application.ErrSessionBusy(active.ID)
		}
		if through, _, err = m.boundary(ctx, src.ID, opts.AtTurnID, opts.Position); err != nil {
			return nil, err
		}
	} else if len(visible) > 0 {
		through = visible[len(visible)-1].Seq
	}
	// The active turn's items are never copied (an unfinished tool round
	// would leave a tool call without its result).
	var items []conversation.Item
	for _, it := range visible {
		if it.Seq > through || (active != nil && it.TurnID == active.ID) {
			continue
		}
		items = append(items, it)
	}
	name := opts.Name
	if name == "" {
		name = m.branchName(ctx, items)
	}
	// The branch's name is its own title (Claude Code saves it as the
	// custom title, so the prompt rule shows it), never replaced by a
	// generated one.
	meta := copyMap(src.Metadata)
	// The source's own: its --session-id UUID, and the commands an
	// agents view keeps for it.
	delete(meta, "cli_session_id")
	delete(meta, session.MetaHubCommands)
	if opts.Untitled && opts.Name == "" {
		name = src.Name
	} else {
		meta["name_source"] = "user"
	}
	fork, err := m.svc.SessionCreateWith(ctx, application.CreateOptions{
		Name: name, WorkspacePath: src.WorkspacePath,
		Lineage: session.Lineage{Kind: session.KindFork, ParentSessionID: src.ID, ForkedFromTurnID: opts.AtTurnID},
		Config:  forkConfig(src.Config, m.svc.KeyFingerprint(ctx, src)), Metadata: meta,
	})
	if err != nil {
		return nil, err
	}
	turnMap := map[string]string{}
	var newTurns []*turn.Turn
	for _, it := range items {
		if _, ok := turnMap[it.TurnID]; ok || it.TurnID == "" {
			continue
		}
		orig, err := m.svc.TurnLookup(ctx, it.TurnID)
		if err != nil {
			continue
		}
		cp := *orig
		cp.ID = domain.NewTurnID()
		cp.SessionID = fork.ID
		cp.ExecutionID = ""
		cp.Metadata = copyMap(orig.Metadata)
		cp.Metadata["forked_from_turn"] = orig.ID
		turnMap[it.TurnID] = cp.ID
		newTurns = append(newTurns, &cp)
	}
	var last int64
	forked := map[string]any{
		"parent_session_id": src.ID, "fork_session_id": fork.ID, "at_turn_id": opts.AtTurnID,
		"position": opts.Position, "through_seq": through, "items_copied": len(items),
		"turns_copied": len(newTurns), "name": fork.Name,
	}
	err = m.svc.DB().WithTx(ctx, func(tx *sqlite.Tx) error {
		for _, t := range newTurns {
			if err := m.svc.Repos().Turns.InsertTx(ctx, tx, t); err != nil {
				return err
			}
		}
		for _, it := range items {
			cp := it
			cp.ID = domain.NewItemID()
			cp.SessionID = fork.ID
			cp.TurnID = turnMap[it.TurnID]
			if err := m.hist.InsertCopyTx(ctx, tx, &cp); err != nil {
				return err
			}
			last = it.Seq
		}
		if b := strings.TrimSpace(opts.Briefing); b != "" {
			content, _ := json.Marshal(map[string]any{"kind": "fork_briefing", "text": b})
			last++
			it := conversation.Item{ID: domain.NewItemID(), SessionID: fork.ID, Type: conversation.APISystem, Content: content, Seq: last, CreatedAt: time.Now().UTC()}
			if err := m.hist.InsertCopyTx(ctx, tx, &it); err != nil {
				return err
			}
		}
		if err := m.hist.SetItemSequenceTx(ctx, tx, fork.ID, last); err != nil {
			return err
		}
		for _, sid := range []string{src.ID, fork.ID} {
			p := copyAny(forked)
			p["session_id"] = sid
			raw, _ := json.Marshal(p)
			if _, err := m.svc.Repos().Events.AppendTx(ctx, tx, sid, events.NewEvent{Type: event.SessionForked, Version: 1, Payload: raw}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	m.svc.Events().Wake()
	m.copySubagentsForFork(ctx, src.ID, fork.ID, turnMap) // D348-32
	got, err := m.svc.SessionGet(ctx, fork.ID)
	if err != nil {
		return nil, err
	}
	return &ForkResult{Session: got, ThroughSeq: through, ItemsCopied: len(items), TurnsCopied: len(newTurns)}, nil
}

func copyMap(m map[string]string) map[string]string {
	out := make(map[string]string, len(m))
	for k, v := range m {
		out[k] = v
	}
	return out
}

func copyAny(m map[string]any) map[string]any {
	out := make(map[string]any, len(m)+1)
	for k, v := range m {
		out[k] = v
	}
	return out
}

// Checkpoints lists the rewind picker rows of a session.
func (m *Module) Checkpoints(ctx context.Context, sessionID string) ([]Checkpoint, error) {
	sess, err := m.svc.SessionGet(ctx, sessionID)
	if err != nil {
		return nil, err
	}
	db := m.svc.DB().SQL()
	turns, err := m.svc.Repos().Turns.ListBySessionTx(ctx, db, sessionID, 0)
	if err != nil {
		return nil, err
	}
	raw, err := m.hist.TurnItemBoundsTx(ctx, db, sessionID)
	if err != nil {
		return nil, err
	}
	bounds := make(map[string]TurnBounds, len(raw))
	for id, b := range raw {
		bounds[id] = TurnBounds{First: b[0], Last: b[1]}
	}
	snaps, err := m.snaps.ListBySessionTx(ctx, db, sessionID)
	if err != nil {
		return nil, err
	}
	cps := BuildCheckpoints(turns, bounds, snaps, 120)
	m.restoreStats(ctx, sess.WorkspacePath, cps, snaps)
	return cps, nil
}

// RestoreStats is what restoring the code to a checkpoint would change
// now, as Claude Code's rewind list and confirmation count it (its
// diffStatsForRestore: `N files changed +A -R`, `, can't restore N
// more`, `Code changes unknown`).
type RestoreStats struct {
	// Files are the workspace-relative paths whose content now differs
	// from the checkpoint's (sorted).
	Files []string `json:"files"`
	// Added and Removed count the lines added and removed since the
	// checkpoint in those files.
	Added   int `json:"added"`
	Removed int `json:"removed"`
	// Unrestorable counts the paths changed since the checkpoint that
	// have no usable pre-image.
	Unrestorable int `json:"unrestorable"`
	// Unknown is set when a file or a pre-image could not be read, so
	// the counts are not complete.
	Unknown bool `json:"unknown"`
}

// restoreStats fills Checkpoint.Restore: for each checkpoint, the
// difference between the files now and their first pre-image taken at
// or after the checkpoint's turn (what a code restore would put back).
func (m *Module) restoreStats(ctx context.Context, root string, cps []Checkpoint, snaps []*sqlite.FileSnapshot) {
	if m.snap == nil || len(cps) == 0 {
		return
	}
	byTurn := map[string][]*sqlite.FileSnapshot{}
	for _, sn := range snaps {
		if sn.RestoredAt == nil {
			byTurn[sn.TurnID] = append(byTurn[sn.TurnID], sn)
		}
	}
	type delta struct {
		added, removed int
		same, unknown  bool
	}
	type current struct {
		data   string
		exists bool
		err    bool
	}
	now := map[string]current{}
	cache := map[string]delta{}
	measure := func(sn *sqlite.FileSnapshot) delta {
		if d, ok := cache[sn.ID]; ok {
			return d
		}
		cur, ok := now[sn.Path]
		if !ok {
			switch state, _ := Probe(root, sn.Path); state {
			case StateAbsent:
			case StateFile:
				data, err := ReadFile(root, sn.Path, m.snap.maxBytes())
				cur = current{data: string(data), exists: true, err: err != nil}
			default:
				cur.err = true
			}
			now[sn.Path] = cur
		}
		var d delta
		before := ""
		switch {
		case cur.err:
			d.unknown = true
		case sn.Existed:
			data, err := m.snap.Blobs.Get(ctx, sn.ArtifactID)
			if sn.ArtifactID == "" || err != nil {
				d.unknown = true
			}
			before = string(data)
		}
		if !d.unknown {
			diff := UnifiedDiff(sn.Path, before, cur.data, sn.Existed, cur.exists, 0)
			d.same = diff == ""
			lines := strings.Split(diff, "\n")
			for _, l := range lines[min(2, len(lines)):] { // past the two file headers
				switch {
				case strings.HasPrefix(l, "+"):
					d.added++
				case strings.HasPrefix(l, "-"):
					d.removed++
				}
			}
		}
		cache[sn.ID] = d
		return d
	}
	// From the newest checkpoint back: the first pre-image of a path in
	// an older turn replaces the one a newer turn took.
	first := map[string]*sqlite.FileSnapshot{}
	for i := len(cps) - 1; i >= 0; i-- {
		seen := map[string]bool{}
		for _, sn := range byTurn[cps[i].TurnID] {
			if !seen[sn.Path] {
				seen[sn.Path], first[sn.Path] = true, sn
			}
		}
		st := &RestoreStats{Files: []string{}}
		for path, sn := range first {
			if sn.Skipped != "" {
				st.Unrestorable++
				continue
			}
			switch d := measure(sn); {
			case d.unknown:
				st.Unknown = true
			case !d.same:
				st.Files = append(st.Files, path)
				st.Added += d.added
				st.Removed += d.removed
			}
		}
		sort.Strings(st.Files)
		cps[i].Restore = st
	}
}

// Export renders the session's visible conversation.
func (m *Module) Export(ctx context.Context, sessionID string, opts ExportOptions) (string, int, error) {
	if !ValidFormat(opts.Format) {
		return "", 0, fmt.Errorf("%w: format must be markdown, text or jsonl", errInvalid)
	}
	sess, err := m.svc.SessionGet(ctx, sessionID)
	if err != nil {
		return "", 0, err
	}
	items, err := m.hist.VisibleTx(ctx, m.svc.DB().SQL(), sessionID)
	if err != nil {
		return "", 0, err
	}
	opts.Title, opts.SessionID, opts.WorkspacePath = sess.Name, sess.ID, sess.WorkspacePath
	out, err := Export(items, opts)
	return out, len(items), err
}

// forkConfig is the configuration a fork starts with: the source's.
// The fingerprint of the API key the source began with is salted with
// the source's id, so a copy of it never equals the fork's own, and
// print mode refused to resume every fork ("Nothing was sent: this
// session can't continue on your current API key"). When the source
// still runs on the key it began with (now is its current fingerprint),
// the copy is left out and the fork's first turn records its own. With
// another key the copy stays, and the refusal with it.
func forkConfig(src map[string]string, now string) map[string]string {
	c := copyMap(src)
	if c[application.ConfigAPIKeyFingerprint] == now {
		delete(c, application.ConfigAPIKeyFingerprint)
	}
	return c
}

// branchName is Claude Code 2.1.337's default title of a branch: the
// first prompt (white space collapsed, at most 100 characters; "Branched
// session" without one) followed by " (Branch)", or " (Branch N)" with
// the first N from 2 that no session takes yet.
func (m *Module) branchName(ctx context.Context, items []conversation.Item) string {
	base := ""
	for _, it := range items {
		if it.Type != conversation.UserMessage {
			continue
		}
		var c struct {
			Text string `json:"text"`
		}
		_ = json.Unmarshal(it.Content, &c)
		if t := strings.Join(strings.Fields(c.Text), " "); t != "" {
			r := []rune(t)
			if len(r) > 100 {
				r = r[:100]
			}
			base = strings.TrimRight(string(r), " ")
			break
		}
	}
	if base == "" {
		base = "Branched session"
	}
	first := base + " (Branch)"
	sessions, err := m.svc.SessionList(ctx, nil, 0)
	if err != nil {
		return first
	}
	taken := map[int]bool{}
	pre := base + " (Branch"
	for _, s := range sessions {
		n, ok := strings.CutPrefix(s.Name, pre)
		if !ok {
			continue
		}
		if n == ")" {
			taken[1] = true
			continue
		}
		var k int
		if _, err := fmt.Sscanf(n, " %d)", &k); err == nil && fmt.Sprintf(" %d)", k) == n {
			taken[k] = true
		}
	}
	if !taken[1] {
		return first
	}
	k := 2
	for taken[k] {
		k++
	}
	return fmt.Sprintf("%s (Branch %d)", base, k)
}
