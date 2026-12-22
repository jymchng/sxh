package transcript

import (
	"slices"
	"strings"

	"github.com/sxh-io/sxh/internal/tui/term"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// The sandbox's blocked sites under the call that tried them (Claude
// Code 2.1.353, D353-100; live captures in
// docs/cc-parity/captures/cc-2.1.353/sandbox-site-prompt):
//
//	  Ran 1 shell command
//	  ⎿  Blocked example.com                               (error colour)
//	  ⎿  ✔ Allowed example.net for this session            (green)
//	  ╭ Allow example.org in the sandbox?                  (warning colour)
//	  ╰ ctrl+x y always · ctrl+x o this session · ctrl+x d deny · https://code.claude.com/docs/en/sandboxing
//
// The first row names the sites that stay blocked: those not asked
// about yet, denied (ctrl+x d), or asked about elsewhere. Each site
// allowed on this prompt has its row; with one blocked site the row
// does not name it (`✔ Allowed for this session`, `✔ Always allowed in
// this project`). The two prompt rows ask about one site and stay
// while the question is open; they are not under the `⎿` connector.
//
// A path of sandbox.filesystem.ask (Claude Code 2.1.354; captures
// cc-2.1.354/sandbox-ask) is asked about in the same place. It has no
// Blocked row:
//
//	╭ Allow /home/me/priv in the sandbox? Sandboxed commands could then
//	│ read it and change it
//	╰ ctrl+x y always · ctrl+x o this session · ctrl+x d deny · <docs link>
//	⎿  ✔ Always allowed in all projects

// SandboxDocsURL is Claude Code's page the prompt links.
const SandboxDocsURL = "https://code.claude.com/docs/en/sandboxing"

// NetAllowed is a site allowed on the prompt under its call.
type NetAllowed struct {
	Host   string
	Always bool // a rule of the project; else for the session
	// Path: Host is a path of sandbox.filesystem.ask, and its rule is in
	// the user settings.
	Path bool
}

// NetState is what the client knows about the sites one call was
// blocked on (AutoRows.SetNet).
type NetState struct {
	// Asking is the site the prompt under the call asks about ("":
	// none), with the labels of the three keys (KeyAlways "": that
	// choice is not offered).
	Asking string
	// Path: Asking is a path of sandbox.filesystem.ask (Claude Code
	// 2.1.354). Write: a yes opens it for writing too. Reason is the
	// setting's.
	Path, Write                 bool
	Reason                      string
	KeyAlways, KeyOnce, KeyDeny string
	// Allowed are the sites allowed on that prompt, oldest first.
	Allowed []NetAllowed
}

// SetNet records the state of a call's blocked sites (a change of the
// rows: Gen moves).
func (a *AutoRows) SetNet(callID string, st NetState) {
	if a == nil || callID == "" {
		return
	}
	if a.net == nil {
		a.net = map[string]NetState{}
	}
	a.net[callID] = st
	a.nAnswer++
}

func (a *AutoRows) netOf(callID string) NetState {
	if a == nil {
		return NetState{}
	}
	return a.net[callID]
}

// netCall is one call of a group or row with sites the sandbox blocked.
type netCall struct {
	callID string
	hosts  []string
}

// netHost is a blocked site without its port (a result may name
// `example.com:80`; Claude Code's rows name the site).
func netHost(h string) string {
	// As net.SplitHostPort (the TUI imports no net package: pkg/client
	// boundary): "[v6]:port" or "host:port" with a single colon.
	digits := func(p string) bool { return p != "" && strings.Trim(p, "0123456789") == "" }
	if strings.HasPrefix(h, "[") {
		if i := strings.Index(h, "]:"); i > 1 && digits(h[i+2:]) {
			return h[1:i]
		}
		return h
	}
	if i := strings.LastIndexByte(h, ':'); i > 0 && strings.Count(h, ":") == 1 && digits(h[i+1:]) {
		return h[:i]
	}
	return h
}

// netRows are the rows of the blocked sites of calls, in call order.
func netRows(calls []netCall, c RenderCtx) []sline {
	var hosts []string
	var ask NetState
	var allowed []NetAllowed
	for _, nc := range calls {
		for _, h := range nc.hosts {
			h = netHost(h)
			if !slices.Contains(hosts, h) {
				hosts = append(hosts, h)
			}
		}
		st := c.O.Auto.netOf(nc.callID)
		allowed = append(allowed, st.Allowed...)
		if st.Asking != "" {
			ask = st
		}
	}
	// How many things the rows are about: one alone is not named.
	named := len(hosts)
	for _, a := range allowed {
		if !slices.Contains(hosts, a.Host) {
			named++
		}
	}
	if ask.Asking != "" && !slices.Contains(hosts, ask.Asking) {
		named++
	}
	if named == 0 {
		return nil
	}
	th, g := c.O.Theme, c.O.Glyphs
	clean := func(h string) string { return term.Sanitize(h, term.Inline) }
	var out []sline
	var blocked []string
	for _, h := range hosts {
		if h == ask.Asking || slices.ContainsFunc(allowed, func(a NetAllowed) bool { return a.Host == h }) {
			continue
		}
		blocked = append(blocked, clean(h))
	}
	w := max(c.W-ResultIndent, 1)
	if len(blocked) > 0 {
		out = append(out, resultBlock(wrapSpans([]span{tokSpan(th, theme.Error, "Blocked "+strings.Join(blocked, ", "))}, w, w), c)...)
	}
	for _, a := range allowed {
		name := ""
		if named > 1 {
			name = clean(a.Host) + " "
		}
		text := "✔ Allowed " + name + "for this session"
		if a.Always {
			text = "✔ Always allowed " + name + "in this project"
			if a.Path {
				text = "✔ Always allowed " + name + "in all projects"
			}
		}
		if g.ASCII {
			text = "+" + strings.TrimPrefix(text, "✔")
		}
		out = append(out, resultBlock(wrapSpans([]span{tokSpan(th, theme.Success, text)}, w, w), c)...)
	}
	if ask.Asking != "" {
		out = append(out, NetPromptRows(ask, "  ", c)...)
	}
	return out
}

// NetChoice is a choice of the question, as its key answers it.
type NetChoice byte

const (
	NetNone NetChoice = iota
	NetAlways
	NetOnce
	NetDeny
)

// NetPromptRows are the rows of the open question of st, after indent
// ("  " under a call; "" above the prompt input, where Claude Code draws
// it when a later message has moved the conversation on).
func NetPromptRows(st NetState, indent string, c RenderCtx) []sline {
	th, g := c.O.Theme, c.O.Glyphs
	sub := th.Spec(theme.Subtle)
	top, side, bottom := "╭", "│", "╰"
	if g.ASCII {
		top, side, bottom = "/", "|", "\\"
	}
	link := span{text: SandboxDocsURL, sp: sub}
	if c.O.Hyperlinks {
		link.link = SandboxDocsURL
	}
	w := max(c.W-term.Width(indent)-2, 1)
	text := "Allow " + term.Sanitize(st.Asking, term.Inline) + " in the sandbox?"
	if st.Path {
		text += " Sandboxed commands could then read it"
		if st.Write {
			text += " and change it"
		}
		if r := strings.TrimSpace(term.Sanitize(st.Reason, term.Inline)); r != "" {
			text += ". " + r
		}
	}
	head := wrapSpans([]span{tokSpan(th, theme.Warning, text)}, w, w)
	sep := span{text: " " + g.Sep + " ", sp: sub}
	var choices []span
	if st.KeyAlways != "" {
		choices = append(choices, span{text: st.KeyAlways + " always", sp: sub, hit: NetAlways}, sep)
	}
	choices = append(choices, span{text: st.KeyOnce + " this session", sp: sub, hit: NetOnce}, sep,
		span{text: st.KeyDeny + " deny", sp: sub, hit: NetDeny}, sep, link)
	var out []sline
	for i, l := range head {
		lead := top
		if i > 0 {
			lead = side
		}
		out = append(out, l.prefixed(plainSpan(indent), span{text: lead, sp: sub}, plainSpan(" ")))
	}
	for i, l := range wrapSpans(choices, w, w) {
		lead := span{text: bottom, sp: sub}
		if i > 0 {
			lead = plainSpan(" ")
		}
		out = append(out, l.prefixed(plainSpan(indent), lead, plainSpan(" ")))
	}
	return out
}

// NetPromptLines is NetPromptRows rendered (the rows above the prompt
// input).
func NetPromptLines(st NetState, c RenderCtx) []string {
	return fitLines(NetPromptRows(st, "", c), c.W)
}

// NetHit is the place of a choice in the question's rows: the cells
// [X0, X1) of row Row.
type NetHit struct {
	Row, X0, X1 int
	Choice      NetChoice
}

// NetPromptHits gives the question's rows as plain text and where its
// choices are in them (Claude Code 2.1.354: in fullscreen a click on a
// choice answers as its key). under: the question is under its call.
func NetPromptHits(st NetState, under bool, c RenderCtx) (rows []string, hits []NetHit) {
	indent := ""
	if under {
		indent = "  "
	}
	for i, l := range NetPromptRows(st, indent, c) {
		x := 0
		for _, s := range l {
			w := term.Width(s.text)
			if s.hit != NetNone {
				hits = append(hits, NetHit{Row: i, X0: x, X1: x + w, Choice: s.hit})
			}
			x += w
		}
		rows = append(rows, l.plain())
	}
	return rows, hits
}
