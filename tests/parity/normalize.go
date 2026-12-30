package parity

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/sxh-io/sxh/tests/parity/stub"
)

// Shape is the normalized form of one run: what is compared.
type Shape struct {
	Program  string     `json:"program"`
	Run      string     `json:"run"`
	Requests []ReqShape `json:"requests"`
	// Print-mode output.
	ExitCode *int   `json:"exit_code,omitempty"`
	Stdout   any    `json:"stdout,omitempty"` // text, or parsed JSON (lines for stream-json)
	Stderr   string `json:"stderr,omitempty"`
	// Interactive screens.
	Screens map[string]string `json:"screens,omitempty"`
}

// ReqShape is one normalized request.
type ReqShape struct {
	// Kind groups the requests compared with each other: the name of
	// the script rule that answered a /v1/messages request
	// ("unmatched" when none did), or "METHOD path" for the others.
	Kind    string            `json:"kind"`
	Method  string            `json:"method"`
	Host    string            `json:"host,omitempty"`
	Path    string            `json:"path"`
	Query   map[string]string `json:"query,omitempty"`
	Status  int               `json:"status"`
	Headers map[string]string `json:"headers"`
	Body    any               `json:"body,omitempty"`
}

// normalizer replaces what legitimately differs between two runs.
type normalizer struct {
	pairs [][2]string // literal replacements, longest first
}

func newNormalizer(res *Result) *normalizer {
	n := &normalizer{}
	add := func(from, to string) {
		if from != "" {
			n.pairs = append(n.pairs, [2]string{from, to})
		}
	}
	add(res.Workspace, "<ws>")
	add(projectSlug(res.Workspace), "<ws-slug>")
	add(res.Home, "<home>")
	// The private socket directories (/tmp/pxNNN).
	sort.Slice(n.pairs, func(i, j int) bool { return len(n.pairs[i][0]) > len(n.pairs[j][0]) })
	return n
}

// projectSlug is the directory name both programs give a project:
// every character that is not a letter or digit becomes '-'.
func projectSlug(path string) string {
	if path == "" {
		return ""
	}
	return regexp.MustCompile(`[^A-Za-z0-9]`).ReplaceAllString(path, "-")
}

var textRules = []struct {
	re   *regexp.Regexp
	with string
}{
	{regexp.MustCompile(`/tmp/px[A-Za-z0-9]+`), "<tmp>"},
	{regexp.MustCompile(`\b[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}\b`), "<uuid>"},
	{regexp.MustCompile(`\b(ses|itm|trn|msg|toolu|req|call|tsk|job|agt)_[A-Za-z0-9]{6,}`), "<$1-id>"},
	// A session's transcript file: named after the session id, a uuid
	// in Claude Code, sxh's ses_ id in sxh.
	{regexp.MustCompile(`(/projects/<ws-slug>/)(<uuid>|<ses-id>)\.jsonl`), "${1}<session>.jsonl"},
	{regexp.MustCompile(`\b[0-9a-f]{32,}\b`), "<hex>"},
	{regexp.MustCompile(`\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?Z?`), "<time>"},
	{regexp.MustCompile(`\b\d{4}-\d{2}-\d{2}\b`), "<date>"},
	{regexp.MustCompile(`(OS Version: )[^\n"]*`), "${1}<os>"},
	{regexp.MustCompile(`(Platform: )[a-z0-9]+`), "${1}<platform>"},
	// Product names (Claude Code's on one side, sxh's on the other).
	{regexp.MustCompile(`Anthropic's Claude Agent SDK|Claude Agent SDK|Claude Code`), "<product>"},
	{regexp.MustCompile(`\bclaude-cli/[0-9.]+`), "<product>/<version>"},
	// The tag of a stderr signal line: [claude-code:unrecognized_model],
	// [sxh:unrecognized_model].
	{regexp.MustCompile(`\[claude-code:`), "[<product>:"},
	{regexp.MustCompile(`\bsxh(-daemon)?/[0-9][0-9A-Za-z.+-]*`), "<product>/<version>"},
	{regexp.MustCompile(`\bsxh\b`), "<product>"},
	{regexp.MustCompile(`\.claude\b`), ".<product>"},
	// Where the repository's worktrees are (.claude/worktrees and
	// .sxh-worktrees, docs/differences-from-cc.md), and the id in an
	// isolated agent's.
	{regexp.MustCompile(`\.<product>-worktrees\b`), ".<product>/worktrees"},
	{regexp.MustCompile(`\bagent-(a[0-9a-f]{16}|[0-9a-f]{8})\b`), "agent-<id>"},
	{regexp.MustCompile(`cc_version=[0-9a-z.]+`), "cc_version=<version>"},
	// A plan file's name ends with two random words
	// (parity-model-which-model-vivid-shore.md): the prompt's words are
	// compared, the random ones not.
	{regexp.MustCompile(`(/\.<product>/plans/[a-z0-9-]+?)-[a-z]+-[a-z]+\.md\b`), "${1}-<words>.md"},
	// An agent's has its id after them
	// (parity-teams-start-a-concurrent-backus-agent-amate-9f9225db.md).
	{regexp.MustCompile(`(/\.<product>/plans/[a-z0-9-]+?)-[a-z]+-[a-z]+-agent-[A-Za-z0-9_<>-]+\.md\b`), "${1}-<words>-agent-<id>.md"},
	// CronCreate's result: the job's random id, and its next run, which
	// is the minute after the one the run happened to reach.
	{regexp.MustCompile(`(Scheduled [a-z-]+ task )[0-9a-f]{8}\b`), "${1}<job>"},
	// Background tasks in texts: Claude Code names a command or a monitor
	// b, an MCP call k and a workflow w with 8 base-36 characters, sxh
	// prc_, mon_ and mcpt_ with hex digits (a workflow as Claude Code).
	// Only where the words around say that it is an id.
	{regexp.MustCompile(`<task-id>([bkw][0-9a-z]{8}|(prc|mon|mcpt)_[0-9a-f]+)</task-id>`), "<task-id><bg-id></task-id>"},
	{regexp.MustCompile(`(Monitor started \(task |moved to the background as task |MCP task |Workflow launched in background\. Task ID: |TaskStop with task_id ")([bkw][0-9a-z]{8}|(mon|mcpt)_[0-9a-f]+)\b`), "${1}<bg-id>"},
	// A workflow's run, and its files in the session's folder.
	{regexp.MustCompile(`\bwf_[0-9a-f]{8}-[0-9a-f]{3}\b`), "<wf-id>"},
	{regexp.MustCompile(`(/projects/<ws-slug>/)(<uuid>|<ses-id>)(/(subagents/)?workflows/)`), "${1}<session>${3}"},
	{regexp.MustCompile(`(Next run: )[A-Z][a-z]{2} \d{1,2} \d{1,2}:\d{2}[ap]m`), "${1}<when>"},
}

func (n *normalizer) text(s string) string {
	for _, p := range n.pairs {
		s = strings.ReplaceAll(s, p[0], p[1])
	}
	for _, r := range textRules {
		s = r.re.ReplaceAllString(s, r.with)
	}
	return s
}

// value normalizes every string of a decoded JSON value; a string that
// holds a JSON object (metadata.user_id) is decoded and normalized.
func (n *normalizer) value(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, e := range x {
			out[k] = n.value(e)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, e := range x {
			out[i] = n.value(e)
		}
		return out
	case string:
		t := strings.TrimSpace(x)
		if strings.HasPrefix(t, "{") && strings.HasSuffix(t, "}") {
			var m map[string]any
			if json.Unmarshal([]byte(t), &m) == nil {
				return map[string]any{"<json>": n.value(m)}
			}
		}
		return n.text(x)
	}
	return v
}

// droppedHeaders vary by transport and say nothing about the request.
var droppedHeaders = map[string]bool{
	"content-length": true, "host": true, "connection": true,
	"x-stainless-retry-count": false, // kept: it shows retries
}

func (n *normalizer) headers(h map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range h {
		if droppedHeaders[k] {
			continue
		}
		if k == "anthropic-beta" {
			// Kept verbatim (the dates are part of the names), sorted.
			parts := strings.Split(v, ",")
			for i := range parts {
				parts[i] = strings.TrimSpace(parts[i])
			}
			sort.Strings(parts)
			out[k] = strings.Join(parts, ",")
			continue
		}
		out[k] = n.text(v)
	}
	return out
}

// ShapeOf normalizes a run's result.
func ShapeOf(res *Result, mode string) *Shape {
	n := newNormalizer(res)
	sh := &Shape{Program: res.Program, Run: res.Run}
	counts := map[string]int{}
	for _, rec := range res.Records {
		sh.Requests = append(sh.Requests, n.request(rec, counts))
	}
	sortCountRequests(sh.Requests)
	switch mode {
	case ModeTUI:
		sh.Screens = map[string]string{}
		for k, v := range res.Screens {
			sh.Screens[k] = normalizeScreen(n.text(joinCutPath(v, res.Workspace)))
		}
	default:
		code := res.ExitCode
		sh.ExitCode = &code
		sh.Stderr = n.text(strings.TrimSpace(res.Stderr))
		sh.Stdout = n.stdout(res.Stdout, mode)
	}
	return sh
}

// joinCutPath puts the working folder's path on one row again where a
// dialog drew it over several, behind a "│" bar, because the pane is too
// narrow for it (the trust dialog of both programs). How long the path is
// depends on the harness's -out folder, and the two programs' folders
// differ in length, so one may be cut and the other not. Only rows that
// make up the whole path and nothing else are joined: another text, or a
// path with a character lost at the cut, stays as it is.
func joinCutPath(screen, folder string) string {
	const bar = " │ "
	if folder == "" || !strings.Contains(screen, bar) {
		return screen
	}
	rows := strings.Split(screen, "\n")
	var out []string
	for i := 0; i < len(rows); i++ {
		joined, end := "", i
		for end < len(rows) && strings.HasPrefix(rows[end], bar) && len(joined) < len(folder) {
			joined += strings.TrimRight(strings.TrimPrefix(rows[end], bar), " ")
			end++
		}
		if joined == folder {
			out = append(out, " "+folder)
			i = end - 1
			continue
		}
		out = append(out, rows[i])
	}
	return strings.Join(out, "\n")
}

func (n *normalizer) request(rec stub.Record, counts map[string]int) ReqShape {
	kind := rec.Method + " " + rec.Path
	if rec.Method == "POST" && rec.Path == "/v1/messages" {
		kind = rec.Rule
		if kind == "" {
			kind = "unmatched"
		}
	}
	counts[kind]++
	rs := ReqShape{
		Kind: kind, Method: rec.Method, Path: rec.Path, Query: rec.Query,
		Status: rec.Status, Headers: n.headers(rec.Headers),
	}
	if h := rec.Headers["host"]; h != "" && !strings.HasPrefix(h, "127.0.0.1") {
		rs.Host = h
	}
	if rec.Method == "CONNECT" {
		rs.Host = rec.Path
	}
	if len(rec.Body) > 0 {
		var v any
		if json.Unmarshal(rec.Body, &v) == nil {
			rs.Body = splitBilling(n.value(v))
		}
	}
	return rs
}

func (n *normalizer) stdout(out, mode string) any {
	switch mode {
	case ModeJSON:
		var v any
		if json.Unmarshal([]byte(out), &v) == nil {
			return n.value(v)
		}
	case ModeStreamJSON, ModeSDK:
		var lines []any
		for _, l := range strings.Split(out, "\n") {
			l = strings.TrimSpace(l)
			if l == "" {
				continue
			}
			var v any
			if json.Unmarshal([]byte(l), &v) != nil {
				v = map[string]any{"<text>": n.text(l)}
			}
			lines = append(lines, n.value(v))
		}
		return lines
	}
	return n.text(strings.TrimRight(out, "\n"))
}

var (
	screenRules = []struct {
		re   *regexp.Regexp
		with string
	}{
		// Timers and token counters of spinners and status lines.
		{regexp.MustCompile(`\(\d+(\.\d+)?m?s\b[^)]*\)`), "(<elapsed>)"},
		{regexp.MustCompile(`\b\d+(\.\d+)?k? tokens\b`), "<n> tokens"},
		{regexp.MustCompile(`\bv?\d+\.\d+\.\d+\b`), "<version>"},
		// Spinner verbs are picked at random, clocks and session names
		// change.
		// The verbs may hold accented letters ("Sautéed"); the turn's
		// time after them ("for 1s · done") is a timer too.
		{regexp.MustCompile(`([✻✽✶✳✢·*]) [A-Z]\p{Ll}+(in'|ing|ed)?( for \d+[smh]( \d+s)?)?`), "$1 <verb>$3"},
		{regexp.MustCompile(`(<verb> for )\d+[smh]( \d+s)?`), "${1}<elapsed>"},
		// A background agent's run time ("● Agent "x" finished · 1s").
		{regexp.MustCompile(`(" finished · )\d+[smh]( \d+s)?`), "${1}<elapsed>"},
		{regexp.MustCompile(`\b\d{1,2}:\d{2}( ?[AP]M)?\b`), "<clock>"},
		{regexp.MustCompile(`\bws-\d{4}-\d{4}\b`), "<session-name>"},
	}
	trailing = regexp.MustCompile(`[ \t]+\n`)
)

// normalizeScreen drops trailing blanks and blank lines at the end,
// and the counters that change from one run to the next.
func normalizeScreen(s string) string {
	for _, r := range screenRules {
		s = r.re.ReplaceAllString(s, r.with)
	}
	s = trailing.ReplaceAllString(s+"\n", "\n")
	return strings.TrimRight(s, "\n")
}

// billingPrefix starts the text block Claude Code puts first in its
// system prompt (its version and entry point, for Anthropic's billing).
const billingPrefix = "x-anthropic-billing-header:"

// splitBilling moves that block out of the system blocks into the field
// "<billing-header>", so the other blocks are compared with their
// counterparts.
func splitBilling(body any) any {
	m, ok := body.(map[string]any)
	if !ok {
		return body
	}
	sys, ok := m["system"].([]any)
	if !ok || len(sys) == 0 {
		return body
	}
	first, ok := sys[0].(map[string]any)
	if !ok {
		return body
	}
	if t, _ := first["text"].(string); strings.HasPrefix(t, billingPrefix) {
		m["<billing-header>"] = first
		m["system"] = sys[1:]
	}
	return m
}

// sortCountRequests puts the count_tokens requests in the order of their
// bodies: Claude Code's /context (and sxh's) sends them concurrently, so
// the order they arrive in is the scheduler's. The other requests keep
// their places.
func sortCountRequests(rs []ReqShape) {
	var idx []int
	for i, r := range rs {
		if strings.HasSuffix(r.Path, "/count_tokens") {
			idx = append(idx, i)
		}
	}
	if len(idx) < 2 {
		return
	}
	sorted := make([]ReqShape, len(idx))
	for k, i := range idx {
		sorted[k] = rs[i]
	}
	// The key is what the request counts, not its wording: the start of
	// its first message and the names of its tools (the texts differ
	// between the products: the product line, the substituted names).
	key := func(r ReqShape) string {
		body, _ := r.Body.(map[string]any)
		text := ""
		if msgs, _ := body["messages"].([]any); len(msgs) > 0 {
			if m, _ := msgs[0].(map[string]any); m != nil {
				switch c := m["content"].(type) {
				case string:
					text = c
				default:
					b, _ := json.Marshal(c)
					text = string(b)
				}
			}
		}
		if r := []rune(text); len(r) > 40 {
			text = string(r[:40])
		}
		var names []string
		tools, _ := body["tools"].([]any)
		for _, t := range tools {
			if tm, _ := t.(map[string]any); tm != nil {
				n, _ := tm["name"].(string)
				names = append(names, n)
			}
		}
		return text + "\x00" + strings.Join(names, ",")
	}
	sort.SliceStable(sorted, func(a, b int) bool { return key(sorted[a]) < key(sorted[b]) })
	for k, i := range idx {
		rs[i] = sorted[k]
	}
}
