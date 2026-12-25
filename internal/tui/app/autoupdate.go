package app

import (
	"context"
	"encoding/json"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The auto-updater and the daemon's own restarts on the notifications
// row (OWN-101, docs/cc-parity/settings-reload.md §5 rows 1, 3, 4).
//
// Claude Code's auto-updater (bundle 2.1.337 `mn`): it checks when the
// REPL mounts and every 30 minutes (`od(…, 1800000)`), installs in the
// background, and stops checking once an update is installed (status
// "success"); the running process keeps its version. The footer reads
// `✔ Update installed · Restart to update` or `✘ Auto-update failed ·
// Run claude doctor` (sxh: `sxh doctor`), and `Checking for updates…`
// during a check once a previous one found the latest version.

// UpdateResult is one auto-updater check (cli.AutoUpdateResult).
type UpdateResult struct {
	// Status is "success", "install_failed", "up_to_date", "skipped",
	// "disabled", "lock_contention" or "throttled".
	Status  string
	Version string
}

// autoUpdateEvery is the period of the check (Claude Code's 1800000 ms).
var autoUpdateEvery = 30 * time.Minute

type autoUpdateState struct {
	checking bool
	// seen: a check finished (Claude Code shows `Checking for
	// updates…` only once it knows the latest version).
	seen   bool
	status string
	stop   bool // installed, or turned off: no more checks
	// due, dueAt: the first check, autoUpdateStartDelay after the
	// program started (OWN-121: the check reads the settings through a
	// child process, 0.4 s of CPU, which ran beside the first frame and
	// the first keys).
	due   bool
	dueAt time.Time
}

// autoUpdateStartDelay is how long after the start the first check runs.
const autoUpdateStartDelay = time.Second

func autoUpd(m *Model) *autoUpdateState { return feature[autoUpdateState](m, "autoupdate") }

type (
	autoUpdateDone struct{ r UpdateResult }
	autoUpdateTick struct{}
)

// autoUpdateCheck runs one check off the event loop.
func (m *Model) autoUpdateCheck() tea.Cmd {
	st := autoUpd(m)
	if m.o.AutoUpdate == nil || st.stop || st.checking {
		return nil
	}
	st.checking = true
	run, ctx := m.o.AutoUpdate, m.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	return func() tea.Msg { return autoUpdateDone{r: run(ctx)} }
}

func (m *Model) autoUpdateDone(r UpdateResult) tea.Cmd {
	st := autoUpd(m)
	st.checking = false
	switch r.Status {
	case "success":
		st.status, st.stop, st.seen = statusline.AutoUpdaterInstalled, true, true
		return nil
	case "install_failed":
		st.status, st.seen = statusline.AutoUpdaterFailed, true
	case "disabled":
		st.status, st.stop = "", true
		return nil
	case "up_to_date", "skipped":
		// A later check that succeeds clears an earlier failure (Claude
		// Code 2.1.353: "Fixed the red "Auto-update failed" line staying
		// until you quit, even after a later update check succeeds").
		st.status, st.seen = "", true
	}
	return tea.Tick(autoUpdateEvery, func(time.Time) tea.Msg { return autoUpdateTick{} })
}

func init() {
	RegisterSetupHook(func(m *Model) tea.Cmd {
		if m.o.AutoUpdate != nil {
			st := autoUpd(m)
			st.due, st.dueAt = true, m.now.Add(autoUpdateStartDelay)
		}
		return nil
	})
	RegisterDeadlineHook(func(m *Model) time.Time {
		if st := autoUpd(m); st.due {
			return st.dueAt
		}
		return time.Time{}
	})
	RegisterFrameHook(func(m *Model) tea.Cmd {
		st := autoUpd(m)
		if !st.due || m.now.Before(st.dueAt) {
			return nil
		}
		st.due = false
		return m.autoUpdateCheck()
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		switch msg.(type) {
		case autoUpdateDone:
			return func(m *Model, msg tea.Msg) tea.Cmd { return m.autoUpdateDone(msg.(autoUpdateDone).r) }
		case autoUpdateTick:
			return func(m *Model, _ tea.Msg) tea.Cmd { return m.autoUpdateCheck() }
		}
		return nil
	})
	RegisterStatusValue(statusline.ValAutoUpdater, func(m *Model) string {
		st := autoUpd(m)
		if st.checking && st.seen {
			return statusline.AutoUpdaterChecking
		}
		return st.status
	})
	// runtime.restarting (feature daemon_auto_restart): the daemon says
	// why it restarts; the reconnect follows by itself.
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		if ev.Type != "runtime.restarting" {
			return nil
		}
		var p struct {
			Phase   string `json:"phase"`
			Message string `json:"message"`
		}
		if json.Unmarshal(ev.Payload, &p) != nil || p.Message == "" {
			return nil
		}
		switch p.Phase {
		case "invalid", "failed":
			m.toasts.ShowLead(p.Message, theme.Error, "", m.now, statusline.DefaultNoticeTimeout)
		case "pending":
			// Until the restart itself replaces it.
			m.toasts.Show(p.Message, m.now, 10*time.Minute)
		default:
			m.toasts.Show(p.Message, m.now, statusline.DefaultNoticeTimeout)
		}
		return nil
	})
}
