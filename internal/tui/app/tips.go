package app

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"

	"github.com/sxh-io/sxh/internal/sxhhome"
	"github.com/sxh-io/sxh/internal/tui/commands"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"

	"github.com/sxh-io/sxh/internal/tui/transcript"
)

// Spinner tips, as Claude Code 2.1.337 shows them: while a turn runs, a
// dim "⎿  Tip: …" line under the spinner (spinnerTipsEnabled, default
// on). One tip is chosen per turn among the relevant ones whose
// cooldown (sessions since it was last shown: numStartups minus its
// tipsHistory entry of ~/.sxh.json) has passed, by priority then by the
// longest time since shown; showing it records it in tipsHistory.
// spinnerTipsOverride adds an organization's tips: tips (strings or {id,
// text, cooldownSessions, priority}), tipsFile (a JSON file of the same,
// absolute or ~/ path) and label from the managed, flag and user
// settings; plain string tips only from the project files; with
// excludeDefault (and some tips) only those are shown.

// SpinnerTipsOverride is the setting's pref.
var spinnerTipsOverride = prefs.U("spinnerTipsOverride")

// Tip is one candidate.
type Tip struct {
	ID, Label, Text string
	Cooldown        int
	Priority        int
	// Command is a slash command the tip advertises: the tip is shown
	// only when this client has it.
	Command string
}

// builtinTips are sxh's own tips (Claude Code's list advertises its own
// commands and services).
var builtinTips = []Tip{
	{ID: "btw", Text: "Use /btw to ask a side question without interrupting the model", Cooldown: 5, Command: "btw"},
	{ID: "model", Text: "Use /model to switch models and effort", Cooldown: 10, Command: "model"},
	{ID: "config", Text: "Run /config to change settings", Cooldown: 10, Command: "config"},
	{ID: "resume", Text: "Use /resume to pick up an earlier session", Cooldown: 10, Command: "resume"},
	{ID: "shell", Text: "Start a prompt with ! to run a shell command", Cooldown: 10},
	{ID: "mention", Text: "Type @ to mention a file", Cooldown: 10},
	{ID: "rewind", Text: "Use /rewind to go back to an earlier point of the conversation", Cooldown: 15, Command: "rewind"},
	{ID: "statusline", Text: "Use /statusline to show your own status line", Cooldown: 20, Command: "statusline"},
	{ID: "doctor", Text: "Run /doctor to check your setup", Cooldown: 20, Command: "doctor"},
	{ID: "compact", Text: "Use /compact to summarize the conversation and free context", Cooldown: 15, Command: "compact"},
	{ID: "loop", Text: "Use /loop to run a prompt on a schedule", Cooldown: 20, Command: "loop"},
	{ID: "export", Text: "Use /export to save the conversation to a file", Cooldown: 20, Command: "export"},
}

const (
	tipCustomPrefix = "custom-tip-"
	tipOrgPrefix    = "org-tip:"
	tipFilePrefix   = "org-tip:file:"
	tipMax          = 200
	tipMaxLen       = 500
	tipLabelMax     = 40
	tipFileMax      = 262144
	tipDefaultLabel = "Tip"
)

var tipIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

// tipState is the tip chosen for each turn.
type tipState struct {
	byTurn  map[string]*Tip
	picking string // the turn a pick is running for
	// fileTips caches the tipsFile (read once per process, as Claude
	// Code's).
	filePath string
	fileRaw  []json.RawMessage
}

func tips(m *Model) *tipState { return feature[tipState](m, "tips") }

// cleanTip is Claude Code's tip sanitizing: line breaks to spaces,
// control and format characters dropped, runs of spaces folded.
func cleanTip(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\t' || r == '\n' || r == '\r' || r == ' ' || r == ' ':
			return ' '
		case unicode.Is(unicode.Cc, r) || unicode.Is(unicode.Cf, r) || (r >= 0xfe00 && r <= 0xfe0f) || r == 0x180e:
			return -1
		}
		return r
	}, term.Sanitize(s, term.Inline))
	for strings.Contains(s, "  ") {
		s = strings.ReplaceAll(s, "  ", " ")
	}
	return strings.TrimSpace(s)
}

// tipLabel is the label of an organization's tips ("Tip" by default).
func tipLabel(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return tipDefaultLabel
	}
	s = cleanTip(s)
	if r := []rune(s); len(r) > tipLabelMax {
		s = string(r[:tipLabelMax])
	}
	if s == "" {
		return tipDefaultLabel
	}
	return s
}

type tipOverride struct {
	Tips           []json.RawMessage `json:"tips"`
	TipsFile       *string           `json:"tipsFile"`
	Label          json.RawMessage   `json:"label"`
	ExcludeDefault *bool             `json:"excludeDefault"`
}

// tipScopes are the scopes whose spinnerTipsOverride is trusted, highest
// first (Claude Code: policy, flag, user).
var tipScopes = []string{"managed", "flag", "user"}

func (m *Model) tipOverrides(scopes []string) []tipOverride {
	var out []tipOverride
	for _, sc := range scopes {
		raw, ok := m.prefs.In(spinnerTipsOverride, sc)
		if !ok {
			continue
		}
		var o tipOverride
		if json.Unmarshal(raw, &o) == nil {
			out = append(out, o)
		}
	}
	return out
}

// tipsExcludeDefault is excludeDefault with some organization tip.
func (m *Model) tipsExcludeDefault() bool {
	trusted := m.tipOverrides(tipScopes)
	for _, o := range trusted {
		if o.ExcludeDefault != nil {
			if !*o.ExcludeDefault {
				return false
			}
			for _, t := range trusted {
				if len(t.Tips) > 0 || (t.TipsFile != nil && *t.TipsFile != "") {
					return true
				}
			}
			return false
		}
	}
	return false
}

// readTipsFile reads a tipsFile: a JSON array of tips, or {"tips": [...]}.
func readTipsFile(path, home string) []json.RawMessage {
	switch {
	case path == "~" || strings.HasPrefix(path, "~/"):
		if home == "" {
			return nil
		}
		path = filepath.Join(home, strings.TrimPrefix(strings.TrimPrefix(path, "~"), "/"))
	case !filepath.IsAbs(path) || strings.HasPrefix(path, `\\`):
		return nil
	}
	fi, err := os.Stat(path)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > tipFileMax {
		return nil
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var arr []json.RawMessage
	if json.Unmarshal(b, &arr) == nil {
		return arr
	}
	var obj struct {
		Tips []json.RawMessage `json:"tips"`
	}
	if json.Unmarshal(b, &obj) == nil {
		return obj.Tips
	}
	return nil
}

// orgTips are the organization's tips, the trusted ones first.
func (m *Model) orgTips(st *tipState) []Tip {
	trusted := m.tipOverrides(tipScopes)
	label := tipDefaultLabel
	for _, o := range trusted {
		if len(o.Label) > 0 {
			label = tipLabel(o.Label)
			break
		}
	}
	var out []Tip
	seen := map[string]bool{}
	add := func(id, text string, cooldown, priority int, label string) {
		if len(out) >= tipMax || seen[id] {
			return
		}
		text = cleanTip(text)
		if text == "" || len([]rune(text)) > tipMaxLen {
			return
		}
		seen[id] = true
		out = append(out, Tip{ID: id, Label: label, Text: text, Cooldown: cooldown, Priority: priority})
	}
	entry := func(raw json.RawMessage, id, label string, objects bool) {
		var s string
		if json.Unmarshal(raw, &s) == nil {
			add(id, s, 0, 0, label)
			return
		}
		if !objects {
			return
		}
		var o struct {
			ID       string   `json:"id"`
			Text     *string  `json:"text"`
			Cooldown *float64 `json:"cooldownSessions"`
			Priority *float64 `json:"priority"`
		}
		if json.Unmarshal(raw, &o) != nil || o.Text == nil || !tipIDPattern.MatchString(o.ID) {
			return
		}
		cd, pr := 0, 0
		if o.Cooldown != nil && *o.Cooldown >= 0 && *o.Cooldown == math.Trunc(*o.Cooldown) {
			cd = int(min(*o.Cooldown, 1000))
		}
		if o.Priority != nil && !math.IsNaN(*o.Priority) && !math.IsInf(*o.Priority, 0) {
			pr = int(max(-10, min(10, math.Trunc(*o.Priority))))
		}
		add(tipOrgPrefix+o.ID, *o.Text, cd, pr, label)
	}
	n := 0
	fileDone := false
	for _, o := range trusted {
		for _, raw := range o.Tips {
			entry(raw, tipCustomPrefix+strconv.Itoa(n), label, true)
			n++
		}
		if !fileDone && o.TipsFile != nil && *o.TipsFile != "" {
			fileDone = true
			if st.filePath != *o.TipsFile {
				st.filePath, st.fileRaw = *o.TipsFile, readTipsFile(*o.TipsFile, m.o.Term.Home)
			}
			for i, raw := range st.fileRaw {
				entry(raw, tipFilePrefix+strconv.Itoa(i), label, true)
			}
		}
	}
	// The project files give plain strings only, with the default label.
	for _, o := range m.tipOverrides([]string{"project", "local"}) {
		for _, raw := range o.Tips {
			entry(raw, tipCustomPrefix+strconv.Itoa(n), tipDefaultLabel, false)
			n++
		}
	}
	return out
}

// pickTip chooses among the candidates: the highest priority, then the
// one not shown for the most sessions (never shown first), then the
// first listed.
func pickTip(cands []Tip, numStartups int, history map[string]int) *Tip {
	since := func(id string) int {
		at, ok := history[id]
		if !ok {
			return math.MaxInt
		}
		return numStartups - at
	}
	var best *Tip
	for i := range cands {
		c := &cands[i]
		if since(c.ID) < c.Cooldown {
			continue
		}
		if best == nil || c.Priority > best.Priority || (c.Priority == best.Priority && since(c.ID) > since(best.ID)) {
			best = c
		}
	}
	return best
}

// tipCandidates are the tips that may show now.
func (m *Model) tipCandidates(st *tipState) []Tip {
	org := m.orgTips(st)
	if m.tipsExcludeDefault() {
		return org
	}
	var out []Tip
	for _, t := range builtinTips {
		if t.Command != "" {
			if _, ok := commands.Lookup(t.Command); !ok {
				continue
			}
		}
		t.Label = tipDefaultLabel
		out = append(out, t)
	}
	return append(out, org...)
}

// tipsEnabled is spinnerTipsEnabled (default on).
func (m *Model) tipsEnabled() bool {
	return m.prefs.Bool(prefs.SpinnerTips, true) && m.builtinOn(builtinSpinnerTips)
}

// maybePickTip starts choosing the tip of the running turn.
func (m *Model) maybePickTip() tea.Cmd {
	t := m.s.ActiveTurn()
	if t == nil || !m.tipsEnabled() {
		return nil
	}
	st := tips(m)
	if st.byTurn == nil {
		st.byTurn = map[string]*Tip{}
	}
	if _, done := st.byTurn[t.ID]; done || st.picking == t.ID {
		return nil
	}
	st.picking = t.ID
	cands := m.tipCandidates(st)
	var home sxhhome.Layout
	hasHome := false
	if m.o.Prefs != nil && m.o.Prefs.Home.Valid() {
		home, hasHome = m.o.Prefs.Home, true
	}
	turnID := t.ID
	return func() tea.Msg {
		numStartups, history := 0, map[string]int{}
		if hasHome {
			if g, err := home.ReadGlobal(); err == nil && g != nil {
				numStartups = g.NumStartups
				for k, v := range g.TipsHistory {
					history[k] = v
				}
			}
		}
		tip := pickTip(cands, numStartups, history)
		if tip != nil && hasHome {
			_ = home.UpdateGlobal(func(g *sxhhome.Global) error {
				if g.TipsHistory == nil {
					g.TipsHistory = map[string]int{}
				}
				g.TipsHistory[tip.ID] = g.NumStartups
				return nil
			})
		}
		return later(func(m *Model) tea.Cmd {
			st := tips(m)
			if st.byTurn == nil {
				st.byTurn = map[string]*Tip{}
			}
			st.byTurn[turnID] = tip
			if st.picking == turnID {
				st.picking = ""
			}
			return nil
		})
	}
}

// tipLines are the "⎿  Tip: …" rows of the running turn (nil = none). A
// tip longer than the row goes on under its text (Claude Code 2.1.358,
// live at 60, 80 and 100 columns: "  ⎿  Tip: … to resume" / "     a
// session").
func (m *Model) tipLines(w int) []string {
	t := m.s.ActiveTurn()
	if t == nil || !m.tipsEnabled() {
		return nil
	}
	tip := tips(m).byTurn[t.ID]
	if tip == nil {
		return nil
	}
	label := tip.Label
	if label == "" {
		label = tipDefaultLabel
	}
	head := "  " + m.g.Gutter + " " + transcript.Gap(m.g)
	hang := strings.Repeat(" ", term.Width(head))
	var out []string
	for i, l := range term.Wrap(label+": "+tip.Text, max(w-term.Width(head), 1)) {
		pre := hang
		if i == 0 {
			pre = head
		}
		out = append(out, m.th.Render(theme.Subtle, pre+l))
	}
	return out
}

func init() {
	RegisterChangeHook(func(m *Model, ch state.Change) tea.Cmd {
		if !ch.Turns && !ch.Session {
			return nil
		}
		return m.maybePickTip()
	})
	// Under the spinner, unless the task list takes that place (as in
	// Claude Code).
	RegisterLiveSection(LiveSection{Name: "tip", Priority: 10, Render: func(m *Model, w int, o LiveOpts) []string {
		if !o.Spinner || o.PaneOpen || m.todoShown(o.Spinner) || m.taskPanelShown() {
			return nil
		}
		// A pending task takes the tip's place (Claude Code's "Next:").
		if l := m.nextTaskLine(w); l != "" {
			return []string{l}
		}
		return m.tipLines(w)
	}})
}
