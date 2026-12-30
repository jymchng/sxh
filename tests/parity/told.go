package parity

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/sxh-io/sxh/tests/parity/stub"
)

// Told is what one run told its models: one entry for each
// conversation, in the order of their opening texts (which of two starts
// first varies: a session's title and its first request). TestTold
// compares it whole, without known.json: every text block of every
// request that is not the same fails, wherever it stands.
//
// Compare looks at the fields of the requests side by side; a block more
// at the front (Claude Code's attribution reminder) shifts all the ones
// after it, and the entries of known.json that allow this also hid real
// differences.
type Told struct {
	Run           string      `json:"run"`
	Conversations []ToldTexts `json:"conversations"`
}

// ToldTexts is one conversation: its last request, block by block.
type ToldTexts struct {
	// Opening tells the conversations of a run apart: whether it has
	// tools, and its first typed text.
	Opening string `json:"opening"`
	Model   string `json:"model"`
	// Requests is how many requests the conversation took.
	Requests int      `json:"requests"`
	Tools    []string `json:"tools"`
	// Texts are the system blocks and the content blocks of the
	// messages: "<role> <kind> <text>".
	Texts []string `json:"texts"`
}

const toldFull, toldEnd = 1200, 200

// toldRules follow textRules: ids, folders and counts that differ from
// run to run or by program, and the owner's decisions (docs/
// differences-from-cc.md) that change a text in place.
var toldRules = []struct {
	re   *regexp.Regexp
	with string
}{
	// textRules' names of a background task, a workflow's run and the
	// session in its paths, as the rules below name them (the recordings
	// under testdata/told are from before those names).
	{regexp.MustCompile(`<bg-id>`), "<id>"},
	{regexp.MustCompile(`<wf-id>`), "<wf>"},
	{regexp.MustCompile(`<session>(/(subagents/)?workflows/)`), "<id>${1}"},
	// A saved Agent result's size counts the agent's id twice, and the
	// ids differ in length; the lock of a session's worktree names the
	// program and its process.
	{regexp.MustCompile(`Output too large \([0-9.]+KB\)(\. Full output saved to: \S*\.json\n)`), "Output too large (<size>)$1"},
	{regexp.MustCompile(`\b(claude|sxh) session (\S+) \(pid N start N\)`), "<product> session $2 (pid N start N)"},
	{regexp.MustCompile(`/tmp/(claude|<product>)-\d+/\S*?/tasks/|(<home>|/tmp/\w+)/\S*?procs/`), "<tasks>/"},
	{regexp.MustCompile(`<home>/\S*?/subagents/agent-`), "<tasks>/"},
	{regexp.MustCompile(`/tmp/(claude|<product>)-\d+/bundled-skills/[0-9a-z.-]+/<hex>`), "<skills>"},
	{regexp.MustCompile(` is available as a CLI in the terminal[^\n]*`), " is available as a CLI in the terminal."}, // no desktop or web app
	{regexp.MustCompile(`\b(b[a-z0-9]{8}\b|prc_[0-9a-f]{24}|mon_[0-9a-f]{24}|a[0-9a-f]{16}|toolu_stub\d+)(\.log|\.output|\.jsonl)?`), "<id>"},
	{regexp.MustCompile(`(started )\d+s ago`), "${1}<n>s ago"},
	{regexp.MustCompile(`(This session is )\S+ \[`), "${1}<name> ["},
	{regexp.MustCompile(`<((ses|trn|toolu)-id|uuid)>(\.log|\.output|\.jsonl)?`), "<id>"},
	{regexp.MustCompile(`Anthropic's official CLI for Claude`), "a CLI for Claude"},
	{regexp.MustCompile(`https://github\.com/[a-z/<>-]+/issues`), "<issues>"},
	{regexp.MustCompile(`(</?system-reminder id=)"[0-9a-f]{16}">`), `${1}"<id>">`},
	{regexp.MustCompile(`("ref\\?":\\?")[0-9a-f]{6}`), "${1}<ref>"},
	{regexp.MustCompile(` \[[0-9a-f]{6}\]`), " [<ref>]"},
	{regexp.MustCompile(`\bw[a-z0-9]{8}\b(\.output)?`), "<id>"}, // a workflow
	// Owner decisions (docs/differences-from-cc.md): where a session's
	// worktrees are (the rule above has made "worktrees" an id), and no question when a session ends in one.
	{regexp.MustCompile(`<ws>/\.<product>[/-]<id>/`), "<ws>/<worktrees>/"},
	{regexp.MustCompile(`Use ExitWorktree to leave mid-session, or exit the session to be prompted\.`), "Use ExitWorktree to leave mid-session."},
	{regexp.MustCompile(`\bwf_[0-9a-f]{8}-[0-9a-f]{3}\b`), "<wf>"},
	{regexp.MustCompile("`claude "), "`<product> "},
	{regexp.MustCompile(`: \d+ (Killed|Terminated) +`), ": <pid> $1 "},
	{regexp.MustCompile(`<home>/\S*?/tasks/<id>`), "<tasks>/<id>"},
	{regexp.MustCompile(` \(claude\.ai/code\) when working`), " when working"}, // /init: sxh is no web app
	{regexp.MustCompile(`(duration_ms(?:>|: ))\d+`), "${1}<n>"},
	{regexp.MustCompile(`(subagent_tokens(?:>|: ))\d+`), "${1}<n>"},
	{regexp.MustCompile(`Today's date is <date>`), "Today's date"},
	{regexp.MustCompile(`\bAGENTS\.md`), "CLAUDE.md"},                 // /init (owner decision)
	{regexp.MustCompile(`\ban (new )?CLAUDE\.md`), "a ${1}CLAUDE.md"}, // the same
	{regexp.MustCompile(`\ba(n)? <product>`), "a <product>"},
	// Scheduled jobs (auto-cron, auto-monitor): ids, times, and where a
	// job is kept (owner decision: the daemon keeps sxh's jobs).
	{regexp.MustCompile(`\b(job|task|Cancelled job) [0-9a-f]{8}\b`), "$1 <job>"},
	{regexp.MustCompile(`(?m)^(result text |error text )?[0-9a-f]{8} — `), "$1<job> — "},
	{regexp.MustCompile(`("id":")[0-9a-f]{8}"`), `$1<job>"`},
	{regexp.MustCompile(`([Nn]ext run:? )[A-Z][a-z]{2} \d+ \d+:\d+[ap]m`), "$1<when>"},
	{regexp.MustCompile(`Session-only \([^)]*\)`), "Session-only (<where>)"},
	{regexp.MustCompile(`Persisted (to \.(claude|<product>)/scheduled_tasks\.json|by \S+ \(survives restarts\))`), "Persisted"},
	{regexp.MustCompile(`(scheduled for )\d\d:\d\d:\d\d \(in \d+s\)`), "$1<time> (in <n>s)"},
}

// summaryTools opens every request that no tool may follow.
var summaryTools = regexp.MustCompile(`<tools-used-before-summary>[^<]*</tools-used-before-summary>\s*`)

func toldText(n *normalizer, s string) string {
	s = n.text(s)
	for _, r := range toldRules {
		s = r.re.ReplaceAllString(s, r.with)
	}
	s = strings.TrimRight(s, "\n") // the block before the attribution reminder ends in one
	return s
}

// Clip gives the texts over toldFull bytes by their two ends and their
// hash: the form of the files in testdata/told.
func (t *Told) Clip() *Told {
	for _, c := range t.Conversations {
		for i, s := range c.Texts {
			if len(s) > toldFull {
				c.Texts[i] = fmt.Sprintf("%s … %x … %s", strings.ToValidUTF8(s[:toldEnd], ""), sha256.Sum256([]byte(s)), strings.ToValidUTF8(s[len(s)-toldEnd:], ""))
			}
		}
	}
	return t
}

// ToldLost reports a run without any conversation where the recording in
// file has some: Claude Code did not start, and writing it would empty
// the check.
func ToldLost(file string, t *Told) bool {
	if len(t.Conversations) > 0 {
		return false
	}
	b, err := os.ReadFile(file)
	var old Told
	return err == nil && json.Unmarshal(b, &old) == nil && len(old.Conversations) > 0
}

// ToldOf reads what a run told its models.
func ToldOf(res *Result) *Told {
	n := newNormalizer(res)
	type conv struct {
		texts ToldTexts
		key   string
		n     int
	}
	var convs []*conv
	at := func(r stub.Record) time.Time { t, _ := time.Parse(time.RFC3339Nano, r.Time); return t }
	records := slices.Clone(res.Records) // numbered when they were read whole
	slices.SortStableFunc(records, func(a, b stub.Record) int { return at(a).Compare(at(b)) })
	for _, rec := range records {
		var body map[string]any
		if rec.Path != "/v1/messages" || json.Unmarshal(rec.Body, &body) != nil {
			continue
		}
		if strings.Contains(string(rec.Body), "You are a security monitor for autonomous AI coding agents") {
			continue // auto mode's check: sxh runs its own (docs/differences-from-cc.md)
		}
		splitBilling(body)
		msgs, _ := body["messages"].([]any)
		if len(msgs) == 0 {
			continue
		}
		t := ToldTexts{Model: fmt.Sprint(body["model"]), Tools: []string{}}
		if l, ok := body["tools"].([]any); ok {
			for _, x := range l {
				if m, ok := x.(map[string]any); ok {
					t.Tools = append(t.Tools, fmt.Sprint(m["name"]))
				}
			}
		}
		add := func(role string, content any) {
			for _, s := range toldBlocks(n, content) {
				t.Texts = append(t.Texts, role+" "+s)
			}
		}
		add("prompt", body["system"])
		first := ""
		for i, x := range msgs {
			m, _ := x.(map[string]any)
			add(fmt.Sprint(m["role"]), m["content"])
			if i == 0 {
				for _, s := range toldBlocks(n, m["content"]) {
					if !strings.HasPrefix(s, "text <system-reminder") { // also those with an id
						first = summaryTools.ReplaceAllString(s, "")
						break
					}
				}
			}
		}
		// A conversation is known by its first typed text and by whether
		// it has tools; a request with fewer messages starts another one.
		if len(t.Tools) == 0 && strings.HasPrefix(first, "text <session>") {
			continue // a title: how many a terminal asks for depends on how fast the turns are
		}
		key := fmt.Sprint(len(t.Tools) > 0, first)
		var c *conv
		for _, o := range slices.Backward(convs) {
			if o.key == key && len(msgs) >= o.n {
				c = o
				break
			}
		}
		if c == nil {
			c = &conv{key: key}
			convs = append(convs, c)
		}
		t.Requests = c.texts.Requests + 1
		c.texts, c.n = t, len(msgs)
	}
	slices.SortStableFunc(convs, func(a, b *conv) int { return strings.Compare(a.key, b.key) })
	out := &Told{Run: res.Run, Conversations: []ToldTexts{}}
	for _, c := range convs {
		c.texts.Opening = strings.ToValidUTF8(c.key[:min(len(c.key), 80)], "")
		out.Conversations = append(out.Conversations, c.texts)
	}
	return out
}

func toldBlocks(n *normalizer, content any) []string {
	switch c := content.(type) {
	case string:
		return []string{"text " + toldText(n, c)}
	case []any:
		var out []string
		for _, x := range c {
			b, _ := x.(map[string]any)
			text, _ := b["text"].(string)
			switch b["type"] {
			case "text":
				if strings.HasPrefix(text, "<system-reminder>\nAttribution for git commits") {
					continue // sxh sends none (owner decision)
				}
				out = append(out, "text "+toldText(n, text))
			case "tool_use":
				in, _ := json.Marshal(b["input"])
				out = append(out, fmt.Sprintf("call %v %s", b["name"], toldText(n, unescape(in))))
			case "tool_result":
				kind := "result "
				if b["is_error"] == true {
					kind = "error "
				}
				out = append(out, kind+strings.Join(toldBlocks(n, b["content"]), " | "))
			default:
				keep := map[string]any{}
				for k, v := range b {
					if k != "cache_control" {
						keep[k] = v
					}
				}
				raw, _ := json.Marshal(keep)
				out = append(out, toldText(n, unescape(raw)))
			}
		}
		return out
	}
	return nil
}

func unescape(b []byte) string {
	return strings.NewReplacer(`\u003c`, "<", `\u003e`, ">", `\u0026`, "&").Replace(string(b))
}

// CompareTold lists the differences of two runs, one line for each text
// that only one of them has.
func CompareTold(cc, sx *Told) []string {
	var out []string
	left := slices.Clone(sx.Conversations)
	for i, a := range cc.Conversations {
		where := fmt.Sprintf("conversation %d", i+1)
		k := slices.IndexFunc(left, func(b ToldTexts) bool { return b.Opening == a.Opening })
		if k < 0 {
			out = append(out, fmt.Sprintf("%s, only Claude Code: %s", where, a.Opening))
			continue
		}
		b := left[k]
		left = slices.Delete(left, k, k+1)
		if a.Model != b.Model || a.Requests != b.Requests {
			out = append(out, fmt.Sprintf("%s: Claude Code %q in %d requests, sxh %q in %d", where, a.Model, a.Requests, b.Model, b.Requests))
		}
		if !slices.Equal(a.Tools, b.Tools) {
			out = append(out, fmt.Sprintf("%s: tools: only Claude Code %v, only sxh %v", where, minus(a.Tools, b.Tools), minus(b.Tools, a.Tools)))
		}
		// The longest common sequence, so that one more text does not
		// make all that follow differ.
		n, m := len(a.Texts), len(b.Texts)
		lcs := make([][]int, n+1)
		for x := range lcs {
			lcs[x] = make([]int, m+1)
		}
		for x := n - 1; x >= 0; x-- {
			for y := m - 1; y >= 0; y-- {
				if a.Texts[x] == b.Texts[y] {
					lcs[x][y] = lcs[x+1][y+1] + 1
				} else {
					lcs[x][y] = max(lcs[x+1][y], lcs[x][y+1])
				}
			}
		}
		flush := func(x, y, dx, dy int) {
			for k := range max(dx, dy) {
				switch {
				case k >= dy:
					out = append(out, fmt.Sprintf("%s, text %d, only Claude Code: %s", where, x+k+1, a.Texts[x+k]))
				case k >= dx:
					out = append(out, fmt.Sprintf("%s, text %d, only sxh: %s", where, y+k+1, b.Texts[y+k]))
				default:
					p, q := differing(a.Texts[x+k], b.Texts[y+k])
					out = append(out, fmt.Sprintf("%s, text %d:\n\tClaude Code: %s\n\tsxh:         %s", where, x+k+1, p, q))
				}
			}
		}
		x0, y0 := 0, 0
		for x, y := 0, 0; ; {
			if x == n && y == m || x < n && y < m && a.Texts[x] == b.Texts[y] {
				flush(x0, y0, x-x0, y-y0)
				if x == n && y == m {
					break
				}
				x, y = x+1, y+1
				x0, y0 = x, y
			} else if y == m || x < n && lcs[x+1][y] >= lcs[x][y+1] {
				x++
			} else {
				y++
			}
		}
	}
	for _, b := range left {
		out = append(out, "a conversation only sxh has: "+b.Opening)
	}
	return out
}

// differing cuts what two texts have in common, but for some bytes
// around it.
func differing(a, b string) (string, string) {
	const near = 60
	i, j := 0, 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	for j < len(a)-i && j < len(b)-i && a[len(a)-1-j] == b[len(b)-1-j] {
		j++
	}
	cut := func(s string) string {
		return fmt.Sprintf("%q", strings.ToValidUTF8(s[max(0, i-near):min(len(s), len(s)-j+near)], ""))
	}
	return cut(a), cut(b)
}
