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

// SandboxDocsURL is Claude Code's page the prompt links.
const SandboxDocsURL = "https://code.claude.com/docs/en/sandboxing"

// NetAllowed is a site allowed on the prompt under its call.
type NetAllowed struct {
	Host   string
	Always bool // a rule of the project; else for the session
}

// NetState is what the client knows about the sites one call was
// blocked on (AutoRows.SetNet).
type NetState struct {
	// Asking is the site the prompt under the call asks about ("":
	// none), with the labels of the three keys.
	Asking                      string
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
	if len(hosts) == 0 {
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
		if len(hosts) > 1 {
			name = clean(a.Host) + " "
		}
		text := "✔ Allowed " + name + "for this session"
		if a.Always {
			text = "✔ Always allowed " + name + "in this project"
		}
		if g.ASCII {
			text = "+" + strings.TrimPrefix(text, "✔")
		}
		out = append(out, resultBlock(wrapSpans([]span{tokSpan(th, theme.Success, text)}, w, w), c)...)
	}
	if ask.Asking != "" {
		out = append(out, NetPromptRows(clean(ask.Asking), ask.KeyAlways, ask.KeyOnce, ask.KeyDeny, "  ", c)...)
	}
	return out
}

// NetPromptRows are the two rows of the question about a blocked site,
// after indent ("  " under a call; "" above the prompt input, where
// Claude Code draws it when a later message has moved the conversation
// on).
func NetPromptRows(host, always, once, deny, indent string, c RenderCtx) []sline {
	th, g := c.O.Theme, c.O.Glyphs
	sub := th.Spec(theme.Subtle)
	top, bottom := "╭", "╰"
	if g.ASCII {
		top, bottom = "/", "\\"
	}
	link := span{text: SandboxDocsURL, sp: sub}
	if c.O.Hyperlinks {
		link.link = SandboxDocsURL
	}
	w := max(c.W-term.Width(indent)-2, 1)
	head := wrapSpans([]span{tokSpan(th, theme.Warning, "Allow "+host+" in the sandbox?")}, w, w)
	keys := wrapSpans([]span{{text: always + " always " + g.Sep + " " + once + " this session " + g.Sep + " " + deny + " deny " + g.Sep + " ", sp: sub}, link}, w, w)
	var out []sline
	for i, l := range head {
		lead := span{text: top, sp: sub}
		if i > 0 {
			lead = plainSpan(" ")
		}
		out = append(out, l.prefixed(plainSpan(indent), lead, plainSpan(" ")))
	}
	for i, l := range keys {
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
func NetPromptLines(host, always, once, deny string, c RenderCtx) []string {
	return fitLines(NetPromptRows(host, always, once, deny, "", c), c.W)
}
