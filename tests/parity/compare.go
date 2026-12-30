package parity

import (
	"encoding/json"
	"fmt"
	"os"
	"regexp"
	"sort"
	"strings"
)

// Diff is one difference between Claude Code's and sxh's run.
type Diff struct {
	Run string `json:"run"`
	// Where is the request ("POST /v1/messages main#1"), "output" or
	// "screen".
	Where string `json:"where"`
	// Field is the path of the difference: "header.anthropic-beta",
	// "body.tools[Bash].description", "stdout[result].subtype", ...
	Field  string `json:"field"`
	CC     string `json:"cc"`
	Sxh    string `json:"sxh"`
	Detail string `json:"detail,omitempty"`
	// Classification (from known.json).
	Class    string `json:"class,omitempty"`
	Known    string `json:"known,omitempty"` // id of the known entry
	Note     string `json:"note,omitempty"`
	Location string `json:"location,omitempty"`
}

const absent = "<absent>"

// volatile keys change from run to run: only their presence is compared.
var volatile = map[string]bool{
	"duration_ms": true, "duration_api_ms": true, "ttft_ms": true, "ttft_stream_ms": true,
	"time_to_request_ms": true, "first_content_frame_ms": true, "uuid": true, "session_id": true,
	"total_cost_usd": true, "written_at": true, "timestamp": true, "costUSD": true,
	"x-stainless-runtime-version": true, "x-stainless-package-version": true, "x-stainless-arch": true,
	"x-stainless-os": true, "x-client-request-id": true, "x-claude-code-session-id": true,
	"request_id": true, "id": true, "request_sent_wall_ms": true, "pid": true,
	// The time between a response's first and last thinking delta: a few
	// milliseconds that depend on the machine's load.
	"thinking_duration_ms": true,
}

// Compare lists the differences between two shapes of the same run.
func Compare(cc, sx *Shape) []Diff {
	c := &comparer{run: cc.Run}
	if cc.Run == "" {
		c.run = sx.Run
	}
	// Shapes stored before a change of the count_tokens order (golden
	// captures) are put in the current order.
	ccReqs := append([]ReqShape(nil), cc.Requests...)
	sxReqs := append([]ReqShape(nil), sx.Requests...)
	sortCountRequests(ccReqs)
	sortCountRequests(sxReqs)
	c.requests(ccReqs, sxReqs)
	c.where = "output"
	if cc.ExitCode != nil || sx.ExitCode != nil {
		c.walk("exit_code", jsonValue(cc.ExitCode), jsonValue(sx.ExitCode))
		c.walk("stderr", cc.Stderr, withoutDaemonStart(cc.Stderr, sx.Stderr))
		c.stdout(cc.Stdout, sx.Stdout)
	}
	c.where = "screen"
	names := union(keysOf(cc.Screens), keysOf(sx.Screens))
	for _, name := range names {
		a, aok := cc.Screens[name]
		b, bok := sx.Screens[name]
		if !aok {
			a = absent
		}
		if !bok {
			b = absent
		}
		if a == b {
			continue
		}
		if !aok || !bok {
			c.add("screen."+name, a, b, lineDetail(a, b))
			continue
		}
		// One difference per differing stretch of rows, so that each
		// cause (the logo, a word, a timer) is classified on its own.
		for _, h := range screenHunks(a, b) {
			c.add("screen."+name, h[0], h[1], lineDetail(h[0], h[1]))
		}
	}
	return c.diffs
}

// screenHunks splits two screens into their differing stretches of
// rows (Claude Code's rows, sxh's rows), in screen order, around the
// rows they have in common (longest common subsequence).
func screenHunks(a, b string) [][2]string {
	la, lb := strings.Split(a, "\n"), strings.Split(b, "\n")
	n, m := len(la), len(lb)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if la[i] == lb[j] {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out [][2]string
	var ha, hb []string
	flush := func() {
		if len(ha) > 0 || len(hb) > 0 {
			out = append(out, [2]string{strings.Join(ha, "\n"), strings.Join(hb, "\n")})
		}
		ha, hb = nil, nil
	}
	i, j := 0, 0
	for i < n || j < m {
		switch {
		case i < n && j < m && la[i] == lb[j]:
			flush()
			i, j = i+1, j+1
		case j < m && (i == n || lcs[i][j+1] >= lcs[i+1][j]):
			hb = append(hb, lb[j])
			j++
		default:
			ha = append(ha, la[i])
			i++
		}
	}
	flush()
	return out
}

type comparer struct {
	run   string
	where string
	diffs []Diff
}

func (c *comparer) add(field, a, b, detail string) {
	c.diffs = append(c.diffs, Diff{Run: c.run, Where: c.where, Field: field, CC: a, Sxh: b, Detail: detail})
}

func (c *comparer) requests(a, b []ReqShape) {
	group := func(rs []ReqShape) (map[string][]ReqShape, []string) {
		m := map[string][]ReqShape{}
		var order []string
		for _, r := range rs {
			if _, ok := m[r.Kind]; !ok {
				order = append(order, r.Kind)
			}
			m[r.Kind] = append(m[r.Kind], r)
		}
		return m, order
	}
	ga, oa := group(a)
	gb, ob := group(b)
	kinds := oa
	for _, k := range ob {
		if _, ok := ga[k]; !ok {
			kinds = append(kinds, k)
		}
	}
	for _, k := range kinds {
		ra, rb := ga[k], gb[k]
		if len(ra) != len(rb) {
			c.where = "requests"
			c.add("count["+k+"]", fmt.Sprint(len(ra)), fmt.Sprint(len(rb)), requestList(ra, rb))
		}
		for i := 0; i < len(ra) && i < len(rb); i++ {
			c.where = fmt.Sprintf("%s %s %s#%d", ra[i].Method, ra[i].Path, k, i+1)
			x, y := ra[i], rb[i]
			c.walk("host", x.Host, y.Host)
			c.walk("status", jsonValue(x.Status), jsonValue(y.Status))
			c.walk("query", toAny(x.Query), toAny(y.Query))
			c.headers(x.Headers, y.Headers)
			c.walk("body", x.Body, y.Body)
		}
	}
}

// requestList shows which requests one side made more often.
func requestList(a, b []ReqShape) string {
	var parts []string
	for _, r := range a {
		parts = append(parts, "cc:"+r.Method+" "+r.Host+r.Path)
	}
	for _, r := range b {
		parts = append(parts, "sxh:"+r.Method+" "+r.Host+r.Path)
	}
	return strings.Join(parts, "; ")
}

func (c *comparer) headers(a, b map[string]string) {
	for _, k := range union(keysOf(a), keysOf(b)) {
		x, xok := a[k]
		y, yok := b[k]
		switch {
		case !xok:
			c.add("header."+k, absent, y, "")
		case !yok:
			c.add("header."+k, x, absent, "")
		case volatile[k]:
		case k == "anthropic-beta" && x != y:
			c.add("header."+k, x, y, setDetail(strings.Split(x, ","), strings.Split(y, ",")))
		case x != y:
			c.add("header."+k, x, y, "")
		}
	}
}

func (c *comparer) stdout(a, b any) {
	la, aok := a.([]any)
	lb, bok := b.([]any)
	if !aok || !bok {
		c.walk("stdout", a, b)
		return
	}
	// stream-json: the sequence of message types, then each message
	// against the one of the same type and rank.
	seq := func(ls []any) ([]string, map[string][]any) {
		var s []string
		m := map[string][]any{}
		for _, l := range ls {
			k := lineKind(l)
			s = append(s, k)
			m[k] = append(m[k], l)
		}
		return s, m
	}
	sa, ma := seq(la)
	sb, mb := seq(lb)
	if strings.Join(sa, " ") != strings.Join(sb, " ") {
		c.add("stdout.sequence", strings.Join(sa, " "), strings.Join(sb, " "), "")
	}
	for _, k := range union(keysOf(ma), keysOf(mb)) {
		xa, xb := ma[k], mb[k]
		for i := 0; i < len(xa) && i < len(xb); i++ {
			c.walk(fmt.Sprintf("stdout[%s#%d]", k, i+1), xa[i], xb[i])
		}
	}
}

// lineKind names a stream-json line: type, subtype, and the content
// block types of assistant and user messages.
func lineKind(l any) string {
	m, ok := l.(map[string]any)
	if !ok {
		return "?"
	}
	k := fmt.Sprint(m["type"])
	if st, ok := m["subtype"].(string); ok {
		k += "/" + st
	}
	// The SDK protocol: a response by the request it answers (the
	// host's ids are the scenario's), a request of the program by its
	// subtype, a lifecycle message by its state.
	switch k {
	case "control_response":
		if r, ok := m["response"].(map[string]any); ok {
			k += "/" + fmt.Sprint(r["request_id"])
		}
	case "control_request":
		if r, ok := m["request"].(map[string]any); ok {
			k += "/" + fmt.Sprint(r["subtype"])
		}
	case "command_lifecycle":
		k += "/" + fmt.Sprint(m["state"])
	}
	if msg, ok := m["message"].(map[string]any); ok {
		if blocks, ok := msg["content"].([]any); ok {
			var ts []string
			for _, bl := range blocks {
				if bm, ok := bl.(map[string]any); ok {
					ts = append(ts, fmt.Sprint(bm["type"]))
				}
			}
			k += "(" + strings.Join(ts, ",") + ")"
		}
	}
	return k
}

// walk compares two decoded JSON values.
func (c *comparer) walk(path string, a, b any) {
	switch x := a.(type) {
	case map[string]any:
		y, ok := b.(map[string]any)
		if !ok {
			c.add(path, short(a), short(b), "")
			return
		}
		for _, k := range union(keysOf(x), keysOf(y)) {
			va, aok := x[k]
			vb, bok := y[k]
			p := path + "." + k
			switch {
			case !aok:
				c.add(p, absent, short(vb), "")
			case !bok:
				c.add(p, short(va), absent, "")
			case volatile[k]:
			default:
				c.walk(p, va, vb)
			}
		}
		return
	case []any:
		y, ok := b.([]any)
		if !ok {
			c.add(path, short(a), short(b), "")
			return
		}
		if na, nb := names(x), names(y); na != nil && nb != nil {
			if strings.Join(na, ",") != strings.Join(nb, ",") {
				c.add(path+"(names)", strings.Join(na, ","), strings.Join(nb, ","), setDetail(na, nb))
			}
			ix := index(x)
			iy := index(y)
			for _, n := range na {
				if vb, ok := iy[n]; ok {
					c.walk(path+"["+n+"]", ix[n], vb)
				}
			}
			return
		}
		if sa, sb := strs(x), strs(y); sa != nil && sb != nil {
			// Lists of names (tools, skills, commands): as sets.
			if strings.Join(sa, "\n") != strings.Join(sb, "\n") {
				c.add(path, strings.Join(sa, ","), strings.Join(sb, ","), setDetail(sa, sb))
			}
			return
		}
		if len(x) != len(y) {
			c.add(path+"(len)", fmt.Sprint(len(x)), fmt.Sprint(len(y)), lenDetail(x, y))
		}
		for i := 0; i < len(x) && i < len(y); i++ {
			c.walk(fmt.Sprintf("%s[%d]", path, i), x[i], y[i])
		}
		return
	case string:
		y, ok := b.(string)
		if !ok {
			c.add(path, short(a), short(b), "")
			return
		}
		if x != y {
			detail := ""
			if len(x) > 160 || len(y) > 160 || strings.Contains(x, "\n") || strings.Contains(y, "\n") {
				detail = lineDetail(x, y)
			}
			c.add(path, x, y, detail)
		}
		return
	}
	if jsonValue(a) != jsonValue(b) {
		c.add(path, short(a), short(b), "")
	}
}

// strs returns the elements when all are strings, else nil.
func strs(l []any) []string {
	if len(l) == 0 {
		return nil
	}
	out := make([]string, 0, len(l))
	for _, e := range l {
		s, ok := e.(string)
		if !ok {
			return nil
		}
		out = append(out, s)
	}
	return out
}

// names returns the "name" of every element when all elements are
// objects with distinct names (tools), else nil.
func names(l []any) []string {
	if len(l) == 0 {
		return nil
	}
	seen := map[string]bool{}
	var out []string
	for _, e := range l {
		m, ok := e.(map[string]any)
		if !ok {
			return nil
		}
		n, ok := m["name"].(string)
		if !ok || seen[n] {
			return nil
		}
		seen[n] = true
		out = append(out, n)
	}
	return out
}

func index(l []any) map[string]any {
	m := map[string]any{}
	for _, e := range l {
		mm := e.(map[string]any)
		m[mm["name"].(string)] = mm
	}
	return m
}

func lenDetail(a, b []any) string {
	kinds := func(l []any) string {
		var s []string
		for _, e := range l {
			if m, ok := e.(map[string]any); ok {
				if t, ok := m["type"].(string); ok {
					s = append(s, t)
					continue
				}
				if r, ok := m["role"].(string); ok {
					s = append(s, r)
					continue
				}
			}
			s = append(s, fmt.Sprintf("%T", e))
		}
		return strings.Join(s, ",")
	}
	return "cc: [" + kinds(a) + "]; sxh: [" + kinds(b) + "]"
}

func setDetail(a, b []string) string {
	ina, inb := map[string]bool{}, map[string]bool{}
	for _, x := range a {
		ina[x] = true
	}
	for _, x := range b {
		inb[x] = true
	}
	var onlyA, onlyB []string
	for _, x := range a {
		if !inb[x] {
			onlyA = append(onlyA, x)
		}
	}
	for _, x := range b {
		if !ina[x] {
			onlyB = append(onlyB, x)
		}
	}
	if len(onlyA) == 0 && len(onlyB) == 0 {
		return "same members, different order"
	}
	return fmt.Sprintf("only Claude Code: %s; only sxh: %s", listOrNone(onlyA), listOrNone(onlyB))
}

func listOrNone(l []string) string {
	if len(l) == 0 {
		return "none"
	}
	return strings.Join(l, ", ")
}

// lineDetail summarizes a text difference: the lines only one side has.
func lineDetail(a, b string) string {
	la, lb := strings.Split(a, "\n"), strings.Split(b, "\n")
	onlyA, onlyB := minus(la, lb), minus(lb, la)
	clip := func(ls []string) string {
		var out []string
		for i, l := range ls {
			if i == 6 {
				out = append(out, fmt.Sprintf("… %d more", len(ls)-6))
				break
			}
			if len(l) > 260 {
				l = l[:260] + "…"
			}
			out = append(out, fmt.Sprintf("%q", l))
		}
		return strings.Join(out, " | ")
	}
	if len(onlyA) == 1 && len(onlyB) == 1 {
		x, y := onlyA[0], onlyB[0]
		i := 0
		for i < len(x) && i < len(y) && x[i] == y[i] {
			i++
		}
		if i > 60 {
			i -= 40
			for i > 0 && (x[i]&0xC0) == 0x80 {
				i--
			}
			onlyA[0], onlyB[0] = "…"+x[i:], "…"+y[i:]
		}
	}
	return fmt.Sprintf("%d line(s) only in Claude Code: %s\n%d line(s) only in sxh: %s", len(onlyA), clip(onlyA), len(onlyB), clip(onlyB))
}

// minus returns the lines of a that b does not have (as multisets).
func minus(a, b []string) []string {
	have := map[string]int{}
	for _, l := range b {
		have[l]++
	}
	var out []string
	for _, l := range a {
		if have[l] > 0 {
			have[l]--
			continue
		}
		out = append(out, l)
	}
	return out
}

func short(v any) string {
	if v == nil {
		return "null"
	}
	if s, ok := v.(string); ok {
		return s
	}
	return jsonValue(v)
}

func jsonValue(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func toAny(m map[string]string) any {
	if m == nil {
		return nil
	}
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}
	return out
}

func keysOf[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func union(a, b []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, l := range [][]string{a, b} {
		for _, k := range l {
			if !seen[k] {
				seen[k] = true
				out = append(out, k)
			}
		}
	}
	sort.Strings(out)
	return out
}

// Known is one classified difference of known.json.
type Known struct {
	ID string `json:"id"`
	// Field, Run and Where are regular expressions; empty matches all.
	Field string `json:"field"`
	Run   string `json:"run,omitempty"`
	Where string `json:"where,omitempty"`
	// Values: optional regular expressions on the two sides' values.
	CC  string `json:"cc,omitempty"`
	Sxh string `json:"sxh,omitempty"`
	// CCOnly and SxhOnly, when either is set, classify a text by its
	// lines: the entry matches when the two sides differ in lines only,
	// every line only Claude Code has matches CCOnly and every line only
	// sxh has matches SxhOnly (an empty one: that side has no such
	// line). So a known text difference (an owner decision on one line)
	// is classified without hiding another change in the same text.
	CCOnly  string `json:"cc_only,omitempty"`
	SxhOnly string `json:"sxh_only,omitempty"`
	// Class: a (sxh bug), b (approved deviation), c (environment).
	Class    string `json:"class"`
	Title    string `json:"title"`
	Note     string `json:"note,omitempty"`
	Location string `json:"location,omitempty"`

	field, run, where, cc, sxh, ccOnly, sxhOnly *regexp.Regexp
}

// LoadKnown reads known.json.
func LoadKnown(path string) ([]*Known, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var ks []*Known
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&ks); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	comp := func(s string) (*regexp.Regexp, error) {
		if s == "" {
			return nil, nil
		}
		return regexp.Compile(s)
	}
	for _, k := range ks {
		for _, p := range []struct {
			src string
			dst **regexp.Regexp
		}{{k.Field, &k.field}, {k.Run, &k.run}, {k.Where, &k.where}, {k.CC, &k.cc}, {k.Sxh, &k.sxh}, {k.CCOnly, &k.ccOnly}, {k.SxhOnly, &k.sxhOnly}} {
			re, err := comp(p.src)
			if err != nil {
				return nil, fmt.Errorf("%s: %s: %w", path, k.ID, err)
			}
			*p.dst = re
		}
	}
	return ks, nil
}

func (k *Known) matches(d Diff) bool {
	m := func(re *regexp.Regexp, s string) bool { return re == nil || re.MatchString(s) }
	if !(m(k.field, d.Field) && m(k.run, d.Run) && m(k.where, d.Where) && m(k.cc, d.CC) && m(k.sxh, d.Sxh)) {
		return false
	}
	if k.ccOnly == nil && k.sxhOnly == nil {
		return true
	}
	la, lb := strings.Split(d.CC, "\n"), strings.Split(d.Sxh, "\n")
	onlyA, onlyB := minus(la, lb), minus(lb, la)
	if len(onlyA) == 0 && len(onlyB) == 0 {
		return false // the same lines in another order
	}
	all := func(re *regexp.Regexp, ls []string) bool {
		for _, l := range ls {
			if re == nil || !re.MatchString(l) {
				return false
			}
		}
		return true
	}
	return all(k.ccOnly, onlyA) && all(k.sxhOnly, onlyB)
}

// Classify gives every difference the class of the first known entry
// that matches it.
func Classify(ds []Diff, known []*Known) []Diff {
	for i := range ds {
		for _, k := range known {
			if k.matches(ds[i]) {
				ds[i].Class, ds[i].Known, ds[i].Note, ds[i].Location = k.Class, k.ID, k.Title, k.Location
				break
			}
		}
	}
	return ds
}

// daemonStartLine is what sxh writes to stderr when it starts its
// daemon for the run (Claude Code has none to start).
const daemonStartLine = "Starting <product>-daemon…"

// daemonSlowLine follows it on a busy machine.
const daemonSlowLine = "<product>-daemon is still starting (the machine may be busy)…"

// withoutDaemonStart is sxh's stderr without daemonStartLine when that
// makes it Claude Code's stderr: a warning both print is then not
// reported as a difference because of that line. Any other text stays
// whole, for tests/parity/known.json to classify.
func withoutDaemonStart(cc, sx string) string {
	lines := strings.Split(sx, "\n")
	kept := lines[:0:0]
	for _, l := range lines {
		if l != daemonStartLine && l != daemonSlowLine {
			kept = append(kept, l)
		}
	}
	if cc != "" && strings.Join(kept, "\n") == cc {
		return cc
	}
	return sx
}
