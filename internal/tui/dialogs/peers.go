package dialogs

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/tui/keymap"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The /peers (/list-agents) pane (MSG-10, CMD-24; BE-E2 messaging.md
// session.peers): the sessions this session can message, with the
// handle to use. Enter puts `/msg <handle> ` in the composer.

// PeersID is the pane id.
const PeersID = "peers"

// Peer is one session.peers entry.
type Peer struct {
	SessionID      string    `json:"session_id"`
	Name           string    `json:"name"`
	Addr           string    `json:"handle"` // the daemon's messaging handle (MSG-09)
	Ref            string    `json:"ref"`    // short ref when the handle collides
	Workspace      string    `json:"workspace"`
	Relation       string    `json:"relation"`
	Kind           string    `json:"kind"`
	Status         string    `json:"status"`
	QueuedMessages int       `json:"queued_messages"`
	LastActivityAt time.Time `json:"last_activity_at"`
}

// Handle is how /msg addresses the peer: its daemon handle, else its
// name, else its id. A handle shared with another session (Ref set) is
// not an address: the id is used.
func (p Peer) Handle() string {
	if p.Ref != "" {
		return p.SessionID
	}
	if p.Addr != "" {
		return p.Addr
	}
	if p.Name != "" && !strings.ContainsAny(p.Name, " \t") {
		return p.Name
	}
	return p.SessionID
}

// PeersResult is the session.peers result.
type PeersResult struct {
	Self     *Peer  `json:"self"`
	Parent   *Peer  `json:"parent"`
	Children []Peer `json:"children"`
	Tree     []Peer `json:"tree"`
	Peers    []Peer `json:"peers"`
}

// PrefillIntent puts text in the composer.
type PrefillIntent struct{ Text string }

// Peers is the /peers pane.
type Peers struct {
	res  *PeersResult
	err  string
	sel  int
	gate bool
}

// NewPeers builds the pane (gate: sxh-daemon serves session.peers).
func NewPeers(gate bool) *Peers { return &Peers{gate: gate} }

// Set stores the result.
func (d *Peers) Set(r *PeersResult, err string) { d.res, d.err = r, err }

func (d *Peers) ID() string                                             { return PeersID }
func (d *Peers) Placement() Placement                                   { return Pane }
func (d *Peers) Modal() bool                                            { return true }
func (d *Peers) Contexts() []keymap.Context                             { return []keymap.Context{keymap.Select} }
func (d *Peers) HandleKey(env Env, msg tea.KeyPressMsg) (bool, tea.Cmd) { return true, nil }
func (d *Peers) Sync(env Env, ch state.Change) tea.Cmd                  { return nil }
func (d *Peers) Height(env Env, w int) int                              { return len(d.View(env, w, 1<<20)) }

type peerGroup struct {
	title string
	rows  []Peer
}

func (d *Peers) groups() []peerGroup {
	if d.res == nil {
		return nil
	}
	var gs []peerGroup
	if d.res.Parent != nil {
		gs = append(gs, peerGroup{"Parent", []Peer{*d.res.Parent}})
	}
	if len(d.res.Children) > 0 {
		gs = append(gs, peerGroup{"Subagents", d.res.Children})
	}
	seen := map[string]bool{}
	if d.res.Self != nil {
		seen[d.res.Self.SessionID] = true
	}
	for _, g := range gs {
		for _, p := range g.rows {
			seen[p.SessionID] = true
		}
	}
	var tree []Peer
	for _, p := range d.res.Tree {
		if !seen[p.SessionID] {
			seen[p.SessionID] = true
			tree = append(tree, p)
		}
	}
	if len(tree) > 0 {
		gs = append(gs, peerGroup{"Same tree", tree})
	}
	var other []Peer
	for _, p := range d.res.Peers {
		if !seen[p.SessionID] {
			seen[p.SessionID] = true
			other = append(other, p)
		}
	}
	if len(other) > 0 {
		gs = append(gs, peerGroup{"Other sessions", other})
	}
	return gs
}

func (d *Peers) flat() []Peer {
	var out []Peer
	for _, g := range d.groups() {
		out = append(out, g.rows...)
	}
	return out
}

// HandleAction implements Dialog.
func (d *Peers) HandleAction(env Env, a keymap.Action, key string) (bool, tea.Cmd) {
	rows := d.flat()
	switch a {
	case keymap.SelectPrev:
		d.sel = max(d.sel-1, 0)
	case keymap.SelectNext:
		d.sel = min(d.sel+1, max(len(rows)-1, 0))
	case keymap.SelectAccept:
		if d.sel < len(rows) {
			return true, tea.Batch(Close(PeersID, ""), emitMsg(PrefillIntent{Text: "/msg " + rows[d.sel].Handle() + " "}))
		}
	case keymap.SelectCancel, keymap.AppEscape:
		return true, Close(PeersID, "")
	}
	return true, nil
}

// View implements Dialog.
func (d *Peers) View(env Env, w, h int) []string {
	th, g := env.Theme, env.Glyphs
	body := []string{"  " + th.Render(theme.TextStrong, "Sessions you can message")}
	switch {
	case !d.gate:
		body = append(body, "  "+th.Render(theme.Subtle, "needs daemon messaging (session.peers)"))
	case d.err != "":
		body = append(body, "  "+th.Render(theme.Error, "could not load: "+term.Sanitize(d.err, term.Inline)))
	case d.res == nil:
		body = append(body, "  "+th.Render(theme.Subtle, "loading"+g.Ellipsis))
	case len(d.flat()) == 0:
		body = append(body, "  "+th.Render(theme.Subtle, "No other sessions in this tree · allow more with session config message_peers"))
	}
	i := 0
	for _, grp := range d.groups() {
		body = append(body, "", "  "+th.Render(theme.Subtle, grp.title))
		for _, p := range grp.rows {
			marker := "  "
			if i == d.sel {
				marker = th.Render(theme.Suggestion, g.Prompt) + " "
			}
			meta := []string{orBlank(p.Relation, "other"), orBlank(strings.ToLower(p.Status), "idle")}
			if p.QueuedMessages > 0 {
				meta = append(meta, itoa(p.QueuedMessages)+" queued")
			}
			right := strings.Join(meta, " · ")
			avail := max(w-6-term.Width(right)-3, 8)
			label := "@" + p.Handle()
			if p.Ref != "" && p.Addr != "" {
				label = "@" + p.Addr + " [" + p.Ref + "]"
			}
			name := term.PadRight(term.TruncateWith(term.Sanitize(label, term.Inline), avail, g.Ellipsis), avail)
			body = append(body, "  "+marker+name+"   "+th.Render(theme.Subtle, right))
			i++
		}
	}
	hint := "Esc to close"
	if i > 0 {
		hint = "↑/↓ to navigate · Enter to write a message · Esc to close"
	}
	f := Frame{RuleTok: theme.RuleDashed, Margin: 2, Hint: term.TruncateWith(hint, w-2, g.Ellipsis)}
	return f.Render(env, body, w, h)
}
