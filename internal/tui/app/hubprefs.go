package app

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/daemonlink"
	"github.com/sxh-io/sxh/internal/tui/hub"
	"github.com/sxh-io/sxh/internal/tui/prefs"
)

// Where the agents view's choices live (HUB-17, HUB-18).
//
// The grouping is Claude Code's fleetViewGroupMode in the global file
// (~/.sxh.json for ~/.claude.json): 2.1.337 reads
// `getGlobalConfig().fleetViewGroupMode ?? "state"` when the view opens
// and its switch-views key writes the new mode there. sxh has the modes
// "state" and "directory" (its group-by-workspace view).
//
// Pins, manual order, collapsed groups, seen markers and warnings are
// sxh's: the daemon keeps them per principal (client.prefs, key "hub")
// so that every client of the user agrees; <state>/tui/hub.json is the
// copy used when the daemon has no client_prefs or cannot be reached.
// Another client's change arrives as client.prefs.changed and the
// document is read again.

const (
	hubPrefsKey        = "hub"
	groupModeState     = "state"
	groupModeDirectory = "directory"
)

type hubPrefsSync struct {
	// loaded: the daemon's document was read for the open hub; loading:
	// the read is on its way.
	loaded, loading bool
	// dirty: out waits to be written to the daemon; sending: a write is
	// on its way (one at a time, the last one wins).
	dirty, sending bool
	out            hub.Prefs
	// watching: the wait for client.prefs.changed runs.
	watching bool
	// groupMode is a fleetViewGroupMode value to write ("" none).
	groupMode string
}

func hubSync(m *Model) *hubPrefsSync { return feature[hubPrefsSync](m, "tui5.hubprefs") }

type hubPrefsChangedMsg struct {
	ch  <-chan string
	key string
}

func init() {
	RegisterFrameHook(func(m *Model) tea.Cmd { return m.hubPrefsFrame() })
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(hubPrefsChangedMsg); ok {
			return func(m *Model, msg tea.Msg) tea.Cmd {
				r := msg.(hubPrefsChangedMsg)
				if r.key == hubPrefsKey {
					hubSync(m).loaded = false // read again (now if the hub is open)
				}
				return waitHubPrefs(m.ctx, r.ch)
			}
		}
		return nil
	})
}

// groupModeOf is the fleetViewGroupMode value of the hub's grouping.
func groupModeOf(p hub.Prefs) string {
	if p.GroupBy == hub.GroupByWorkspace {
		return groupModeDirectory
	}
	return groupModeState
}

// applyGroupMode sets the grouping from fleetViewGroupMode when the
// global file has one. Claude Code's "group" mode (its custom groups)
// opens as "state" where there are none, as in 2.1.337
// (`k==="group"&&!b?"state":k`).
func (m *Model) applyGroupMode(p *hub.Prefs) {
	switch m.prefs.String(prefs.FleetViewGroupMode) {
	case groupModeDirectory:
		p.GroupBy = hub.GroupByWorkspace
	case groupModeState, "group":
		p.GroupBy = ""
	}
}

// hubPrefsOpened is called when the hub opens with the local copy p.
func (m *Model) hubPrefsOpened(p *hub.Prefs) {
	m.applyGroupMode(p)
	st := hubSync(m)
	st.loaded = false
}

// hubPrefsSaved is called when the hub's choices changed to p.
func (m *Model) hubPrefsSaved(p hub.Prefs) {
	st := hubSync(m)
	st.dirty, st.out = true, p
	cur := m.prefs.String(prefs.FleetViewGroupMode)
	if cur == "" {
		cur = groupModeState
	}
	if mode := groupModeOf(p); mode != cur && !(cur == "group" && mode == groupModeState) {
		st.groupMode = mode
	}
}

func (m *Model) hubPrefsFrame() tea.Cmd {
	st := hubSync(m)
	var cmds []tea.Cmd
	if st.groupMode != "" {
		mode := st.groupMode
		st.groupMode = ""
		if m.o.Prefs != nil {
			cmds = append(cmds, m.setPref(prefs.FleetViewGroupMode, mode))
		} else {
			m.prefs = m.prefs.With(prefs.FleetViewGroupMode, mode)
		}
	}
	if !m.gate(string(daemonlink.GateClientPrefs)) {
		st.dirty = false
		return tea.Batch(cmds...)
	}
	if w, ok := m.o.Link.(daemonlink.PrefsWatcher); ok && !st.watching {
		st.watching = true
		cmds = append(cmds, waitHubPrefs(m.ctx, w.PrefsChanges()))
	}
	link, ctx := m.o.Link, m.ctx
	if m.hub() != nil && !st.loaded && !st.loading {
		st.loading = true
		cmds = append(cmds, async(func() func(*Model) tea.Cmd {
			var r struct {
				Value    json.RawMessage `json:"value"`
				Revision int64           `json:"revision"`
			}
			err := callInto(link, ctx, "client.prefs.get", map[string]any{"key": hubPrefsKey}, &r)
			return func(m *Model) tea.Cmd {
				m.hubPrefsRead(r.Value, r.Revision, err)
				return nil
			}
		}))
	}
	if st.dirty && !st.sending && !st.loading {
		st.dirty, st.sending = false, true
		out := st.out
		cmds = append(cmds, async(func() func(*Model) tea.Cmd {
			// Unconditional: the last change wins, as with one file.
			_ = callInto(link, ctx, "client.prefs.set", map[string]any{"key": hubPrefsKey, "value": out}, nil)
			return func(m *Model) tea.Cmd {
				hubSync(m).sending = false
				return nil
			}
		}))
	}
	return tea.Batch(cmds...)
}

// hubPrefsRead applies the daemon's document. With none stored yet the
// local choices are sent up; a change made while the read was on its
// way wins over what was read.
func (m *Model) hubPrefsRead(value json.RawMessage, revision int64, err error) {
	st := hubSync(m)
	st.loading, st.loaded = false, true
	if err != nil || st.dirty {
		return
	}
	h := m.hub()
	if h == nil {
		return
	}
	var p hub.Prefs
	if revision == 0 || len(value) == 0 || string(value) == "null" || json.Unmarshal(value, &p) != nil {
		if local := h.Prefs(); !hubPrefsEmpty(local) {
			st.dirty, st.out = true, local
		}
		return
	}
	// The grouping is this machine's (fleetViewGroupMode); the document's
	// group_by counts only where the global file has none.
	if m.prefs.String(prefs.FleetViewGroupMode) != "" {
		p.GroupBy = h.Prefs().GroupBy
	}
	h.SetPrefs(p)
	hubUI(m).prefs = p
	m.writeHubPrefsFile(p)
}

func hubPrefsEmpty(p hub.Prefs) bool {
	return len(p.Pinned) == 0 && len(p.Order) == 0 && len(p.Collapsed) == 0 && p.GroupBy == "" && len(p.Seen) == 0 && len(p.Warned) == 0
}

// writeHubPrefsFile stores the local copy (<state>/tui/hub.json).
func (m *Model) writeHubPrefsFile(p hub.Prefs) {
	path := m.hubPrefsPath()
	if path == "" {
		return
	}
	b, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return
	}
	tmp := path + ".tmp"
	if os.WriteFile(tmp, append(b, '\n'), 0o600) == nil {
		_ = os.Rename(tmp, path)
	}
}

// waitHubPrefs waits for the next client.prefs.changed.
func waitHubPrefs(ctx context.Context, ch <-chan string) tea.Cmd {
	if ch == nil {
		return nil
	}
	return func() tea.Msg {
		select {
		case key, ok := <-ch:
			if !ok {
				return nil
			}
			return hubPrefsChangedMsg{ch: ch, key: key}
		case <-ctx.Done():
			return nil
		}
	}
}
