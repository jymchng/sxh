package app

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/sxh-io/sxh/internal/ghproc"
	"github.com/sxh-io/sxh/internal/tui/prefs"
	"github.com/sxh-io/sxh/internal/tui/state"
	"github.com/sxh-io/sxh/internal/tui/statusline"
	"github.com/sxh-io/sxh/internal/tui/theme"
)

// Footer link badges, as Claude Code 2.1.337:
//
//   - the pull request of the workspace's branch (`gh pr view`) is the
//     first badge, "PR #12", coloured by its review state and linked to
//     its URL, or to prUrlTemplate ({host} {owner} {repo} {number}
//     {url});
//   - footerLinksRegexes ({type:"regex", pattern, url, label?}, read
//     from the managed, flag, user and daemon settings only) adds a
//     badge for each match in the turn's output (assistant text and
//     tool results since the last prompt): {name} placeholders take the
//     named groups (URL-encoded in the URL, whose origin must be literal
//     and whose scheme must be allowed). At most 5 such badges show,
//     newest first; /clear removes them.

const (
	footLinksMax     = 5
	footLinksPerPat  = footLinksMax * 4
	footLinkLabelMax = 28
	footLinkURLMax   = 2048
	footScanPerItem  = 8192
	footScanTotal    = 65536
	footScanItems    = 256
	prCheckEvery     = time.Minute
	prCheckTimeout   = 5 * time.Second
	valFooterLinks   = "footer.links"
	footLinkPRKey    = "current-pr"
)

// footLinkSchemes are the URL schemes a footer link may use.
var footLinkSchemes = map[string]bool{"https": true, "http": true, "vscode": true, "vscode-insiders": true,
	"cursor": true, "windsurf": true, "zed": true, "jetbrains": true, "idea": true, "slack": true,
	"linear": true, "notion": true, "figma": true}

type footLink struct {
	key, prefix, label, url, dedup string
	tone                           theme.Token
	toned                          bool
}

type footLinksState struct {
	links   []footLink
	prAt    time.Time
	prBusy  bool
	prKnown bool
	pr      prStatusMsg // the badge's pull request (prKnown)
	// prDue: the attach asked for the check; it starts on the first
	// frame at or after prDueAt, prStartDelay after the attach
	// (PERF-BOOT-13: gh is a process of its own, which must not compete
	// with the first frame; OWN-121: nor with the first keys, which it
	// did when it started one frame later, with 0.4 s of CPU).
	prDue   bool
	prDueAt time.Time
}

// prStartDelay is how long after an attach the pull request check
// starts.
const prStartDelay = time.Second

type prStatusMsg struct {
	number         int
	url, state, rv string
	draft          bool
	ok             bool
}

func footLinks(m *Model) *footLinksState { return feature[footLinksState](m, "footer_links") }

func init() {
	statusline.RegisterSegment(statusline.Segment{Name: "links", Priority: 10, Right: true,
		Render: func(c statusline.Ctx) (string, string) { return c.Val(valFooterLinks), "" }})
	RegisterStatusValue(valFooterLinks, func(m *Model) string { return m.footerLinksText() })
	RegisterAttachHook(func(m *Model) tea.Cmd {
		st := footLinks(m)
		st.links = keyedOnly(st.links) // /clear removes the matched badges
		st.prDue, st.prDueAt = true, m.now.Add(prStartDelay)
		return nil
	})
	RegisterDeadlineHook(func(m *Model) time.Time {
		if st := footLinks(m); st.prDue {
			return st.prDueAt
		}
		return time.Time{}
	})
	RegisterFrameHook(func(m *Model) tea.Cmd {
		st := footLinks(m)
		if !st.prDue || m.now.Before(st.prDueAt) {
			return nil
		}
		st.prDue = false
		return m.checkPR(true)
	})
	RegisterEventHook(func(m *Model, ev state.Event) tea.Cmd {
		switch ev.Type {
		case "turn.completed", "turn.failed", "turn.cancelled", "turn.interrupted":
			m.scanFooterLinks()
			return m.checkPR(false)
		}
		return nil
	})
	RegisterMsgHandler(func(msg tea.Msg) MsgHandler {
		if _, ok := msg.(prStatusMsg); !ok {
			return nil
		}
		return func(m *Model, msg tea.Msg) tea.Cmd {
			m.setPRBadge(msg.(prStatusMsg))
			return nil
		}
	})
}

func keyedOnly(ls []footLink) []footLink {
	var out []footLink
	for _, l := range ls {
		if l.key != "" {
			out = append(out, l)
		}
	}
	return out
}

// footerLinksText draws the badges.
func (m *Model) footerLinksText() string {
	st := footLinks(m)
	if len(st.links) == 0 {
		return ""
	}
	var parts []string
	for _, l := range st.links {
		label := l.label
		tok := theme.Subtle
		if l.toned {
			tok = l.tone
		}
		txt := m.th.Render(tok, label)
		if l.prefix != "" {
			txt = m.th.Render(theme.Subtle, l.prefix) + " " + txt
		}
		if m.o.Term.Hyperlinks {
			txt = ansi.SetHyperlink(l.url) + txt + ansi.ResetHyperlink()
		}
		parts = append(parts, txt)
	}
	return strings.Join(parts, " ")
}

// ---- footerLinksRegexes ----

type footLinkRule struct {
	Type    string `json:"type"`
	Pattern string `json:"pattern"`
	URL     string `json:"url"`
	Label   string `json:"label"`
}

// footLinkRules reads footerLinksRegexes from the trusted scopes.
func (m *Model) footLinkRules() []footLinkRule {
	var out []footLinkRule
	for _, scope := range []string{"managed", "flag", "user", "system"} {
		raw, ok := m.prefs.In(prefs.FooterLinksRegexes, scope)
		if !ok {
			continue
		}
		var entries []json.RawMessage
		if json.Unmarshal(raw, &entries) != nil {
			continue
		}
		for _, e := range entries {
			var r footLinkRule
			if json.Unmarshal(e, &r) == nil && r.Type == "regex" && r.Pattern != "" && r.URL != "" {
				out = append(out, r)
			}
		}
	}
	return out
}

// footScanText is the turn output since the last prompt.
func (m *Model) footScanText() string {
	items := m.s.Items()
	start := 0
	for i := len(items) - 1; i >= 0; i-- {
		if items[i].Type == state.ItemUser {
			start = i + 1
			break
		}
	}
	var chunks []string
	total, n := 0, 0
	for i := len(items) - 1; i >= start && total < footScanTotal && n < footScanItems; i-- {
		it := items[i]
		var txt string
		switch it.Type {
		case state.ItemAssistant:
			txt = it.Text()
		case state.ItemToolResult:
			_, txt, _ = it.ToolResult()
		default:
			continue
		}
		n++
		if txt == "" {
			continue
		}
		if len(txt) > footScanPerItem {
			txt = txt[len(txt)-footScanPerItem:]
		}
		chunks = append([]string{txt}, chunks...)
		total += len(txt) + 1
	}
	s := strings.Join(chunks, "\n")
	if len(s) > footScanTotal {
		s = s[len(s)-footScanTotal:]
	}
	return s
}

var footPlaceholder = regexp.MustCompile(`\{([^{}]+)\}`)

// footLinkOrigin is the literal origin of a URL template ("" = refused).
func footLinkOrigin(tmpl string) string {
	u, err := url.Parse(footPlaceholder.ReplaceAllString(tmpl, "x"))
	if err != nil || !footLinkSchemes[strings.ToLower(u.Scheme)] {
		return ""
	}
	return strings.ToLower(u.Scheme) + "://" + u.Host
}

func encodeURIComponent(s string) string {
	return strings.ReplaceAll(url.QueryEscape(s), "+", "%20")
}

// matchFooterLinks returns the badges the rules find in text, oldest
// first.
func matchFooterLinks(rules []footLinkRule, text string) []footLink {
	type hit struct {
		at int
		l  footLink
	}
	var hits []hit
	for _, r := range rules {
		re, err := regexp.Compile(r.Pattern)
		if err != nil {
			continue
		}
		origin := footLinkOrigin(r.URL)
		if origin == "" {
			continue
		}
		ms := re.FindAllStringSubmatchIndex(text, -1)
		if len(ms) > footLinksPerPat {
			ms = ms[len(ms)-footLinksPerPat:]
		}
		names := re.SubexpNames()
		for _, mi := range ms {
			groups := map[string]string{}
			for gi, name := range names {
				if name != "" && mi[2*gi] >= 0 {
					groups[name] = text[mi[2*gi]:mi[2*gi+1]]
				}
			}
			link := footPlaceholder.ReplaceAllStringFunc(r.URL, func(p string) string {
				return encodeURIComponent(groups[p[1:len(p)-1]])
			})
			if len(link) > footLinkURLMax || dotSegments(link) {
				continue
			}
			u, err := url.Parse(link)
			if err != nil || strings.ToLower(u.Scheme)+"://"+u.Host != origin {
				continue
			}
			label := text[mi[0]:mi[1]]
			if r.Label != "" {
				label = footPlaceholder.ReplaceAllStringFunc(r.Label, func(p string) string { return groups[p[1:len(p)-1]] })
			}
			label = truncRunes(strings.TrimSpace(stripControl(ansi.Strip(label))), footLinkLabelMax)
			if label == "" {
				continue
			}
			hits = append(hits, hit{at: mi[0], l: footLink{label: label, url: link}})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].at < hits[j].at })
	out := make([]footLink, len(hits))
	for i, h := range hits {
		out[i] = h.l
	}
	return out
}

func dotSegments(link string) bool {
	p := link
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	for _, seg := range strings.FieldsFunc(p, func(r rune) bool { return r == '/' || r == '\\' }) {
		s := strings.ToLower(seg)
		s = strings.ReplaceAll(s, "%2e", ".")
		if s == "." || s == ".." {
			return true
		}
	}
	return false
}

func stripControl(s string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, s)
}

func truncRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n-1]) + "…"
}

// mergeFooterLinks puts the new badges (newest first) before the older
// ones, without duplicates, keeping the keyed badges (the PR) first.
func mergeFooterLinks(old, found []footLink) []footLink {
	same := func(a, b footLink) bool {
		return a.url == b.url || (b.dedup != "" && a.url == b.dedup) || (a.dedup != "" && a.dedup == b.url)
	}
	var keyed, rest, fresh []footLink
	for _, l := range old {
		if l.key != "" {
			keyed = append(keyed, l)
		} else {
			rest = append(rest, l)
		}
	}
	for i := len(found) - 1; i >= 0; i-- {
		l := found[i]
		dup := false
		for _, o := range append(append([]footLink{}, fresh...), keyed...) {
			if same(o, l) {
				dup = true
				break
			}
		}
		if !dup {
			fresh = append(fresh, l)
		}
	}
	for _, l := range rest {
		dup := false
		for _, f := range fresh {
			if same(f, l) {
				dup = true
				break
			}
		}
		if !dup {
			fresh = append(fresh, l)
		}
	}
	if len(fresh) > footLinksMax {
		fresh = fresh[:footLinksMax]
	}
	return append(keyed, fresh...)
}

func (m *Model) scanFooterLinks() {
	rules := m.footLinkRules()
	if len(rules) == 0 {
		return
	}
	found := matchFooterLinks(rules, m.footScanText())
	if len(found) == 0 {
		return
	}
	st := footLinks(m)
	st.links = mergeFooterLinks(st.links, found)
}

// ---- the pull request badge ----

// checkPR asks gh for the pull request of the workspace's branch, at
// most once a minute.
func (m *Model) checkPR(force bool) tea.Cmd {
	st := footLinks(m)
	if st.prBusy || (!force && !st.prAt.IsZero() && m.now.Sub(st.prAt) < prCheckEvery) {
		return nil
	}
	ws := m.s.Info().WorkspacePath
	if ws == "" {
		return nil
	}
	if fi, err := os.Stat(ws); err != nil || !fi.IsDir() {
		return nil
	}
	if !inGitWorkTree(ws, os.Getenv) {
		return nil // no repository: gh has no pull request to find
	}
	gh, err := exec.LookPath("gh")
	if err != nil {
		return nil
	}
	st.prBusy, st.prAt = true, m.now
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), prCheckTimeout)
		defer cancel()
		// Not killed at the timeout: gh may be renewing its token (ghproc).
		cmd := exec.Command(gh, "pr", "view", "--json", "number,url,state,reviewDecision,isDraft")
		cmd.Dir = ws
		cmd.Env = append(os.Environ(), "GH_PROMPT_DISABLED=1", "GIT_TERMINAL_PROMPT=0")
		out, _, err := ghproc.Output(ctx, cmd)
		if err != nil {
			return prStatusMsg{}
		}
		var pr struct {
			Number         int    `json:"number"`
			URL            string `json:"url"`
			State          string `json:"state"`
			ReviewDecision string `json:"reviewDecision"`
			IsDraft        bool   `json:"isDraft"`
		}
		if json.Unmarshal(out, &pr) != nil || pr.Number <= 0 || pr.URL == "" {
			return prStatusMsg{}
		}
		return prStatusMsg{number: pr.Number, url: pr.URL, state: pr.State, rv: pr.ReviewDecision, draft: pr.IsDraft, ok: true}
	}
}

// inGitWorkTree reports whether dir is inside a git work tree: a `.git`
// entry (a directory, or the file of a linked work tree or submodule) in
// it or above it, or a repository named by the environment. Outside one
// `gh pr view` can only fail, after starting gh and git (OWN-121).
func inGitWorkTree(dir string, getenv func(string) string) bool {
	if getenv("GIT_DIR") != "" || getenv("GH_REPO") != "" {
		return true
	}
	dir = filepath.Clean(dir)
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

// prLink applies prUrlTemplate to a pull request URL.
func prLink(prURL, tmpl string) string {
	if tmpl == "" {
		return prURL
	}
	u, err := url.Parse(prURL)
	if err != nil {
		return prURL
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) < 4 || (parts[2] != "pull" && parts[2] != "pulls") {
		return prURL
	}
	r := strings.NewReplacer("{host}", u.Host, "{owner}", parts[0], "{repo}", parts[1], "{number}", parts[3], "{url}", prURL)
	return r.Replace(tmpl)
}

func (m *Model) setPRBadge(r prStatusMsg) {
	st := footLinks(m)
	st.prBusy, st.prKnown, st.pr = false, r.ok, r
	var rest []footLink
	for _, l := range st.links {
		if l.key != footLinkPRKey {
			rest = append(rest, l)
		}
	}
	if !r.ok {
		st.links = rest
		return
	}
	l := footLink{key: footLinkPRKey, prefix: "PR", label: "#" + strconv.Itoa(r.number),
		url: prLink(r.url, m.prefs.String(prefs.PRURLTemplate)), dedup: r.url}
	switch {
	case r.state == "MERGED":
		l.tone, l.toned = theme.ModePlan, true
	case r.rv == "APPROVED":
		l.tone, l.toned = theme.Success, true
	case r.rv == "CHANGES_REQUESTED":
		l.tone, l.toned = theme.Error, true
	case r.rv == "REVIEW_REQUIRED":
		l.tone, l.toned = theme.Warning, true
	}
	var kept []footLink
	for _, o := range rest {
		if o.url != l.url && o.url != l.dedup {
			kept = append(kept, o)
		}
	}
	st.links = append([]footLink{l}, kept...)
}
