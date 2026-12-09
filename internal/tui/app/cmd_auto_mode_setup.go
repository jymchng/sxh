package app

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/dialogs"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/theme"
	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// /auto-mode-setup, as Claude Code 2.1.339 (its auto-mode-setup wizard;
// docs/cc-parity/commands-audit.md): a consent form, a scan with a model
// call that runs as a background task of this client, the review of the
// proposal when it is ready, and the write to the user settings.
//
//	❯ /auto-mode-setup
//	  ⎿  Gathering data and drafting your auto-mode setup; back soon
//	…
//	∷ Saved to ~/.sxh/settings.json (environment). Run `sxh auto-mode config` to see the effective result.

// GateAutoModeSetup: permission.auto_mode.setup.* (feature
// auto_mode_setup).
const GateAutoModeSetup daemonlink.Gate = "auto_mode_setup"

// The command's texts (Claude Code 2.1.339, with sxh's names).
const (
	setupDescription = "Teach auto mode about your environment"
	setupArgsText    = "/auto-mode-setup doesn’t take arguments — run it on its own to open the setup dialog. In non-interactive mode, use --propose / --apply-file."
	setupRunningText = "An auto-mode setup is already in progress — the proposal review will pop up when the scan finishes. (The scan shows in the background tasks list.)"
	setupWrapText    = "An auto-mode setup is already wrapping up — if its proposal review hasn’t popped up, answer it when it does; if you just stopped the scan, it’s winding down — try again in a moment."
	setupStartedText = "Gathering data and drafting your auto-mode setup; back soon"
	setupDiscarded   = "Auto-mode proposal discarded — nothing was saved. Re-run /auto-mode-setup anytime."
	setupCallFailed  = "The model call didn’t complete. This is usually temporary — re-run /auto-mode-setup to try again."
	// setupOffText is sxh's own: Claude Code hides the command where
	// auto mode is turned off, which this client learns from the daemon.
	setupOffText = "Auto mode is turned off for this session, so /auto-mode-setup has nothing to set up."
	// setupPillText is the footer pill of the running scan.
	setupPillText = "auto-mode scan"
)

// The offer after repeated blocks (Claude Code's autoModeEnvSetup state
// in the global state file).
const (
	setupOfferDenials  = 5
	setupOfferStartups = 5
	setupOfferSnooze   = 7 * 24 * time.Hour
)

var setupOfferPref = prefs.G("autoModeEnvSetup")

// setupOfferState is the autoModeEnvSetup object.
type setupOfferState struct {
	Denials     int   `json:"denials,omitempty"`
	Dismissed   bool  `json:"dismissed,omitempty"`
	DismissedAt int64 `json:"dismissedAt,omitempty"`
}

// setupProposal is the proposal of permission.auto_mode.setup.propose.
type setupProposal struct {
	Environment []string `json:"environment"`
	Allow       []string `json:"allow"`
	SoftDeny    []string `json:"soft_deny"`
	HardDeny    []string `json:"hard_deny"`
	Remove      []string `json:"remove_from_permissions_allow"`
	Notes       []string `json:"notes"`
}

// setupSaved is the result of permission.auto_mode.setup.write.
type setupSaved struct {
	FilePath  string   `json:"filePath"`
	Keys      []string `json:"autoModeKeysWritten"`
	Preserved int      `json:"environmentEntriesPreserved"`
	Removed   []string `json:"permissionsAllowRemoved"`
	NotFound  []string `json:"permissionsAllowNotFound"`
	Skipped   bool     `json:"permissionsAllowSkipped"`
	Warnings  []string `json:"warnings"`
}

type setupWriteAnswer struct {
	OK      bool       `json:"ok"`
	Code    string     `json:"code"`
	Reason  string     `json:"reason"`
	Result  setupSaved `json:"result"`
	Command string     `json:"config_command"`
}

// autoSetupState is the setup this client runs.
type autoSetupState struct {
	seq     int
	mode    string // "append" or "replace"
	running bool
	started time.Time
	cancel  context.CancelFunc
	// proposal waits for its review (pending: the review opens when no
	// other dialog shows); saved waits for the flagged rules' answer.
	proposal *setupProposal
	pending  bool
	saved    *setupSaved
	command  string
	writing  bool
	// offerAsked: the offer's check ran for the current turn end.
	offerChecking bool
}

func autoSetup(m *Model) *autoSetupState { return feature[autoSetupState](m, "auto_mode_setup") }

// busy: the scan is over but its dialogs are not answered yet.
func (st *autoSetupState) wrapping() bool { return st.proposal != nil || st.saved != nil || st.writing }

const itemSetupNotice = "auto_mode_setup_notice"

func init() {
	daemonlink.RegisterGate(GateAutoModeSetup, []string{"permission.auto_mode.setup.propose"})
	commands.Register(&commands.Command{
		Name: "auto-mode-setup", Description: setupDescription, Gate: string(GateAutoModeSetup),
		// Claude Code's isEnabled: auto mode is available.
		Enabled: func(h commands.Host) bool {
			m := modelOf(h)
			return m == nil || (m.gate(string(daemonlink.GateAutoMode)) && !m.autoRefused())
		},
		Run: func(h commands.Host, args string) tea.Cmd { return modelOf(h).autoModeSetup(args) },
	})
	// The notice rows of the setup: Claude Code's system messages of
	// level "notice" (a dim ∷).
	transcript.RegisterItemOverride(state.ItemSystem, func(it *state.Item, c transcript.RenderCtx) ([]string, bool) {
		var v struct {
			Text    string `json:"text"`
			Subtype string `json:"subtype"`
		}
		if json.Unmarshal(it.Content, &v) != nil || v.Subtype != itemSetupNotice {
			return nil, false
		}
		return transcript.NoticeRowGlyph(v.Text, theme.Subtle, c), true
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case dialogs.SetupExistingMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd {
				mode := msg.(dialogs.SetupExistingMsg).Mode
				if mode == "" {
					return nil // cancelled: nothing is recorded
				}
				autoSetup(m).mode = mode
				return m.Push(dialogs.NewSetupConsent())
			}
		case dialogs.SetupConsentMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.setupScan(msg.(dialogs.SetupConsentMsg)) }
		case dialogs.SetupReviewMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.setupReviewed(msg.(dialogs.SetupReviewMsg)) }
		case dialogs.SetupFlaggedMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.setupFlagged(msg.(dialogs.SetupFlaggedMsg)) }
		case dialogs.SetupOfferMsg:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.setupOffered(msg.(dialogs.SetupOfferMsg)) }
		case dialogs.SetupScanStopMsg:
			return func(m *Model, _ tea.Msg) tea.Cmd { return m.setupStop() }
		case dialogs.SetupScanBackMsg:
			return func(m *Model, _ tea.Msg) tea.Cmd { return m.Push(m.newTasks()) }
		case dialogs.TaskOpenSetupIntent:
			return func(m *Model, _ tea.Msg) tea.Cmd {
				m.dlg.Remove(dialogs.TasksID)
				return m.openSetupScan(true)
			}
		}
		return nil
	})
	// The scan's detail counts seconds; a proposal that came in while
	// another dialog showed opens when the dialogs are gone.
	RegisterDeadlineHook(func(m *Model) time.Time {
		st := autoSetup(m)
		if st.pending || (st.running && m.dlg.Get(dialogs.SetupScanID) != nil) {
			return m.now.Add(time.Second)
		}
		return time.Time{}
	})
	RegisterFrameHook(func(m *Model) tea.Cmd { return m.setupOpenReview() })
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		switch ev.Type {
		case "permission.blocked":
			var p struct {
				Source     string `json:"source"`
				Classifier struct {
					Unavailable bool `json:"unavailable"`
				} `json:"classifier"`
			}
			if ev.Decode(&p) != nil || p.Source != "classifier" || p.Classifier.Unavailable {
				return nil
			}
			return m.setupCountDenial()
		case "turn.completed":
			return m.setupMaybeOffer()
		}
		return nil
	})
}

// setupNotice adds a row of the setup to the transcript: a notice (dim
// ∷) or a warning (∷ in the warning colour). Like the other notice rows
// it is a row of this client only.
func (m *Model) setupNotice(text string, warning bool) {
	if warning {
		m.commandNotice(text)
		return
	}
	var seq int64
	if items := m.s.Items(); len(items) > 0 {
		seq = items[len(items)-1].Seq
	}
	content, _ := json.Marshal(map[string]string{"text": text, "subtype": itemSetupNotice})
	it := state.Item{ID: "setup-notice-" + newQueryID(), SessionID: m.sid(), Type: state.ItemSystem,
		Content: content, Seq: seq, CreatedAt: m.now}
	m.tr.Sync(m.s, m.s.PutLocalItem(&it))
	m.tr.Bottom()
}

// autoModeSetup runs the command.
func (m *Model) autoModeSetup(args string) tea.Cmd {
	say := func(text string) tea.Cmd {
		return m.record("auto-mode-setup", args, text, recSystem, noticeFallback(text))
	}
	st := autoSetup(m)
	switch {
	case strings.TrimSpace(args) != "":
		return say(setupArgsText)
	case st.running:
		return say(setupRunningText)
	case st.wrapping():
		return say(setupWrapText)
	}
	return call(m, "permission.auto_mode.setup.status", map[string]any{"session_id": m.sid()},
		func(m *Model, r struct {
			Available   bool `json:"available"`
			HasExisting bool `json:"has_existing"`
			Running     bool `json:"running"`
		}, err error) tea.Cmd {
			switch {
			case err != nil:
				return m.recordFailed("auto-mode-setup", args, "/auto-mode-setup", err)
			case !r.Available:
				return say(setupOffText)
			case r.Running:
				return say(setupRunningText) // another client of the session scans
			}
			st := autoSetup(m)
			st.mode = "append"
			if r.HasExisting {
				return m.Push(dialogs.NewSetupExisting())
			}
			return m.Push(dialogs.NewSetupConsent())
		})
}

// setupScan starts the scan in the background after the consent form.
func (m *Model) setupScan(c dialogs.SetupConsentMsg) tea.Cmd {
	if c.Cancelled {
		return nil // nothing is recorded, as in Claude Code
	}
	st := autoSetup(m)
	if st.running || st.wrapping() {
		return nil
	}
	depth := "here"
	switch {
	case c.ShellHistory && c.HomeRepos:
		depth = "both"
	case c.ShellHistory:
		depth = "shell"
	case c.HomeRepos:
		depth = "repos"
	}
	if st.mode == "" {
		st.mode = "append"
	}
	ctx, cancel := context.WithCancel(daemonlink.LongCall(m.ctx))
	st.seq++
	seq := st.seq
	st.running, st.started, st.cancel = true, m.now, cancel
	params := map[string]any{
		"session_id": m.sid(), "posture": c.Posture, "scope": "project", "depth": depth,
		// The shell history is this user's: the client says where its
		// shell keeps it.
		"env": map[string]string{"histfile": os.Getenv("HISTFILE"), "xdg_data_home": os.Getenv("XDG_DATA_HOME"), "appdata": os.Getenv("APPDATA")},
	}
	link := m.o.Link
	scan := func() tea.Msg {
		var r struct {
			OK       bool           `json:"ok"`
			Code     string         `json:"code"`
			Reason   string         `json:"reason"`
			Proposal *setupProposal `json:"proposal"`
		}
		err := link.Call(ctx, "permission.auto_mode.setup.propose", params, &r)
		return later(func(m *Model) tea.Cmd {
			st := autoSetup(m)
			if st.seq != seq || !st.running {
				return nil // stopped
			}
			cancel()
			st.running, st.cancel = false, nil
			m.dlg.Remove(dialogs.SetupScanID)
			switch {
			case err != nil:
				m.setupNotice("Auto-mode setup scan failed: "+setupCallFailed, true)
			case !r.OK && r.Code == "aborted":
			case !r.OK || r.Proposal == nil:
				m.setupNotice("Auto-mode setup scan failed: "+orText(r.Reason, setupCallFailed), true)
			default:
				st.proposal, st.pending = r.Proposal, true
				return m.setupOpenReview()
			}
			return nil
		})
	}
	return tea.Batch(m.record("auto-mode-setup", "", setupStartedText, recSystem, noticeFallback(setupStartedText)), scan, m.arm())
}

func orText(s, def string) string {
	if strings.TrimSpace(s) == "" {
		return def
	}
	return s
}

// setupOpenReview opens the review of a waiting proposal once no other
// dialog shows.
func (m *Model) setupOpenReview() tea.Cmd {
	st := autoSetup(m)
	if !st.pending || st.proposal == nil || m.dlg.Len() > 0 {
		return nil
	}
	st.pending = false
	p := st.proposal
	return m.Push(dialogs.NewSetupReview(dialogs.SetupProposal{
		Environment: p.Environment, Allow: p.Allow, SoftDeny: p.SoftDeny, HardDeny: p.HardDeny, Notes: p.Notes}))
}

// setupStop stops the running scan; nothing is said, as in Claude Code.
func (m *Model) setupStop() tea.Cmd {
	st := autoSetup(m)
	if !st.running {
		return nil
	}
	if st.cancel != nil {
		st.cancel()
	}
	st.running, st.cancel = false, nil
	st.seq++
	m.dlg.Remove(dialogs.SetupScanID)
	// The daemon stops the scan when the call is cancelled; the explicit
	// call also stops it when the request is still on its way.
	return call(m, "permission.auto_mode.setup.cancel", map[string]any{"session_id": m.sid()},
		func(*Model, json.RawMessage, error) tea.Cmd { return nil })
}

// openSetupScan opens the detail of the running scan.
func (m *Model) openSetupScan(fromList bool) tea.Cmd {
	st := autoSetup(m)
	if !st.running {
		return nil
	}
	return m.Push(&dialogs.SetupScan{Started: st.started, FromList: fromList})
}

// newTasks builds the background tasks pane with this client's scan.
func (m *Model) newTasks() *dialogs.Tasks {
	d := dialogs.NewTasks()
	d.Setup = func() (time.Time, bool) {
		st := autoSetup(m)
		return st.started, st.running
	}
	return d
}

// openTasks opens what the tasks pill stands for: the scan's detail
// when the scan is the only task, else the tasks pane.
func (m *Model) openTasks() tea.Cmd {
	if m.pillText() == setupPillText {
		return m.openSetupScan(false)
	}
	return m.Push(m.newTasks())
}

// setupReviewed handles the review's answer.
func (m *Model) setupReviewed(r dialogs.SetupReviewMsg) tea.Cmd {
	st := autoSetup(m)
	p := st.proposal
	if p == nil {
		return nil
	}
	if !r.Accept {
		st.proposal = nil
		m.setupNotice(setupDiscarded, false)
		return nil
	}
	auto := map[string]any{"environment": p.Environment}
	for k, l := range map[string][]string{"allow": p.Allow, "soft_deny": p.SoftDeny, "hard_deny": p.HardDeny} {
		if len(l) > 0 {
			auto[k] = l
		}
	}
	st.writing = true
	return call(m, "permission.auto_mode.setup.write", map[string]any{"session_id": m.sid(), "mode": st.mode, "autoMode": auto},
		func(m *Model, a setupWriteAnswer, err error) tea.Cmd {
			st := autoSetup(m)
			st.writing, st.proposal = false, nil
			if err != nil || !a.OK {
				m.setupNotice("Auto-mode setup couldn’t save: "+setupErr(a, err)+". Re-run /auto-mode-setup to try again.", true)
				return nil
			}
			st.command = a.Command
			if len(p.Remove) == 0 {
				m.setupNotice(setupSavedText(a.Result, a.Command, 0, 0, 0), false)
				return nil
			}
			saved := a.Result
			st.saved = &saved
			return m.Push(dialogs.NewSetupFlagged(p.Remove))
		})
}

func setupErr(a setupWriteAnswer, err error) string {
	if err != nil {
		return errText(err)
	}
	return strings.TrimRight(orText(a.Reason, "the write was refused"), ".")
}

// setupFlagged handles the answer about the flagged permissions.allow
// rules; the setup is saved either way.
func (m *Model) setupFlagged(f dialogs.SetupFlaggedMsg) tea.Cmd {
	st := autoSetup(m)
	if st.saved == nil {
		return nil
	}
	saved, command := *st.saved, st.command
	if len(f.Remove) == 0 {
		st.saved = nil
		m.setupNotice(setupSavedText(saved, command, 0, 0, 0), false)
		return nil
	}
	st.saved, st.writing = nil, true
	return call(m, "permission.auto_mode.setup.write", map[string]any{"session_id": m.sid(), "removeFromPermissionsAllow": f.Remove},
		func(m *Model, a setupWriteAnswer, err error) tea.Cmd {
			autoSetup(m).writing = false
			if err != nil || !a.OK {
				m.setupNotice(setupSavedText(saved, command, 0, 0, 0)+"\nNote: removing the flagged permissions.allow entries failed: "+setupErr(a, err), true)
				return nil
			}
			skipped := 0
			if a.Result.Skipped {
				skipped = len(f.Remove)
			}
			m.setupNotice(setupSavedText(saved, command, len(a.Result.Removed), skipped, len(a.Result.NotFound)), false)
			return nil
		})
}

// setupSavedText is Claude Code's "Saved to" line.
func setupSavedText(r setupSaved, command string, removed, skipped, notFound int) string {
	n := func(v int, one, many string) string {
		if v == 1 {
			return one
		}
		return many
	}
	var b strings.Builder
	b.WriteString("Saved to " + r.FilePath + " (" + strings.Join(r.Keys, ", "))
	if v := r.Preserved; v > 0 {
		b.WriteString("; kept " + strconv.Itoa(v) + " existing environment " + n(v, "entry", "entries"))
	}
	if removed > 0 {
		b.WriteString("; removed " + strconv.Itoa(removed) + " permissions.allow " + n(removed, "entry", "entries"))
	}
	b.WriteString("). Run `" + orText(command, "sxh auto-mode config") + "` to see the effective result.")
	if skipped > 0 {
		b.WriteString(" Note: " + strconv.Itoa(skipped) + " " + n(skipped, "rule", "rules") + " couldn’t be removed — permissions.allow isn’t an array in your settings.")
	}
	if notFound > 0 {
		b.WriteString(" Note: " + strconv.Itoa(notFound) + " " + n(notFound, "rule was", "rules were") + " already gone from permissions.allow.")
	}
	if len(r.Warnings) > 0 {
		b.WriteString("\n" + strings.Join(r.Warnings, "\n"))
	}
	return b.String()
}

// ---- the offer after repeated blocks ----

func (m *Model) setupOfferState() setupOfferState {
	var s setupOfferState
	if raw, ok := m.prefs.Raw(setupOfferPref); ok {
		_ = json.Unmarshal(raw, &s)
	}
	return s
}

func quietPref(*Model, error) tea.Cmd { return nil }

// setupCountDenial counts a call auto mode blocked, up to the number
// the offer needs.
func (m *Model) setupCountDenial() tea.Cmd {
	s := m.setupOfferState()
	if s.Dismissed || s.Denials >= setupOfferDenials || m.s.PermissionMode() != ModeAuto {
		return nil
	}
	s.Denials++
	return m.setPrefsThen(quietPref, prefs.Change{Pref: setupOfferPref, Value: s})
}

// setupMaybeOffer offers the setup at the end of a turn in auto mode,
// after five blocks, from the fifth start on, when no settings scope
// sets autoMode.environment; "Not now" silences it for seven days.
func (m *Model) setupMaybeOffer() tea.Cmd {
	st := autoSetup(m)
	s := m.setupOfferState()
	starts, _ := m.prefs.Int(prefs.NumStartups)
	if st.offerChecking || st.running || st.wrapping() || m.dlg.Len() > 0 || m.s.PermissionMode() != ModeAuto ||
		!m.gate(string(GateAutoModeSetup)) || starts < setupOfferStartups || s.Denials < setupOfferDenials || s.Dismissed ||
		(s.DismissedAt > 0 && m.now.Sub(time.UnixMilli(s.DismissedAt)) < setupOfferSnooze) {
		return nil
	}
	st.offerChecking = true
	return call(m, "permission.auto_mode.setup.status", map[string]any{"session_id": m.sid()},
		func(m *Model, r struct {
			Available      bool `json:"available"`
			HasEnvironment bool `json:"has_environment"`
			Running        bool `json:"running"`
		}, err error) tea.Cmd {
			autoSetup(m).offerChecking = false
			if err != nil || !r.Available || r.HasEnvironment || r.Running || m.dlg.Len() > 0 {
				return nil
			}
			return m.Push(dialogs.NewSetupOffer())
		})
}

// setupOffered handles the offer's answer.
func (m *Model) setupOffered(o dialogs.SetupOfferMsg) tea.Cmd {
	s := m.setupOfferState()
	switch o.Choice {
	case "yes":
		return tea.Batch(m.setPrefsThen(quietPref, prefs.Change{Pref: setupOfferPref, Value: nil}), m.autoModeSetup(""))
	case "never":
		s.Dismissed = true
	default:
		s.DismissedAt = m.now.UnixMilli()
	}
	return m.setPrefsThen(quietPref, prefs.Change{Pref: setupOfferPref, Value: s})
}
