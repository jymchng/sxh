package app

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Questions and plan approval (PLAN-03, PLAN-04, PLAN-06, PLAN-07;
// docs/protocol/interactions.md). The daemon holds each request; the
// TUI opens a pane for every pending one, answers with
// interaction.answer, declines with interaction.cancel (Esc), and closes
// the pane when the resolution event arrives, whoever answered.

const (
	extDismissed          = "ui.dismissed"           // map[dialog id]bool: panes the user closed
	extInteractionsSeeded = "ui.interactions_seeded" // interaction.list done for this session
	extPlanPathAsked      = "ui.plan_path_asked"     // plan.get done for the Planning header
)

func dismissed(s *state.Session) map[string]bool {
	d, _ := s.Ext(extDismissed).(map[string]bool)
	if d == nil {
		d = map[string]bool{}
		s.SetExt(extDismissed, d)
	}
	return d
}

// canAnswer reports whether this attachment may answer: questions need a
// controller, plans an approver (required_role).
func (m *Model) canAnswer(in *state.Interaction) bool {
	if in.RequiredRole == "approver" || (in.RequiredRole == "" && in.Kind == state.KindPlan) {
		return m.o.Role.CanApprove()
	}
	return m.o.Role.CanSubmit()
}

// editorArgv is $VISUAL or $EDITOR split into words (vi when unset).
func editorArgv() []string {
	for _, v := range []string{"VISUAL", "EDITOR"} {
		if f := strings.Fields(os.Getenv(v)); len(f) > 0 {
			return f
		}
	}
	return []string{"vi"}
}

// editorName names the editor in hints ("$EDITOR" when unset).
func editorName() string {
	for _, v := range []string{"VISUAL", "EDITOR"} {
		if f := strings.Fields(os.Getenv(v)); len(f) > 0 {
			return filepath.Base(f[0])
		}
	}
	return "$EDITOR"
}

// openInteractions pushes a pane for each pending question or plan that
// has none (and was not dismissed by the user).
func (m *Model) openInteractions() {
	gone := dismissed(m.s)
	for _, in := range state.PendingInteractions(m.s) {
		var id string
		switch in.Kind {
		case state.KindPlan:
			id = dialogs.PlanID(in.ID)
		case state.KindQuestion:
			id = dialogs.QuestionID(in.ID)
		case state.KindElicitation:
			id = dialogs.ElicitationID(in.ID)
		default:
			continue
		}
		if m.dlg.Get(id) != nil || gone[id] {
			continue
		}
		can := m.canAnswer(in)
		if in.Kind == state.KindElicitation {
			m.dlg.Push(dialogs.NewElicitation(in, dialogs.ElicitationOptions{
				ClientID: m.o.Link.ClientID(), CanAnswer: can, Role: string(m.o.Role),
			}))
		} else if in.Kind == state.KindPlan {
			m.dlg.Push(dialogs.NewPlan(m.env(), in, dialogs.PlanOptions{
				ClientID: m.o.Link.ClientID(), CanAnswer: can, Role: string(m.o.Role),
				Home: m.o.Term.Home, Editor: editorName(),
				ClearContext: m.prefs.Bool(prefs.ShowClearContextPlan, false),
				UsedPercent:  m.contextUsedPercent(),
			}))
		} else {
			timeout, countdown := m.questionTimeout()
			m.dlg.Push(dialogs.NewQuestion(in, dialogs.QuestionOptions{
				ClientID: m.o.Link.ClientID(), CanAnswer: can, Role: string(m.o.Role),
				Editor:     editorDisplayName(m.editorArgv()),
				AFKTimeout: timeout, AFKCountdown: countdown, Opened: m.now,
				Images: m.gate(gateQuestionImages) && m.gate(string(daemonlink.GateImageInput)),
			}))
		}
		m.comp.CloseMenu()
	}
}

// interactionDoneMsg is the outcome of interaction.answer/cancel.
type interactionDoneMsg struct {
	iid, kind, op string
	err           error
}

// interactionCall answers or cancels, attaching first when the request
// belongs to another session (a child agent's).
// gateQuestionImages: interaction.answer takes a question's pasted
// images.
const gateQuestionImages = "question_images"

func (m *Model) interactionCall(iid, kind, method string, params map[string]any) tea.Cmd {
	return m.interactionCallImages(iid, kind, method, params, nil)
}

// interactionCallImages is interactionCall for an answer with pasted
// images: each is sent first with input.image.upload to the
// interaction's session, and the answer names them (answer.images).
func (m *Model) interactionCallImages(iid, kind, method string, params map[string]any, images []dialogs.QuestionImage) tea.Cmd {
	link, ctx, own := m.o.Link, m.ctx, m.s.ID()
	sid := own
	if in := state.InteractionByID(m.s, iid); in != nil && in.SessionID != "" {
		sid = in.SessionID
	}
	role := daemonlink.RoleController
	if kind == state.KindPlan {
		role = daemonlink.RoleApprover
	}
	return func() tea.Msg {
		if sid != own {
			if _, err := link.Attach(ctx, sid, role); err != nil {
				return interactionDoneMsg{iid: iid, kind: kind, op: method, err: err}
			}
			defer func() { _ = link.Detach(ctx, sid) }()
		}
		if len(images) > 0 {
			var blocks []map[string]any
			for _, im := range images {
				id, err := uploadImage(ctx, link, sid, im.Data)
				if err != nil {
					return interactionDoneMsg{iid: iid, kind: kind, op: method, err: err}
				}
				blocks = append(blocks, map[string]any{"type": "image", "image_id": id})
			}
			if ans, ok := params["answer"].(map[string]any); ok {
				ans["images"] = blocks
			}
		}
		err := link.Call(ctx, method, params, nil)
		return interactionDoneMsg{iid: iid, kind: kind, op: method, err: err}
	}
}

func (m *Model) interactionDone(r interactionDoneMsg) tea.Cmd {
	id := dialogs.QuestionID(r.iid)
	what := "Question"
	switch r.kind {
	case state.KindPlan:
		id, what = dialogs.PlanID(r.iid), "Plan"
	case state.KindElicitation:
		id, what = dialogs.ElicitationID(r.iid), "MCP input request"
	}
	if r.err == nil {
		if in := state.InteractionByID(m.s, r.iid); in != nil && in.SessionID != m.s.ID() {
			// A child's request: its events do not reach this stream.
			m.dlg.Remove(id)
		}
		return nil
	}
	if daemonlink.IsCode(r.err, daemonlink.CodeConflict) {
		// Resolved on the daemon; its event may not have arrived yet.
		dismissed(m.s)[id] = true
		m.dlg.Remove(id)
		m.toasts.Show(what+" was already answered", m.now, 4*time.Second)
		return nil
	}
	if f, ok := m.dlg.Get(id).(interface{ Failed() }); ok {
		f.Failed()
	}
	m.toasts.Show("answer failed: "+r.err.Error(), m.now, 6*time.Second)
	return nil
}

// planDoc is plan.get's result.
type planDoc struct {
	Path    string `json:"path"`
	Content string `json:"content"`
	Exists  bool   `json:"exists"`
}

// planGotMsg carries plan.get for a pane (refresh or edit) or for the
// Planning header (iid empty).
type planGotMsg struct {
	iid  string
	edit bool
	doc  planDoc
	err  error
}

func (m *Model) getPlan(iid string, edit bool) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		var d planDoc
		err := link.Call(ctx, "plan.get", map[string]any{"session_id": sid}, &d)
		return planGotMsg{iid: iid, edit: edit, doc: d, err: err}
	}
}

// planEditedMsg is the editor's result.
type planEditedMsg struct {
	iid       string
	orig, got string
	err       error
}

// planSavedMsg is plan.update's outcome.
type planSavedMsg struct {
	iid     string
	content string
	err     error
}

func (m *Model) planGot(r planGotMsg) tea.Cmd {
	if r.err != nil {
		if r.iid != "" { // the Planning header just shows no path
			m.toasts.Show("plan.get failed: "+r.err.Error(), m.now, 6*time.Second)
		}
		return nil
	}
	if r.doc.Path != "" {
		state.SetPlanPath(m.s, r.doc.Path)
	}
	p, _ := m.dlg.Get(dialogs.PlanID(r.iid)).(*dialogs.Plan)
	if p != nil && r.doc.Exists {
		p.SetContent(r.doc.Content, r.doc.Path)
	}
	if !r.edit {
		return nil
	}
	f, err := os.CreateTemp("", "sxh-plan-*.md")
	if err != nil {
		m.toasts.Show("cannot edit the plan: "+err.Error(), m.now, 6*time.Second)
		return nil
	}
	name := f.Name()
	_, werr := f.WriteString(r.doc.Content)
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr != nil {
		_ = os.Remove(name)
		m.toasts.Show("cannot edit the plan: "+werr.Error(), m.now, 6*time.Second)
		return nil
	}
	argv := append(editorArgv(), name)
	c := exec.Command(argv[0], argv[1:]...) //nolint:gosec // the user's own editor
	iid, orig := r.iid, r.doc.Content
	return tea.ExecProcess(c, func(err error) tea.Msg {
		b, rerr := os.ReadFile(name)
		_ = os.Remove(name)
		if err == nil {
			err = rerr
		}
		return planEditedMsg{iid: iid, orig: orig, got: string(b), err: err}
	})
}

func (m *Model) planEdited(r planEditedMsg) tea.Cmd {
	switch {
	case r.err != nil:
		m.toasts.Show("editor failed: "+r.err.Error(), m.now, 6*time.Second)
		return nil
	case r.got == r.orig:
		m.toasts.Show("Plan unchanged", m.now, 3*time.Second)
		return nil
	}
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		err := link.Call(ctx, "plan.update", map[string]any{"session_id": sid, "content": r.got}, nil)
		return planSavedMsg{iid: r.iid, content: r.got, err: err}
	}
}

func (m *Model) planSaved(r planSavedMsg) tea.Cmd {
	if r.err != nil {
		m.toasts.Show("saving the plan failed: "+r.err.Error(), m.now, 6*time.Second)
		return nil
	}
	if p, ok := m.dlg.Get(dialogs.PlanID(r.iid)).(*dialogs.Plan); ok {
		p.SetContent(r.content, "")
	}
	m.toasts.Show("Plan saved · sxh sees the edited plan", m.now, 4*time.Second)
	return nil
}

// interactionsSeedMsg carries interaction.list at attach.
type interactionsSeedMsg struct {
	sid  string
	list []state.InteractionDTO
	err  error
}

// seedInteractions fetches the session's pending requests once (attach,
// /clear): a request made before the stream cursor still gets its pane.
func (m *Model) seedInteractions() tea.Cmd {
	if !m.gate(string(daemonlink.GateInteractions)) || m.s.ID() == "" {
		return nil
	}
	if done, _ := m.s.Ext(extInteractionsSeeded).(bool); done {
		return nil
	}
	m.s.SetExt(extInteractionsSeeded, true)
	link, ctx, sid := m.o.Link, m.ctx, m.s.ID()
	return func() tea.Msg {
		var out struct {
			Interactions []state.InteractionDTO `json:"interactions"`
		}
		err := link.Call(ctx, "interaction.list", map[string]any{"session_id": sid, "state": state.InteractionPending}, &out)
		return interactionsSeedMsg{sid: sid, list: out.Interactions, err: err}
	}
}

// planningHeader is the "Planning: <plan file>" row above the composer
// while the session is in plan mode (PLAN-02).
func (m *Model) planningHeader() string {
	if m.s.PermissionMode() != ModePlan {
		return ""
	}
	label := m.th.Render(theme.ModePlan, "Planning")
	path := state.PlanFileOf(m.s).Path
	if path == "" {
		return "  " + label
	}
	path = term.Sanitize(term.HomeRel(path, m.o.Term.Home), term.Inline)
	return "  " + label + m.th.Render(theme.Subtle, ": "+path)
}

func init() {
	RegisterUpdateHook(func(m *Model, msg tea.Msg) tea.Cmd {
		// A pane the user closed stays closed while its request waits
		// (inert panes of observers; /approvals can reopen it).
		if c, ok := msg.(dialogs.CloseMsg); ok {
			for _, pfx := range []string{"plan:", "question:", "elicitation:"} {
				if iid, ok := strings.CutPrefix(c.ID, pfx); ok {
					if state.InteractionByID(m.s, iid).Pending() {
						dismissed(m.s)[c.ID] = true
					}
				}
			}
		}
		m.openInteractions()
		cmds := []tea.Cmd{m.seedInteractions()}
		// The Planning header names the plan file: ask once per session.
		if m.s.PermissionMode() == ModePlan && state.PlanFileOf(m.s).Path == "" && m.gate(string(daemonlink.GatePlanFiles)) {
			if asked, _ := m.s.Ext(extPlanPathAsked).(bool); !asked {
				m.s.SetExt(extPlanPathAsked, true)
				cmds = append(cmds, m.getPlan("", false))
			}
		}
		return tea.Batch(cmds...)
	})

	RegisterLiveSection(LiveSection{Name: "planning", Priority: 30, Render: func(m *Model, w int, o LiveOpts) []string {
		h := m.planningHeader()
		if h == "" || o.PaneOpen {
			return nil
		}
		h = term.Truncate(h, w)
		if o.Spinner {
			return []string{"", h}
		}
		return []string{h, ""}
	}})

	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case dialogs.PlanAnswerIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				d := msg.(dialogs.PlanAnswerIntent)
				if d.ClearContext {
					return m.planClearContext(d)
				}
				ans := map[string]any{"approved": d.Approved}
				if d.Approved && d.NextMode != "" {
					ans["next_mode"] = d.NextMode
				}
				if d.Feedback != "" {
					ans["feedback"] = d.Feedback
				}
				return m.interactionCall(d.InteractionID, state.KindPlan, "interaction.answer",
					map[string]any{"interaction_id": d.InteractionID, "answer": ans, "idempotency_key": newIdemKey()})
			}
		case dialogs.QuestionAnswerIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				d := msg.(dialogs.QuestionAnswerIntent)
				ans := map[string]any{"answers": d.Answers}
				if len(d.Annotations) > 0 {
					ans["annotations"] = d.Annotations
				}
				if d.AFKTimeoutMs > 0 {
					// The pane continued by itself (question_afk.go).
					ans["afk_timeout_ms"] = d.AFKTimeoutMs
				}
				return m.interactionCallImages(d.InteractionID, state.KindQuestion, "interaction.answer",
					map[string]any{"interaction_id": d.InteractionID, "answer": ans, "idempotency_key": newIdemKey()}, d.Images)
			}
		case dialogs.ElicitationOpenURLIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				d := msg.(dialogs.ElicitationOpenURLIntent)
				openURL(d.URL)
				// Claude Code's waiting line of the url dialog.
				m.addNotice("MCP server “" + d.Server + "” — waiting for completion")
				return nil
			}
		case dialogs.ElicitationAnswerIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				d := msg.(dialogs.ElicitationAnswerIntent)
				ans := map[string]any{"action": d.Action}
				if d.Action == dialogs.ElicitAccept && d.Content != nil {
					ans["content"] = d.Content
				}
				return m.interactionCall(d.InteractionID, state.KindElicitation, "interaction.answer",
					map[string]any{"interaction_id": d.InteractionID, "answer": ans, "idempotency_key": newIdemKey()})
			}
		case dialogs.InteractionCancelIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				d := msg.(dialogs.InteractionCancelIntent)
				params := map[string]any{"interaction_id": d.InteractionID}
				if d.Reason != "" {
					params["reason"] = d.Reason
				}
				return m.interactionCall(d.InteractionID, d.Kind, "interaction.cancel", params)
			}
		case dialogs.PlanEditIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				return m.getPlan(msg.(dialogs.PlanEditIntent).InteractionID, true)
			}
		case dialogs.PlanRefreshIntent:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				return m.getPlan(msg.(dialogs.PlanRefreshIntent).InteractionID, false)
			}
		case interactionDoneMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.interactionDone(msg.(interactionDoneMsg)) }
		case planGotMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.planGot(msg.(planGotMsg)) }
		case planEditedMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.planEdited(msg.(planEditedMsg)) }
		case planSavedMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.planSaved(msg.(planSavedMsg)) }
		case interactionsSeedMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				r := msg.(interactionsSeedMsg)
				if r.err != nil || r.sid != m.s.ID() {
					return nil
				}
				ch := state.SeedInteractions(m.s, r.list)
				m.tr.Sync(m.s, ch)
				return m.syncDialogs(ch)
			}
		}
		return nil
	})
}

// answerValue renders one question's answer: a label, labels, or
// {"other": text}.
func answerValue(v json.RawMessage) string {
	var s string
	if json.Unmarshal(v, &s) == nil {
		return s
	}
	var l []string
	if json.Unmarshal(v, &l) == nil {
		return strings.Join(l, ", ")
	}
	var o struct {
		Other string `json:"other"`
	}
	if json.Unmarshal(v, &o) == nil {
		return o.Other
	}
	return ""
}

// contextUsedPercent is the share of the context window the last request
// used (-1 = unknown).
func (m *Model) contextUsedPercent() int {
	u := m.s.Usage()
	win := state.ContextWindow(m.s)
	if !u.Known || win <= 0 || u.LastInput <= 0 {
		return -1
	}
	return int(u.LastInput * 100 / int64(win))
}

// planClearContext implements a plan in a new conversation, as Claude
// Code 2.1.337 does for "Yes, clear context and …"
// (showClearContextOnPlanAccept): the plan is declined in the current
// session and its turn stopped, a new session starts in the chosen mode
// and gets "Implement the following plan: …" with the transcript path
// of the old one and the feedback typed.
func (m *Model) planClearContext(d dialogs.PlanAnswerIntent) tea.Cmd {
	link, ctx, sid := m.o.Link, m.ctx, m.sid()
	tid := ""
	if t := m.s.ActiveTurn(); t != nil {
		tid = t.ID
	}
	checkStorage := m.o.Caps.Methods["storage.status"]
	return func() tea.Msg {
		_ = link.Call(ctx, "interaction.cancel", map[string]any{"interaction_id": d.InteractionID,
			"reason": "The user approved the plan and started a new conversation to implement it"}, nil)
		if tid != "" {
			_ = link.Cancel(ctx, sid, tid)
		}
		path := ""
		if checkStorage {
			var st struct {
				Session struct {
					TranscriptPath string `json:"transcript_path"`
				} `json:"session"`
			}
			if link.Call(ctx, "storage.status", map[string]any{"session_id": sid}, &st) == nil {
				path = st.Session.TranscriptPath
			}
		}
		return later(func(m *Model) tea.Cmd {
			return m.newSessionWith(d.NextMode, planPrompt(d.Plan, path, d.Feedback))
		})
	}
}

// planPrompt is the first prompt of the new conversation.
func planPrompt(plan, transcript, feedback string) string {
	var b strings.Builder
	b.WriteString("Implement the following plan:\n\n")
	b.WriteString(plan)
	if transcript != "" {
		b.WriteString("\n\nIf you need specific details from before exiting plan mode (like exact code snippets, error messages, or content you generated), read the full transcript at: ")
		b.WriteString(transcript)
	}
	if feedback != "" {
		b.WriteString("\n\nUser feedback on this plan: ")
		b.WriteString(feedback)
	}
	return b.String()
}

// imageUploadChunk is the raw size of one input.image.upload chunk (its
// base64 stays under the daemon's message limit).
const imageUploadChunk = 384 << 10

// uploadImage sends image bytes with input.image.upload and returns the
// image's id.
func uploadImage(ctx context.Context, link daemonlink.Link, sid string, data []byte) (string, error) {
	id := ""
	for off := 0; ; off += imageUploadChunk {
		end := min(off+imageUploadChunk, len(data))
		params := map[string]any{"session_id": sid, "data": base64.StdEncoding.EncodeToString(data[off:end])}
		if id != "" {
			params["image_id"] = id
		}
		if end == len(data) {
			params["last"] = true
		}
		var res struct {
			ImageID string `json:"image_id"`
		}
		if err := link.Call(ctx, "input.image.upload", params, &res); err != nil {
			return "", err
		}
		id = res.ImageID
		if end == len(data) {
			return id, nil
		}
	}
}
